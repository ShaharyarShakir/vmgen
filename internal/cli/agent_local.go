package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/agent"
	"vmgen/internal/ai"
	"vmgen/internal/hub"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/space"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// localTarget runs agents in a space of their own on this computer's hub: only the project folder, no
// ssh agent, no dotfiles, limited memory, CPU and processes.
type localTarget struct{ base string }

// Limits of one agent machine.
const agentLimits = "MemoryMax=2G MemorySwapMax=0 CPUQuota=200% TasksMax=1024"

type localKeys struct{ base string }

func (k localKeys) New(label string, ttl time.Duration) (string, string, error) {
	key, err := ai.NewRunKey(k.base, label, ttl)
	if err != nil {
		return "", "", err
	}
	return key, ai.KeyID(key), nil
}

func (k localKeys) Revoke(id string) error {
	for _, info := range ai.Keys(k.base) {
		if info.ID == id {
			return ai.RevokeKey(k.base, id)
		}
	}
	return nil
}

func (t localTarget) Check(r *agent.Run, a agent.Adapter) error {
	home, err := os.UserHomeDir()
	if err != nil || !underDir(r.Folder, home) {
		return fmt.Errorf("%s is outside your home folder", r.Folder)
	}
	if st, err := os.Stat(r.Folder); err != nil || !st.IsDir() {
		return fmt.Errorf("no such folder: %s", r.Folder)
	}
	if err := checkProjectFolder(home, t.base, r.Folder); err != nil {
		return err
	}
	h, err := hub.PickHub(t.base, "")
	if err != nil {
		return err
	}
	if _, ok := hub.HubPath(registry.Shares(t.base, h), r.Folder); !ok {
		return fmt.Errorf("hub %s does not see %s (see: vmgen hub projects)", h, r.Folder)
	}
	r.Hub = h
	port, err := strconv.Atoi(svcPort())
	if err != nil || !registry.Listening(port) {
		return errors.New("the AI gateway is not running: start it with  vmgen service install  (or vmgen serve)")
	}
	r.Port = port
	if v := ai.LoadVault(t.base); a.NeedsAI && !(v.Anthropic.Enabled && v.Anthropic.APIKey != "") {
		return fmt.Errorf("%s needs an Anthropic API key in vmgen's key vault (web UI, AI page); your own login is never copied into an agent space", a.Name)
	}
	return nil
}

func (t localTarget) Prepare(r *agent.Run, a agent.Adapter) error {
	hm, err := registry.Load(t.base, r.Hub)
	if err != nil {
		return err
	}
	if !vmrun.Listening(hm) {
		if err := cmdStart([]string{r.Hub}); err != nil {
			return err
		}
	}
	if len(a.Tools) > 0 {
		ui.Info("installing %s into the shared tool store (once)", a.Name)
		if err := toolchain.Install(t.base, a.Tools, os.Stderr, os.Stderr); err != nil {
			return err
		}
	}
	ensureHubToolShares(t.base, r.Hub)
	suite, err := hub.ResolveDistro("fedora")
	if err != nil {
		return err
	}
	const pkgs = "git curl tar gzip openssh-clients xz" // the same shared base as a plain space
	user := sh.EnvUser()
	if user == "" || user == "root" {
		return fmt.Errorf("agents never run as root: set USER to your user name")
	}
	bind := hub.CreateOpts{Binds: []string{r.Folder + ":/workspace"}}
	if r.Sandbox { // the machine gets the overlay's merged view, never the folder itself
		lower, ok := hub.HubPath(registry.Shares(t.base, r.Hub), r.Folder)
		if !ok {
			return fmt.Errorf("hub %s does not see %s", r.Hub, r.Folder)
		}
		script, err := overlayScript(r.ID, lower)
		if err != nil {
			return err
		}
		if _, err := t.hubRoot(r, script); err != nil {
			return fmt.Errorf("could not set up the sandbox: %w", err)
		}
		bind = hub.CreateOpts{HubBinds: []string{overlayDir(r.ID) + "/merged:/workspace"}}
	}
	if err := hub.Create(t.base, r.Machine, hub.CreateOpts{
		Hub: r.Hub, Distro: suite.Distro, User: user, NoHost: true, NoDotfiles: true,
		Packages: pkgs, BasePackages: pkgs, Fast: true,
		Binds: bind.Binds, HubBinds: bind.HubBinds,
	}); err != nil {
		return err
	}
	if err := hub.WaitMachine(t.base, r.Hub, r.Machine); err != nil { // private network, then start
		return err
	}
	if _, err := t.hubRoot(r, "systemctl set-property "+sh.Quote("systemd-nspawn@"+r.Machine+".service")+" "+agentLimits); err != nil {
		return fmt.Errorf("could not set the limits: %w", err)
	}
	if _, err := t.machineRoot(r, dropSudoScript(user)); err != nil {
		return fmt.Errorf("could not take sudo away from the agent's user: %w", err)
	}
	script, err := hub.BridgeScript(r.Machine, []hub.Bridge{{Port: r.Port, Out: true, Target: fmt.Sprintf("10.0.2.2:%d", r.Port)}})
	if err != nil {
		return err
	}
	out, err := t.hubRoot(r, script)
	if err != nil || strings.Contains(out, "VMGEN:BUSY=") {
		return fmt.Errorf("could not connect the run to the gateway: %v %s", err, out)
	}
	return nil
}

// dropSudoScript: a space's user may normally use sudo. An agent's user may not become root, also not inside
// its own space (without user namespaces, root there is too close to root in the hub).
func dropSudoScript(user string) string {
	return fmt.Sprintf(`set -u
U=%s
for g in wheel sudo; do gpasswd -d "$U" "$g" >/dev/null 2>&1 || true; done
rm -f /etc/sudoers.d/*
sed -i '/NOPASSWD/s/^[^#]/# &/' /etc/sudoers 2>/dev/null || true
passwd -l root >/dev/null 2>&1 || true
if command -v sudo >/dev/null 2>&1 && runuser -u "$U" -- sudo -n true >/dev/null 2>&1; then echo "$U can still use sudo" >&2; exit 1; fi
`, sh.Quote(user))
}

func (t localTarget) GatewayURL(r *agent.Run) (string, error) {
	return fmt.Sprintf("http://127.0.0.1:%d/api/v1/ai", r.Port), nil
}

// hubRoot and machineRoot send the script on stdin: a command line would show up in process lists and in
// the hub's sudo log, and the start script holds the run's key.
func (t localTarget) hubRoot(r *agent.Run, script string) (string, error) {
	return t.pipe(r, script, "bash", "-s")
}

func (t localTarget) machineRoot(r *agent.Run, script string) (string, error) {
	return t.pipe(r, script, "systemd-run", "--quiet", "--wait", "--collect", "--pipe", "-M", r.Machine, "/bin/bash", "-s")
}

func (t localTarget) pipe(r *agent.Run, script string, argv ...string) (string, error) {
	c, err := space.HubSudo(t.base, r.Hub, false, argv...)
	if err != nil {
		return "", err
	}
	var out, errOut bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = strings.NewReader(script), &out, &errOut
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

var envNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// storePaths turns tool store entries into the bin folders a machine sees under /opt/vmgen-tools.
func storePaths(base string, tools []string) ([]string, error) {
	var out []string
	for _, tool := range tools {
		c, err := toolchain.MiseCmd(base, "where", tool)
		if err != nil {
			return nil, err
		}
		b, err := c.Output()
		if err != nil {
			return nil, fmt.Errorf("%s is not in the tool store: %w", tool, err)
		}
		rel, err := filepath.Rel(toolchain.ToolsDir(base), strings.TrimSpace(string(b)))
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("%s is installed outside the tool store", tool)
		}
		out = append(out, "/opt/vmgen-tools/"+rel+"/bin")
	}
	return out, nil
}

// startScript runs inside the machine as root. It writes the job into the user's ~/.vmgen-agent and starts
// it as a unit of that user, with the budget enforced there too.
func startScript(user string, j agent.Job, paths []string) (string, error) {
	var env strings.Builder
	for k, v := range j.Env {
		if !envNameRe.MatchString(k) {
			return "", fmt.Errorf("bad variable name %q", k)
		}
		env.WriteString("export " + k + "=" + sh.Quote(v) + "\n")
	}
	if len(paths) > 0 {
		env.WriteString("export PATH=" + sh.Quote(strings.Join(paths, ":")) + ":$PATH\n")
	}
	var cmd []string
	for _, w := range j.Command {
		if w == agent.TaskArg {
			cmd = append(cmd, `"$(cat "$d/task")"`)
		} else {
			cmd = append(cmd, sh.Quote(w))
		}
	}
	run := fmt.Sprintf(`d="$HOME/.vmgen-agent"
. "$d/env"
rm -f "$d/env"
cd /workspace || exit 125
timeout -k 30 %d %s </dev/null >"$d/log" 2>&1
echo $? >"$d/exit"
`, int(j.Budget.Seconds()), strings.Join(cmd, " "))
	b := func(s string) string { return "echo " + b64(s) + " | base64 -d" }
	return fmt.Sprintf(`set -eu
U=%s
H=$(getent passwd "$U" | cut -d: -f6)
d="$H/.vmgen-agent"
install -d -m 700 -o "$U" "$d"
%s >"$d/env"
%s >"$d/task"
%s >"$d/run.sh"
chown -R "$U": "$d"
chmod 600 "$d/env"
systemd-run --quiet --unit=vmgen-agent --uid="$U" -p OOMPolicy=continue /bin/bash "$d/run.sh"
`, sh.Quote(user), b(env.String()), b(j.Task), b(run)), nil
}

func (t localTarget) Start(r *agent.Run, j agent.Job) error {
	paths, err := storePaths(t.base, j.Tools)
	if err != nil {
		return err
	}
	// a run that cannot reach the gateway does not start
	if _, err := t.machineRoot(r, fmt.Sprintf("for i in 1 2 3 4 5 6 7 8 9 10; do curl -s -o /dev/null --max-time 3 http://127.0.0.1:%d/ && exit 0; sleep 1; done; exit 1\n", r.Port)); err != nil {
		return fmt.Errorf("the gateway is not reachable from the run: %w", err)
	}
	script, err := startScript(sh.EnvUser(), j, paths)
	if err != nil {
		return err
	}
	_, err = t.machineRoot(r, script)
	return err
}

// userFile reads a file of the run's folder in the machine.
func userFile(user, name string) string {
	return "cat \"$(getent passwd " + sh.Quote(user) + " | cut -d: -f6)/.vmgen-agent/" + name + "\" 2>/dev/null || true\n"
}

func (t localTarget) Status(r *agent.Run) (agent.Status, error) {
	// never boot a stopped hub just to look
	if hm, err := registry.Load(t.base, r.Hub); err != nil || !vmrun.Listening(hm) {
		return agent.Status{}, nil
	}
	if space.MachineState(t.base, r.Hub, r.Machine) != "running" {
		return agent.Status{}, nil
	}
	out, err := t.machineRoot(r, "echo \"unit=$(systemctl is-active vmgen-agent 2>/dev/null)\"\necho \"exit=$("+strings.TrimSpace(userFile(sh.EnvUser(), "exit"))+")\"\n")
	if err != nil {
		return agent.Status{}, err
	}
	return parseStatus(out), nil
}

func parseStatus(out string) agent.Status {
	var st agent.Status
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, "exit="); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				st.Exit = &n
			}
		}
		if v, ok := strings.CutPrefix(l, "unit="); ok {
			st.Running = v == "active" || v == "activating"
		}
	}
	if st.Exit != nil {
		st.Running = false
	}
	return st
}

func (t localTarget) Logs(r *agent.Run) (string, error) {
	if hm, err := registry.Load(t.base, r.Hub); err != nil || !vmrun.Listening(hm) {
		return "", fmt.Errorf("the hub is stopped")
	}
	return t.machineRoot(r, userFile(sh.EnvUser(), "log"))
}

// Stop powers the machine off. Its disk stays until Remove.
func (t localTarget) Stop(r *agent.Run) error {
	hm, err := registry.Load(t.base, r.Hub)
	if err != nil || !vmrun.Listening(hm) {
		return nil
	}
	_, err = t.hubRoot(r, fmt.Sprintf(`M=%s
machinectl show "$M" >/dev/null 2>&1 || exit 0
machinectl terminate "$M" || true
for i in $(seq 1 40); do machinectl show "$M" >/dev/null 2>&1 || exit 0; sleep 0.5; done
exit 1
`, sh.Quote(r.Machine)))
	if err == nil && r.Sandbox {
		_, err = t.hubRoot(r, unmountScript(r.ID))
	}
	return err
}

func (t localTarget) Remove(r *agent.Run) error {
	if r.Hub == "" || !registry.Exists(t.base, r.Hub) {
		return nil // no hub, so no machine
	}
	// removal needs the hub: boot it if it is stopped
	hm, err := registry.Load(t.base, r.Hub)
	if err != nil {
		return err
	}
	if !vmrun.Listening(hm) {
		if err := cmdStart([]string{r.Hub}); err != nil {
			return err
		}
	}
	if err := hub.RemoveMachine(t.base, r.Hub, r.Machine); err != nil {
		return err
	}
	if r.Sandbox {
		_, err := t.hubRoot(r, unmountScript(r.ID)+"rm -rf --one-file-system "+sh.Quote(overlayDir(r.ID))+"\n")
		return err
	}
	return nil
}

// attach opens a shell as the run's user in its project folder. Nothing of yours is forwarded.
func (t localTarget) attach(r *agent.Run, stdin io.Reader, stdout, stderr io.Writer) error {
	c, err := space.HubSudo(t.base, r.Hub, true, "systemd-run", "--quiet", "--wait", "--collect", "--pty", "-M", r.Machine,
		"--uid="+sh.EnvUser(), "--setenv=TERM=xterm-256color", "--working-directory=/workspace", "/bin/bash", "-l")
	if err != nil {
		return err
	}
	c.Stdin, c.Stdout, c.Stderr = stdin, stdout, stderr
	return c.Run()
}
