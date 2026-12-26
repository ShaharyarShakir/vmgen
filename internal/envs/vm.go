package envs

import (
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/sh"
	"vmgen/internal/toolchain"
)

// Create makes an environment: the base disk (once), its tools in the shared store, its own disk, and its
// settings. It boots it once to install extra Debian packages, then leaves it running.
func Create(base string, o Options, out io.Writer) (*Env, error) {
	if err := o.check(); err != nil {
		return nil, err
	}
	var folder string
	var err error
	if o.Try {
		u, uerr := currentUser()
		if uerr != nil {
			return nil, uerr
		}
		folder = tryFolder("/home/"+u.Name, o.Name)
	} else if folder, err = projectFolder(ProjectRoot(o.Folder)); err != nil {
		return nil, err
	}
	with, err := expand(o.Sets)
	if err != nil {
		return nil, err
	}
	e := &Env{Name: o.Name, Folder: folder, Sets: o.Sets, Tools: with.Tools, Packages: union(with.Packages, o.Packages),
		Services: union(with.Services, o.Services), Ports: o.Ports, Allow: o.Allow, Git: o.Git, Try: o.Try, Sites: o.Sites, Pins: map[string]string{},
		Memory: o.Memory, CPUs: o.CPUs, Idle: o.Idle, Created: time.Now().UTC().Truncate(time.Second)}
	if err := checkServices(e.Services); err != nil {
		return nil, err
	}
	e.needs()
	if o.Repo {
		if e.Repo, e.Worktree, err = FindRepo(e.Folder); err != nil {
			return nil, err
		}
	}
	if err := e.checkTry(); err != nil {
		return nil, err
	}
	if p := o.Project; p != nil {
		e.Vars, e.Setup, e.Start, e.Extensions = p.Env, p.Setup, p.Start, p.Extensions
	}
	unlock, err := lock(base, e.Name, out)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, err := os.Stat(e.dir(base)); err == nil {
		return nil, fmt.Errorf("environment %q already exists (vmgen shell %s)", e.Name, e.Name)
	}
	if err := folderFree(base, folder); err != nil {
		return nil, err
	}
	if err := CheckHost(); err != nil {
		return nil, err
	}
	if e.Base, err = EnsureBase(base, out); err != nil {
		return nil, err
	}
	var l *Lock
	if o.Project != nil {
		if l, err = e.readyLock(base, out); err != nil {
			return nil, err
		}
	}
	vars, err := installTools(base, e.Name, e.Tools, e.Pins, out)
	if err != nil {
		os.Remove(toolConfig(base, e.Name))
		return nil, err
	}
	sums := make(chan struct{})
	go func() {
		defer close(sums)
		if o.Project != nil {
			checksums(base, miseSpecs(e.Tools, maps.Clone(e.Pins)), out) // for writeLock; it takes a while, so meanwhile
		}
	}()
	if err := os.MkdirAll(e.dir(base), 0o700); err != nil {
		return nil, err
	}
	fail := func(err error) (*Env, error) {
		os.RemoveAll(e.dir(base))
		os.Remove(toolConfig(base, e.Name))
		return nil, err
	}
	if err := e.writeGuest(base, vars); err != nil {
		return fail(err)
	}
	if b, err := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", "-F", "raw",
		"-b", baseDisk(base, e.Base), e.Disk(base)).CombinedOutput(); err != nil {
		return fail(fmt.Errorf("qemu-img: %v: %s", err, b))
	}
	if err := e.saveNew(base, out); err != nil {
		return fail(err)
	}
	if err := start(base, e, out); err != nil {
		return e, err
	}
	if len(e.Packages) > 0 {
		fmt.Fprintf(out, "installing %s\n", strings.Join(e.Packages, " "))
		c := e.SSH(base, false, "sudo /usr/local/sbin/vmgen-packages")
		c.Stdout, c.Stderr = out, out
		if err := c.Run(); err != nil {
			return e, fmt.Errorf("installing packages failed: %w", err)
		}
		if len(e.Services) > 0 {
			if err := e.startServices(base, out); err != nil {
				return e, err
			}
		}
		if e.GPU() {
			// the GPU needs the kernel that is on the disk now, so start it again
			if err := e.copyKernel(base); err != nil {
				return e, err
			}
			fmt.Fprintln(out, "starting again with the GPU")
			if err := stop(base, e); err != nil {
				return e, err
			}
			if err := start(base, e, out); err != nil {
				return e, err
			}
		} else if e.GUI() || e.Mic() {
			e.stopHelper()
			e.ensureHelper(base, out)
		}
	}
	if o.Project != nil {
		if err := e.pinImages(base, out); err != nil {
			return e, err
		}
		<-sums
		return e, e.writeLock(base, l, out)
	}
	return e, nil
}

// folderFree says no when a folder already has an environment.
func folderFree(base, folder string) error {
	for _, o := range List(base) {
		if o.Folder == folder && !o.Try {
			return fmt.Errorf("%s already has an environment: %s (vmgen shell %s)", folder, o.Name, o.Name)
		}
	}
	return nil
}

// saveNew saves a new environment. It looks at the folder once more: another "vmgen new" may have taken it,
// under another name, while this one installed tools.
func (e *Env) saveNew(base string, out io.Writer) error {
	unlock, err := lock(base, newLock, out)
	if err != nil {
		return err
	}
	defer unlock()
	if err := folderFree(base, e.Folder); err != nil {
		return err
	}
	return e.save(base)
}

// writeGuest writes the files the machine reads at boot (the read-only "vmgen" share).
func (e *Env) writeGuest(base string, vars map[string]string) error {
	u, err := currentUser()
	if err != nil {
		return err
	}
	if e.Try {
		vars = tryVars(vars)
	}
	if e.GUI() {
		vars = withWindowVars(vars)
	}
	if e.GPU() {
		// windows go through waypipe without the GPU, so Vulkan copies each frame into ordinary memory
		vars = withVar(vars, "MESA_VK_WSI_DEBUG", "sw")
	}
	if e.Mic() {
		vars = withSoundVars(vars)
	}
	if e.Git {
		vars = withVar(vars, "GIT_CONFIG_SYSTEM", guestGitConfig)
	}
	if len(e.Services) > 0 {
		// podman looks here; an ssh command does not always have it
		vars = withVar(vars, "XDG_RUNTIME_DIR", fmt.Sprintf("/run/user/%d", u.UID))
	}
	for k, v := range e.Vars {
		vars = withVar(vars, k, v)
	}
	environment, profile, err := guestFiles(vars, "/home/"+u.Name)
	if err != nil {
		return err
	}
	profile += shortPrompt
	// a login lands in the project folder, unless vmgen shell already went to a folder in it
	profile += "if [ \"$PWD\" = \"$HOME\" ]; then cd " + sh.Quote(e.Folder) + " 2>/dev/null; fi\n"
	conf := fmt.Sprintf("NAME=%s\nVMUSER=%s\nPROJECT=%s\nIDLE=%d\n", e.Name, u.Name, sh.Quote(e.Folder), e.Idle) + e.repoMount()
	d := e.guestDir(base)
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	if err := e.writeGitConfig(base); err != nil {
		return err
	}
	if _, err := e.writeKeys(base); err != nil {
		return err
	}
	for n, c := range map[string]string{
		"env.conf": conf, "environment": environment, "profile.sh": profile,
		"packages": strings.Join(e.Packages, " ") + "\n", "services.sh": servicesScript(e.Services, e.Images),
	} {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// shortPrompt makes the prompt name only the folder you are in (user@machine:folder$), not its whole path.
// ~/.bashrc sets PS1 after this file is read, so it is changed when the first prompt is shown; a prompt
// without \w, or a PROMPT_COMMAND of your own, is left alone.
const shortPrompt = `[ -n "$PROMPT_COMMAND" ] || export PROMPT_COMMAND='PS1=${PS1//\\w/\\W}'
`

func withVar(tools map[string]string, k, v string) map[string]string {
	vars := map[string]string{k: v}
	for name, value := range tools {
		vars[name] = value
	}
	return vars
}

// startServices makes the containers inside match the environment, showing what Podman says.
func (e *Env) startServices(base string, out io.Writer) error {
	if len(e.Services) > 0 {
		fmt.Fprintf(out, "starting %s (the first time downloads them)\n", strings.Join(e.Services, " "))
	}
	c := e.SSH(base, false, servicesCommand)
	c.Stdin, c.Stdout, c.Stderr = nil, out, out
	if err := c.Run(); err != nil {
		return fmt.Errorf("starting services failed (try again: vmgen run %s -- %s): %w", e.Name, servicesCommand, err)
	}
	return nil
}

// withSoundVars points programs at the machine's sound server, which only has the microphone.
func withSoundVars(tools map[string]string) map[string]string {
	vars := map[string]string{"PULSE_SERVER": guestPulse}
	for k, v := range tools {
		vars[k] = v
	}
	return vars
}

// withWindowVars adds what toolkits read to draw on the machine's display, by the CPU.
func withWindowVars(tools map[string]string) map[string]string {
	vars := map[string]string{
		"WAYLAND_DISPLAY":              guestDisplay,
		"XDG_SESSION_TYPE":             "wayland",
		"ELECTRON_OZONE_PLATFORM_HINT": "auto",
		"ZED_ALLOW_EMULATED_GPU":       "1", // GPUI otherwise warns about drawing without a GPU
	}
	for k, v := range tools {
		vars[k] = v
	}
	return vars
}

func keyPath(base string) string { return filepath.Join(Dir(base), ".ssh", "id_ed25519") }

// sshKey returns vmgen's own public key for the machines, making it the first time.
func sshKey(base string) (string, error) {
	k := keyPath(base)
	if !isFile(k) {
		if err := os.MkdirAll(filepath.Dir(k), 0o700); err != nil {
			return "", err
		}
		if b, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "vmgen", "-f", k).CombinedOutput(); err != nil {
			return "", fmt.Errorf("ssh-keygen: %v: %s", err, b)
		}
	}
	b, err := os.ReadFile(k + ".pub")
	return string(b), err
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

type share struct {
	tag, dir string
	readonly bool
}

func (e *Env) shares(base string) []share {
	s := []share{
		{"vmgen", e.guestDir(base), true},
		{"tools", toolchain.ToolsDir(base), true},
	}
	if e.Try {
		// a cache of its own, and no folder of this computer
		return append(s, share{"cache", filepath.Join(e.dir(base), "cache"), false})
	}
	s = append(s, share{"cache", toolchain.CacheDir(base), false}, share{"project", e.Folder, false})
	if e.Repo != "" && !e.noRepo {
		ok, _ := canLayer()
		s = append(s, share{"repo", e.Repo, !ok})
	}
	return s
}

// Start boots the environment in the background and waits for its ssh. It does nothing when it runs.
func Start(base string, e *Env, out io.Writer) error {
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return err
	}
	defer unlock()
	return start(base, e, out)
}

// upFile is made once ssh has answered. A running machine without it was left by a start that was cut short.
func (e *Env) upFile() string { return filepath.Join(e.runDir(), "up") }

// start is Start for a caller that holds the machine's lock.
func start(base string, e *Env, out io.Writer) (err error) {
	e.adopt(base)
	if e.PID(base) != 0 {
		if err := e.resume(base, out); err != nil {
			return err
		}
		if !isFile(e.upFile()) {
			if err := waitSSH(e.SSHPort(base), 60*time.Second, nil); err != nil {
				return fmt.Errorf("%s runs but does not answer: %v (vmgen log %s; vmgen stop %s, then start it)",
					e.Name, err, e.Name, e.Name)
			}
			if err := os.MkdirAll(e.runDir(), 0o700); err != nil {
				return err
			}
			_ = os.WriteFile(e.upFile(), nil, 0o600)
		}
		e.ensureHelper(base, out)
		return nil
	}
	if err := CheckHost(); err != nil {
		return err
	}
	if e.Try {
		if err := os.MkdirAll(filepath.Join(e.dir(base), "cache"), 0o700); err != nil {
			return err
		}
	} else if _, err := os.Stat(e.Folder); err != nil {
		return fmt.Errorf("the project folder is gone: %s", e.Folder)
	}
	kp, err := Kernel(base, out)
	if err != nil {
		return err
	}
	if !isFile(baseDisk(base, e.Base)) {
		return fmt.Errorf("its base disk %s is missing; make the environment again", e.Base)
	}
	_ = toolchain.EnsureCaches(base)
	if e.toolsGone(base) {
		if e.Pins == nil {
			e.Pins = map[string]string{}
		}
		vars, err := installTools(base, e.Name, e.Tools, e.Pins, out)
		if err != nil {
			return fmt.Errorf("a tool it uses was removed from the store, and: %w", err)
		}
		if err := e.writeGuest(base, vars); err != nil {
			return err
		}
		if err := e.save(base); err != nil {
			return err
		}
	}
	if err := e.sealGuestFiles(base); err != nil {
		return err
	}
	// your git settings as they are now
	if err := e.writeGitConfig(base); err != nil {
		fmt.Fprintln(out, err)
	}
	if msg := memoryWarning(base, e); msg != "" {
		fmt.Fprintln(out, msg)
	}
	start := time.Now()
	// VMGEN_TIMES=1 prints how long each step of a start took
	step := func(what string) {
		if os.Getenv("VMGEN_TIMES") != "" {
			fmt.Fprintf(out, "  %-10s %s\n", what, time.Since(start).Round(time.Millisecond))
		}
	}
	run := e.runDir()
	e.killServers()
	os.RemoveAll(run)
	// a start that fails leaves nothing running
	var started []*exec.Cmd
	defer func() {
		if err != nil {
			for _, c := range started {
				_ = c.Process.Kill()
			}
			e.killServers()
		}
	}()
	if err := os.MkdirAll(run, 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(e.dir(base), "qemu.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	// each virtiofsd serves one folder and exits when the machine is off; start them all, then wait
	sandbox, why := FileSandbox()
	if why != "" {
		fmt.Fprintf(out, "note: the servers of the shared folders run without their sandbox here (%s)\n", why)
	}
	if e.Repo != "" {
		// again at each start: the main repository can change, also from another machine
		err := checkRepo(e.Repo, e.Worktree)
		e.noRepo = err != nil
		if err != nil {
			fmt.Fprintf(out, "note: git does not work inside: %v\n", err)
		} else if ok, why := canLayer(); !ok {
			fmt.Fprintf(out, "note: git inside can read the repository but not commit (%s)\n", why)
		}
	}
	shares := e.shares(base)
	for _, s := range shares {
		args := []string{"--socket-path=" + filepath.Join(run, s.tag+".sock"), "--shared-dir=" + s.dir,
			"--sandbox", sandbox, "--cache", "auto"}
		if s.readonly {
			args = append(args, "--readonly")
		}
		v := exec.Command("virtiofsd", args...)
		if s.tag == "repo" && !s.readonly {
			v = repoServer(e.Repo, e.Worktree, args)
		}
		if s.tag == "cache" && !e.Try {
			if layered, why := canLayer(); layered {
				v, err = e.layeredServer(base, args)
				if err != nil {
					return err
				}
			} else {
				fmt.Fprintf(out, "note: this machine writes into the download cache all machines share (%s)\n", why)
			}
		}
		v.Stdout, v.Stderr = logf, logf
		v.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := v.Start(); err != nil {
			return fmt.Errorf("virtiofsd: %w", err)
		}
		started = append(started, v)
		go func() { _ = v.Wait() }()
	}
	for _, s := range shares {
		if !waitFile(filepath.Join(run, s.tag+".sock"), 5*time.Second) {
			return fmt.Errorf("virtiofsd for %s did not start; see %s", s.dir, logf.Name())
		}
	}
	step("virtiofsd")
	port, err := freePort()
	if err != nil {
		return err
	}
	if !e.Try {
		if err := e.startNetwork(run, port, logf); err != nil {
			return err
		}
	}
	step("network")
	gpuKernel, initrd, gpu := e.gpuKernel(base)
	gpu = gpu && e.GPU()
	if gpu {
		kp = gpuKernel
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	args := e.qemuArgs(base, kp, run, port, self)
	if gpu {
		args = gpuArgs(args, initrd)
	}
	q := exec.Command("qemu-system-x86_64", args...)
	if gpu {
		dir, err := hostVulkan(base, out)
		if err != nil {
			return err
		}
		if dir != "" {
			q.Env = libraryPath(os.Environ(), dir)
		}
	}
	q.Stdout, q.Stderr = logf, logf
	q.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := q.Start(); err != nil {
		return fmt.Errorf("qemu: %w", err)
	}
	started = append(started, q)
	exited := make(chan struct{})
	go func() { _ = q.Wait(); close(exited) }()
	_ = os.WriteFile(filepath.Join(e.dir(base), "pid"), []byte(strconv.Itoa(q.Process.Pid)), 0o600)
	_ = os.WriteFile(filepath.Join(e.dir(base), "port"), []byte(strconv.Itoa(port)), 0o600)
	step("qemu")
	if err := waitSSH(port, 60*time.Second, exited); err != nil {
		_ = q.Process.Kill()
		<-exited
		return fmt.Errorf("%s did not come up: %v (see %s and %s)", e.Name, err, e.ConsoleLog(base), logf.Name())
	}
	_ = os.WriteFile(e.upFile(), nil, 0o600)
	fmt.Fprintf(out, "%s is up (%s)\n", e.Name, time.Since(start).Round(10*time.Millisecond))
	if gpu {
		// Debian lets only the "render" group use it, and the machine has one user
		c := e.SSH(base, false, "sudo chmod 666 /dev/dri/renderD128")
		c.Stdin = nil
		if b, err := c.CombinedOutput(); err != nil {
			fmt.Fprintf(out, "note: the GPU is not usable: %v: %s\n", err, b)
		}
	}
	if e.Try {
		c := e.SSH(base, false, aptProxy+" && "+noLookups)
		c.Stdin = nil
		if b, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("setting up the network inside: %v: %s", err, b)
		}
	}
	e.ensureHelper(base, out)
	step("helper")
	if err := e.runStart(base, out); err != nil {
		fmt.Fprintln(out, err) // the machine itself is fine
	}
	return nil
}

func (e *Env) qemuArgs(base, kernelPath, run string, port int, self string) []string {
	netdev := "stream,id=n,server=off,addr.type=unix,addr.path=" + qemuPath(passtSock(run))
	if e.Try {
		netdev = tryNetArgs(self, e.Name, port)
	}
	cmdline := "console=ttyS0 root=/dev/vda1 rw quiet loglevel=3 reboot=t panic=-1 systemd.firstboot=off " +
		"systemd.show_status=false"
	args := machineArgs(kernelPath, e.Memory, e.CPUs, cmdline)
	args = append(args,
		// the name also tells vmgen the ssh port of a machine it lost track of
		"-name", fmt.Sprintf("vmgen-%s-ssh-%d", e.Name, port),
		"-chardev", "file,id=con,path="+qemuPath(e.ConsoleLog(base)), "-serial", "chardev:con",
		"-drive", "id=root,if=none,format=qcow2,discard=unmap,file="+qemuPath(e.Disk(base)),
		"-device", "virtio-blk-pci,drive=root",
		"-netdev", netdev, "-device", "virtio-net-pci,netdev=n",
		// memory the machine frees goes back to this computer within seconds
		"-device", "virtio-balloon-pci,free-page-reporting=on",
		"-qmp", "unix:"+qemuPath(filepath.Join(run, "qmp.sock"))+",server=on,wait=off",
	)
	for i, s := range e.shares(base) {
		id := "fs" + strconv.Itoa(i)
		args = append(args, "-chardev", "socket,id="+id+",path="+qemuPath(filepath.Join(run, s.tag+".sock")),
			"-device", "vhost-user-fs-pci,chardev="+id+",tag="+s.tag)
	}
	return args
}

// waitSSH waits until sshd answers with its banner.
func waitSSH(port int, d time.Duration, exited <-chan struct{}) error {
	addr := "127.0.0.1:" + strconv.Itoa(port)
	for end := time.Now().Add(d); time.Now().Before(end); {
		select {
		case <-exited:
			return fmt.Errorf("the machine stopped")
		default:
		}
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			b := make([]byte, 4)
			n, _ := io.ReadFull(c, b)
			c.Close()
			if n == 4 && string(b) == "SSH-" {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("no ssh after %s", d)
}

// SSH returns an ssh command into a running environment. With tty, it asks for a terminal.
// remote is run by the user's login shell there; callers quote what they put in it.
func (e *Env) SSH(base string, tty bool, remote string) *exec.Cmd {
	args := e.sshOptions(base)
	if tty {
		args = append(args, "-t")
	} else {
		args = append(args, "-T")
	}
	args = append(args, "-p", strconv.Itoa(e.SSHPort(base)), "127.0.0.1")
	if remote != "" {
		args = append(args, "--", remote)
	}
	c := exec.Command("ssh", args...)
	c.Stdin = os.Stdin
	return c
}

func (e *Env) sshOptions(base string) []string {
	u, _ := currentUser()
	return []string{"-F", "none", "-i", keyPath(base), "-l", u.Name,
		"-o", "IdentitiesOnly=yes", "-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=" + filepath.Join(e.dir(base), "known_hosts"),
		"-o", "HostKeyAlias=" + e.Name + ".vmgen", "-o", "LogLevel=ERROR",
		"-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4",
		"-o", "ControlMaster=auto", "-o", "ControlPath=" + filepath.Join(e.runDir(), "ssh"), "-o", "ControlPersist=30"}
}

// Stop powers the machine off: the power button first (through QEMU, so it works even when ssh does not),
// then a kill when it is not off within 15 seconds.
func Stop(base string, e *Env) error {
	unlock, err := e.lockEnv(base, os.Stderr)
	if err != nil {
		return err
	}
	defer unlock()
	return stop(base, e)
}

// stop is Stop for a caller that holds the machine's lock.
func stop(base string, e *Env) error {
	e.adopt(base)
	pid := e.PID(base)
	if pid == 0 {
		return nil
	}
	e.stopHelper()
	if e.GPU() {
		// an upgrade inside may have brought a newer kernel
		if err := e.copyKernel(base); err != nil {
			fmt.Fprintln(os.Stderr, "note:", err)
		}
	}
	if _, err := qmp(e.qmpSock(), "system_powerdown", nil); err != nil {
		// machines started before the control socket existed
		c := e.SSH(base, false, "sudo systemctl poweroff")
		c.Stdin = nil
		_ = c.Start()
		go func() { _ = c.Wait() }()
		time.AfterFunc(10*time.Second, func() { _ = c.Process.Kill() })
	}
	for i := 0; i < 150 && e.PID(base) != 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if e.PID(base) != 0 {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for i := 0; i < 30 && e.PID(base) != 0; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if e.PID(base) != 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	os.RemoveAll(e.runDir())
	os.Remove(filepath.Join(e.dir(base), "pid"))
	return nil
}

// Remove deletes an environment (stopping it first) and base disks nothing uses. The project folder stays.
func Remove(base string, e *Env) error {
	unlock, err := e.lockEnv(base, os.Stderr)
	if err != nil {
		return err
	}
	defer unlock()
	if err := stop(base, e); err != nil {
		return err
	}
	if err := os.RemoveAll(e.dir(base)); err != nil {
		return err
	}
	os.Remove(toolConfig(base, e.Name))
	u, _ := currentUser()
	if _, sum, err := latestImage(base); err == nil {
		RemoveUnusedBases(base, baseKey(sum, u))
	}
	return nil
}

// latestImage is the newest Debian image already downloaded.
func latestImage(base string) (string, string, error) {
	m, _ := filepath.Glob(filepath.Join(cacheDir(base, "images"), "debian-13-*.qcow2"))
	var best string
	var bt time.Time
	for _, p := range m {
		if st, err := os.Stat(p); err == nil && st.ModTime().After(bt) {
			best, bt = p, st.ModTime()
		}
	}
	if best == "" {
		return "", "", fmt.Errorf("no image")
	}
	return best, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(best), "debian-13-"), ".qcow2"), nil
}

// Proxy starts the environment if needed and connects stdin/stdout to its ssh, for ssh's ProxyCommand.
func Proxy(base string, e *Env) error {
	if err := Start(base, e, os.Stderr); err != nil {
		return err
	}
	c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(e.SSHPort(base)))
	if err != nil {
		return err
	}
	go func() { _, _ = io.Copy(c, os.Stdin); c.(*net.TCPConn).CloseWrite() }()
	_, err = io.Copy(os.Stdout, c)
	return err
}

// SSHConfig is an ssh config block per environment; editors use it to connect (host NAME.vmgen).
func SSHConfig(base, vmgen string) string {
	u, _ := currentUser()
	var b strings.Builder
	b.WriteString("# written by vmgen; include it from ~/.ssh/config\n")
	for _, e := range List(base) {
		fmt.Fprintf(&b, "\nHost %s.vmgen\n  User %s\n  IdentityFile %s\n  IdentitiesOnly yes\n  AddKeysToAgent no\n", e.Name, u.Name, keyPath(base))
		fmt.Fprintf(&b, "  ProxyCommand %s _proxy %s\n", vmgen, e.Name)
		fmt.Fprintf(&b, "  UserKnownHostsFile %s\n  HostKeyAlias %s.vmgen\n  StrictHostKeyChecking accept-new\n",
			filepath.Join(e.dir(base), "known_hosts"), e.Name)
		if e.Git {
			b.WriteString("  ForwardAgent yes\n")
		}
		if e.Try {
			// whatever your own ssh config says for every host
			b.WriteString("  ForwardAgent no\n  ForwardX11 no\n")
		}
	}
	b.WriteString(remoteConfig(base, vmgen))
	return b.String()
}

// memoryWarning says when the running machines could together ask for more memory than this computer has.
// Idle machines use little (about 300 MiB each), so this is only a warning: it matters when several build at once.
func memoryWarning(base string, e *Env) string {
	total := hostMemMiB()
	if total == 0 {
		return ""
	}
	sum, n := e.Memory, 1
	for _, o := range List(base) {
		if o.Name != e.Name && o.PID(base) != 0 {
			sum += o.Memory
			n++
		}
	}
	if sum <= total*3/4 {
		return ""
	}
	return fmt.Sprintf("note: %d running environments may use up to %d MiB together; this computer has %d MiB. "+
		"If they all build at once, stop one or lower -m (vmgen set NAME -m 1024).", n, sum, total)
}

func hostMemMiB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	var kb int
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "MemTotal:") {
			fmt.Sscan(strings.TrimPrefix(l, "MemTotal:"), &kb)
		}
	}
	return kb / 1024
}
