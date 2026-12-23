package envs

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vmgen/internal/sh"
)

// FromProject fills in what the command line left open: numbers below zero, and lists the file starts.
func (o *Options) FromProject(p *Project) {
	if p == nil {
		return
	}
	o.Project = p
	o.Sets = append(p.items(), o.Sets...)
	o.Packages = union(append([]string{}, p.Apt...), o.Packages)
	o.Services = union(append([]string{}, p.Services...), o.Services)
	o.Allow = p.Allow
	if len(o.Ports) == 0 {
		o.Ports = p.Ports
	}
	if o.Memory < 0 && p.Memory != 0 {
		o.Memory = p.Memory
	}
	if o.CPUs < 0 && p.CPUs != 0 {
		o.CPUs = p.CPUs
	}
	if o.Idle < 0 && p.Idle != nil {
		o.Idle = *p.Idle
	}
}

// readyLock takes the versions of the project's lock and checks them against what is published now.
func (e *Env) readyLock(base string, out io.Writer) (*Lock, error) {
	l, err := readLock(e.Folder)
	if err != nil {
		return nil, err
	}
	l.onto(e)
	var ask []string
	for _, t := range e.Tools {
		if l.Tools[t].Checksums[platform] != "" {
			ask = append(ask, miseSpec(t, e.Pins))
		}
	}
	return l, l.verify(e, checksums(base, ask, out))
}

// writeLock records what the machine has now, next to its vmgen.yaml, and that it matches the two files.
func (e *Env) writeLock(base string, old *Lock, out io.Writer) error {
	if p, err := ReadProject(e.Folder); err != nil || p == nil {
		return err
	}
	l := lockOf(e, checksums(base, miseSpecs(e.Tools, e.Pins), out))
	if old != nil {
		l.keepSums(old)
	}
	if err := writeProject(e.Folder, LockFile, lockHead, l); err != nil {
		return err
	}
	e.FileSum = projectSum(e.Folder)
	return e.save(base)
}

// pinImages finds the exact image of each running service and keeps the machine on it.
func (e *Env) pinImages(base string, out io.Writer) error {
	if len(e.Services) == 0 {
		return nil
	}
	if e.Images == nil {
		e.Images = map[string]string{}
	}
	before := len(e.Images)
	for _, n := range e.Services {
		if e.Images[n] != "" {
			continue
		}
		image := Services[n].Image
		c := e.SSH(base, false, "podman image inspect --format '{{range .RepoDigests}}{{.}} {{end}}' "+sh.Quote(image))
		c.Stdin = nil
		b, err := c.Output()
		if err != nil {
			return fmt.Errorf("which %s image is running: %w", n, err)
		}
		if f := strings.Fields(string(b)); len(f) > 0 {
			if pin := image + f[0][strings.LastIndex(f[0], "@"):]; pinnedRE.MatchString(pin) {
				e.Images[n] = pin
			}
		}
	}
	if len(e.Images) == before {
		return nil
	}
	if err := e.writeServices(base); err != nil {
		return err
	}
	return e.startServices(base, out)
}

func (e *Env) writeServices(base string) error {
	return os.WriteFile(filepath.Join(e.guestDir(base), "services.sh"), []byte(servicesScript(e.Services, e.Images)), 0o644)
}

// Apply makes an existing machine what the project's vmgen.yaml and vmgen.lock say.
func Apply(base string, e *Env, p *Project, out io.Writer) (restart bool, err error) {
	if e.Try {
		return false, fmt.Errorf("%s is a try machine: it has no project on this computer", e.Name)
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return false, err
	}
	defer unlock()
	var l *Lock
	restart, err = change(base, e, out, func(e *Env) error {
		if err := p.onto(e); err != nil {
			return err
		}
		e.needs()
		if err := e.check(); err != nil {
			return err
		}
		l, err = e.readyLock(base, out)
		return err
	})
	if err != nil {
		return false, err
	}
	if e.PID(base) != 0 {
		if err := e.pinImages(base, out); err != nil {
			return restart, err
		}
	}
	return restart, e.writeLock(base, l, out)
}

// Upgrade moves a machine to the newest versions of what was asked for: "node@22" to the newest 22.
func Upgrade(base string, e *Env, out io.Writer) (restart bool, err error) {
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return false, err
	}
	defer unlock()
	pins, err := newestPins(base, e.Tools, out)
	if err != nil {
		return false, err
	}
	for _, t := range e.Tools {
		if old, now := e.Pins[t], pins[t]; old != now && now != "" {
			fmt.Fprintf(out, "%s: %s -> %s\n", toolName(t), dash(old), now)
		}
	}
	if len(e.Services) > 0 {
		if err := start(base, e, out); err != nil {
			return false, err
		}
		for _, n := range e.Services {
			c := e.SSH(base, false, "podman pull -q "+sh.Quote(Services[n].Image))
			c.Stdin, c.Stdout, c.Stderr = nil, io.Discard, out
			if err := c.Run(); err != nil {
				return false, fmt.Errorf("getting the newest %s: %w", n, err)
			}
		}
	}
	restart, err = change(base, e, out, func(e *Env) error {
		e.Pins, e.Images = pins, nil
		return nil
	})
	if err != nil {
		return false, err
	}
	if err := e.pinImages(base, out); err != nil {
		return restart, err
	}
	if err := e.save(base); err != nil {
		return restart, err
	}
	return restart, e.writeLock(base, nil, out)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// SaveProject writes vmgen.yaml and vmgen.lock from a machine. An existing vmgen.yaml is only replaced with force.
func SaveProject(base string, e *Env, force bool, out io.Writer) error {
	if e.Try {
		return fmt.Errorf("%s is a try machine: it has no project on this computer", e.Name)
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Lstat(filepath.Join(e.Folder, ProjectFile)); err == nil && !force {
		return fmt.Errorf("%s is there already; --force replaces it, with the comments in it", ProjectFile)
	}
	if e.Pins == nil {
		e.Pins = map[string]string{}
	}
	// a machine from before versions were kept gets them now
	vars, err := installTools(base, e.Name, e.Tools, e.Pins, out)
	if err != nil {
		return err
	}
	if err := e.writeGuest(base, vars); err != nil {
		return err
	}
	if e.PID(base) != 0 {
		if err := e.pinImages(base, out); err != nil {
			return err
		}
	}
	if err := writeProject(e.Folder, ProjectFile, projectHead, projectOf(e)); err != nil {
		return err
	}
	return e.writeLock(base, nil, out)
}

func listSum(parts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))[:16]
}

func (e *Env) setupPending() bool { return len(e.Setup) > 0 && e.SetupDone != listSum(e.Setup...) }

// RunSetup runs the project's setup commands when they have not run yet (or changed), then its start
// commands. It does not hold the machine's lock while they run, so a shell can be opened meanwhile.
func RunSetup(base string, e *Env, out io.Writer) error {
	ran := e.setupPending()
	if !ran && e.PID(base) == 0 {
		return nil
	}
	if err := Start(base, e, out); err != nil {
		return err
	}
	if ran {
		for i, cmd := range e.Setup {
			fmt.Fprintf(out, "setup %d of %d: %s\n", i+1, len(e.Setup), strings.TrimSpace(cmd))
			c := e.SSH(base, false, "cd "+sh.Quote(e.Folder)+" && bash -lc "+sh.Quote(cmd))
			c.Stdin, c.Stdout, c.Stderr = nil, out, out
			if err := c.Run(); err != nil {
				return fmt.Errorf("setup command %d failed (%w). The machine is there: vmgen shell %s; vmgen apply %s runs setup again",
					i+1, err, e.Name, e.Name)
			}
		}
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return err
	}
	defer unlock()
	if ran {
		e.SetupDone = listSum(e.Setup...)
		if err := e.save(base); err != nil {
			return err
		}
	}
	return e.runStart(base, out)
}

// runStart runs the project's start commands in the background, as services of the machine so they outlive this
// connection; one that fails is tried again a few times. It does nothing when these commands already run.
func (e *Env) runStart(base string, out io.Writer) error {
	marker := filepath.Join(e.runDir(), "start")
	was, _ := os.ReadFile(marker)
	sum := ""
	if len(e.Start) > 0 {
		sum = listSum(append(append([]string{e.SetupDone}, e.Start...), fmt.Sprint(e.Vars))...)
	}
	if e.setupPending() || string(was) == sum {
		return nil
	}
	u, err := currentUser()
	if err != nil {
		return err
	}
	c := e.SSH(base, false, startScript(e.Start, e.Folder, u.Name))
	c.Stdin = nil
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("start commands: %w: %s", err, strings.TrimSpace(string(b)))
	}
	if sum != "" {
		fmt.Fprintf(out, "started %d background command(s); their output: vmgen log %s start\n", len(e.Start), e.Name)
	}
	return os.WriteFile(marker, []byte(sum), 0o600)
}

func startScript(cmds []string, folder, user string) string {
	var b strings.Builder
	b.WriteString("sudo systemctl stop 'vmgen-start-*' 2>/dev/null; sudo systemctl reset-failed 'vmgen-start-*' 2>/dev/null; true")
	for i, c := range cmds {
		b.WriteString(" && sudo systemd-run -q --expand-environment=no --unit=vmgen-start-" + strconv.Itoa(i+1) +
			" --uid=" + sh.Quote(user) + " --working-directory=" + sh.Quote(folder) +
			" -p Restart=on-failure -p RestartSec=2 -p StartLimitIntervalSec=60 -p StartLimitBurst=5 bash -lc " + sh.Quote(c))
	}
	return b.String()
}

// extensionsScript waits for the server VS Code puts inside at its first connection, and gives it the project's
// extensions. They run inside the machine.
func extensionsScript(list []string) string {
	s := `for _ in $(seq 150); do
  s=$(ls -t ~/.vscode-server/cli/servers/*/server/bin/code-server ~/.vscode-server/bin/*/bin/code-server ~/.vscodium-server/bin/*/bin/codium-server 2>/dev/null | head -1)
  [ -x "$s" ] && break
  sleep 2
done
[ -x "$s" ] && exec "$s" --accept-server-license-terms`
	for _, x := range list {
		s += " --install-extension " + sh.Quote(x)
	}
	return s
}

// InstallExtensions does that in the background, as VS Code may take a while to connect.
func (e *Env) InstallExtensions(base string) error {
	if len(e.Extensions) == 0 {
		return nil
	}
	u, err := currentUser()
	if err != nil {
		return err
	}
	c := e.SSH(base, false, "sudo systemctl stop vmgen-extensions 2>/dev/null; sudo systemctl reset-failed vmgen-extensions 2>/dev/null; "+
		"sudo systemd-run -q --collect --expand-environment=no --unit=vmgen-extensions --uid="+sh.Quote(u.Name)+
		" bash -lc "+sh.Quote(extensionsScript(e.Extensions)))
	c.Stdin = nil
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("extensions: %w: %s", err, strings.TrimSpace(string(b)))
	}
	return nil
}

// check is Options.check for an environment.
func (e *Env) check() error {
	o := Options{Name: e.Name, Packages: e.Packages, Services: e.Services, Ports: e.Ports, Memory: e.Memory, CPUs: e.CPUs, Idle: e.Idle}
	return o.check()
}

// dropPins forgets versions of what the machine no longer has.
func (e *Env) dropPins() {
	has := func(list []string) func(string, string) bool {
		return func(k, _ string) bool {
			for _, x := range list {
				if x == k {
					return false
				}
			}
			return true
		}
	}
	maps.DeleteFunc(e.Pins, has(e.Tools))
	maps.DeleteFunc(e.Images, has(e.Services))
}
