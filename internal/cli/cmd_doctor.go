package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

// cmdDoctor runs a real environment end to end and says what works, with timings.
func cmdDoctor(args []string) error {
	if len(args) > 0 && args[0] == "--presets" {
		return doctorPresets(args[1:])
	}
	keep := len(args) > 0 && args[0] == "--keep"
	base := registry.Base()
	if err := envs.CheckHost(); err != nil {
		return ui.Die("%v", err)
	}
	failed := 0
	check := func(what string, ok bool, detail string) {
		mark := "ok  "
		if !ok {
			mark, failed = "FAIL", failed+1
		}
		fmt.Printf("%s %-34s %s\n", mark, what, detail)
	}
	timed := func(what string, fn func() error) bool {
		t := time.Now()
		err := fn()
		d := time.Since(t).Round(10 * time.Millisecond).String()
		if err != nil {
			d += "  " + err.Error()
		}
		check(what, err == nil, d)
		return err == nil
	}

	if !timed("base disk", func() error { _, err := envs.EnsureBase(base, io.Discard); return err }) {
		return ui.Die("doctor stopped")
	}
	name := "vmgen-doctor"
	if old, err := envs.Load(base, name); err == nil {
		_ = envs.Remove(base, old)
	}
	folder := filepath.Join(envs.Dir(base), ".doctor-project")
	_ = os.RemoveAll(folder)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	// the project is a Git worktree, to check --repo too
	repo := folder + "-repo"
	_ = os.RemoveAll(repo)
	defer os.RemoveAll(repo)
	gitErr := makeWorktree(repo, folder)
	var e *envs.Env
	ok := timed("new (node, first boot)", func() error {
		var err error
		e, err = envs.Create(base, envs.Options{Name: name, Folder: folder, Sets: []string{"node"},
			Git: true, Repo: gitErr == nil, Memory: 1024, CPUs: 2}, io.Discard)
		return err
	})
	if !ok {
		if e != nil {
			fmt.Println("console:", e.ConsoleLog(base))
		}
		return ui.Die("doctor stopped")
	}
	in := func(cmd string) (string, error) {
		c := e.SSH(base, false, cmd)
		c.Stdin = nil
		b, err := c.CombinedOutput()
		return strings.TrimSpace(string(b)), err
	}
	t := time.Now()
	out, err := in("true")
	check("ssh command", err == nil, time.Since(t).Round(time.Millisecond).String()+" "+out)
	out, err = in("node --version && npm --version")
	check("node from the tool store", err == nil, strings.ReplaceAll(out, "\n", " "))
	out, err = in("id -u")
	check("same user id as here", err == nil && out == strconv.Itoa(os.Getuid()), out)
	_, err = in("cd /workspace && echo hi > made-inside")
	if st, serr := os.Stat(filepath.Join(folder, "made-inside")); err == nil && serr == nil {
		uid := st.Sys().(*syscall.Stat_t).Uid
		check("file made inside is yours here", int(uid) == os.Getuid(), "uid "+strconv.Itoa(int(uid)))
	} else {
		check("file made inside is yours here", false, fmt.Sprint(err, serr))
	}
	out, _ = in("[ ! -e /dev/kvm ] && echo not here || { [ -r /dev/kvm ] && [ -w /dev/kvm ] && echo open || echo no permission; }")
	check("KVM inside, where there is any", out == "open" || out == "not here", out)
	_, err = in("test -w /var/cache/vmgen/cargo && ! touch /opt/vmgen-tools/.x 2>/dev/null")
	check("cache writable, tools read-only", err == nil, "")
	// what a machine writes into the shared cache must stay in the machine's own layer
	_, err = in("touch /var/cache/vmgen/vmgen-doctor-layer")
	_, sharedErr := os.Stat(filepath.Join(toolchain.CacheDir(base), "vmgen-doctor-layer"))
	_, layerErr := os.Stat(filepath.Join(e.CacheLayer(base), "vmgen-doctor-layer"))
	check("downloads go into the machine's own layer", err == nil && sharedErr != nil && layerErr == nil, "")
	out, err = in("TERM=xterm-kitty infocmp >/dev/null && echo $UV_LINK_MODE")
	check("kitty terminal known, uv copies", err == nil && out == "copy", out)
	// git inside must say what git here says
	mine, _ := exec.Command("git", "-C", folder, "config", "--global", "--includes", "user.email").Output()
	out, _ = in("git config user.email")
	check("git settings (--git)", out == strings.TrimSpace(string(mine)), matched(out))
	repoCheck(repo, gitErr, in, check)
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		c := e.Login(base, false, "test -S \"$SSH_AUTH_SOCK\"")
		c.Stdin = nil
		check("ssh agent in your sessions", c.Run() == nil, envs.AgentProblem())
		_, aerr := in("test -z \"$SSH_AUTH_SOCK\"")
		check("no agent for vmgen's commands", aerr == nil, "")
	}
	out, err = in("getent hosts deb.debian.org | head -1")
	check("DNS", err == nil && out != "", out)
	// the idle stop must see this command's connection and not the helper's, or the machine never stops
	out = ""
	for i := 0; i < 5 && out != "1"; i++ {
		time.Sleep(200 * time.Millisecond) // an earlier command's connection may still be closing
		out, err = in("/usr/local/sbin/vmgen-idle outside")
	}
	check("idle stop does not count vmgen's own connection", err == nil && out == "1", out+" from outside, this one")
	out, err = in("free -m | awk '/Mem:/{print $3\" MiB used of \"$2}'")
	check("memory inside", err == nil, out)
	// a server on localhost inside must show up on localhost here by itself
	_, err = in(`nohup node -e 'require("http").createServer((q,r)=>r.end("vmgen-ok")).listen(18573,"127.0.0.1")' >/dev/null 2>&1 &`)
	got, took := "", time.Now()
	for err == nil && got != "vmgen-ok" && time.Since(took) < 10*time.Second {
		time.Sleep(200 * time.Millisecond)
		got = fetch(e.PortList(base))
	}
	check("port forwarded by itself", got == "vmgen-ok", time.Since(took).Round(100*time.Millisecond).String()+" "+
		strings.Join(e.PortList(base), " "))
	editCheck(base, e, folder, check)
	sealChecks(base, e, in, check)
	tryChecks(base, check)
	if pid := e.PID(base); pid != 0 {
		check("memory here (QEMU RSS)", true, rss(pid))
	}
	timed("stop", func() error { return envs.Stop(base, e) })
	check("stopped", e.PID(base) == 0, "")
	timed("start again, 3 commands at once", func() error { return startTogether(base, name, 3) })
	out, err = in("echo reached")
	check("reached after that", err == nil && out == "reached", out)
	if failed > 0 {
		keepLogs(base, e)
	}
	if keep {
		ui.Info("kept %s (vmgen shell %s; vmgen rm -y %s)", name, name, name)
	} else {
		timed("rm", func() error { return envs.Remove(base, e) })
		_ = os.RemoveAll(folder)
	}
	if failed > 0 {
		return ui.Die("%d checks failed", failed)
	}
	ui.OK("all checks passed")
	return nil
}

func makeWorktree(repo, folder string) error {
	for _, a := range [][]string{{"init", "-q", repo},
		{"-C", repo, "-c", "user.name=vmgen", "-c", "user.email=vmgen@localhost", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "first"},
		{"-C", repo, "worktree", "add", "-q", "-b", "inside", folder}} {
		if b, err := exec.Command("git", a...).CombinedOutput(); err != nil {
			return fmt.Errorf("git: %v: %s", err, strings.TrimSpace(string(b)))
		}
	}
	return nil
}

// repoCheck commits inside, in a Git worktree whose repository is outside the project, and tries to write what must
// stay read-only there: git here would run it.
func repoCheck(repo string, made error, in func(string) (string, error), check func(string, bool, string)) {
	const works, closed = "git in a worktree (--repo)", "its hooks and settings here untouched"
	if made != nil {
		check(works, false, made.Error())
		return
	}
	g := sh.Quote(filepath.Join(repo, ".git"))
	out, err := in("cd /workspace && git log --oneline -1 >/dev/null && git rev-parse --abbrev-ref HEAD")
	if mode, why := envs.FileSandbox(); mode != "namespace" {
		check(works, err == nil && out == "inside", "reading only: "+why)
	} else {
		out, err = in("cd /workspace && git -c user.name=vmgen -c user.email=vmgen@localhost commit -q --allow-empty -m made-inside")
		here, _ := exec.Command("git", "-C", repo, "log", "-1", "--format=%s", "inside").Output()
		// a message means git could not make its lock files, and then a merge never ends
		check(works, err == nil && out == "" && strings.TrimSpace(string(here)) == "made-inside", out)
	}
	// git here replaces files such as the settings; inside they must be the new ones
	_ = exec.Command("git", "-C", repo, "config", "vmgen.doctor", "new").Run()
	_ = exec.Command("git", "-C", repo, "branch", "made-here").Run()
	_ = exec.Command("git", "-C", repo, "pack-refs", "--all").Run()
	out = ""
	for i := 0; i < 15 && out != "new made-here"; i++ {
		time.Sleep(200 * time.Millisecond)
		out, _ = in("cd /workspace && echo $(git config vmgen.doctor) $(git branch --list --format='%(refname:short)' made-here)")
	}
	check("what git here changes is seen inside", out == "new made-here", out)
	// git works, and this alone fails: packed inside, the refs here would be deleted
	out, err = in("cd /workspace && git rev-parse -q --verify refs/heads/inside >/dev/null && { git pack-refs --all 2>/dev/null; echo $?; }")
	check("no packing of refs inside", err == nil && out != "0" && exec.Command("git", "-C", repo, "rev-parse", "-q", "--verify", "refs/heads/inside").Run() == nil, "")
	_, err = in("cd " + g + " && for f in hooks/pre-commit config HEAD vmgen-x worktrees/x; do echo x | sudo tee -a $f >/dev/null 2>&1; done; test -f config")
	var changed []string // what is written inside may only be in the machine's own layer
	for _, f := range []string{"hooks/pre-commit", "vmgen-x", "worktrees/x"} {
		if _, err := os.Lstat(filepath.Join(repo, ".git", f)); err == nil {
			changed = append(changed, f)
		}
	}
	for _, f := range []string{"config", "HEAD"} {
		if b, err := os.ReadFile(filepath.Join(repo, ".git", f)); err != nil || strings.HasSuffix(string(b), "x\n") {
			changed = append(changed, f)
		}
	}
	check(closed, err == nil && len(changed) == 0, strings.Join(changed, " "))
}

// editCheck edits a file here while a watcher runs inside (Node's own, which vite and nodemon are built on).
func editCheck(base string, e *envs.Env, folder string, check func(string, bool, string)) {
	const what = "an edit here wakes a watcher inside"
	file := filepath.Join(folder, "edited-here")
	if err := os.WriteFile(file, []byte("1"), 0o644); err != nil {
		check(what, false, err.Error())
		return
	}
	c := e.SSH(base, false, "cd /workspace && exec node -e "+sh.Quote(`const fs = require("fs")
		fs.watch(".", (_, f) => { if (f == "edited-here") console.log(fs.readFileSync(f, "utf8")) }); console.log("ready")
		setTimeout(() => process.exit(), 8000)`))
	c.Stdin = nil
	out, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		check(what, false, err.Error())
		return
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	var edited time.Time
	var mtime time.Time
	for lines := bufio.NewScanner(out); lines.Scan(); {
		switch lines.Text() {
		case "ready":
			time.Sleep(300 * time.Millisecond) // the file made above has been told by now
			edited = time.Now()
			_ = os.WriteFile(file, []byte("2"), 0o644)
			if st, err := os.Stat(file); err == nil {
				mtime = st.ModTime()
			}
		case "2":
			took := time.Since(edited).Round(time.Millisecond).String()
			st, err := os.Stat(file)
			check(what, err == nil && st.ModTime().Equal(mtime), took)
			return
		}
	}
	check(what, false, "no event in 8 s")
}

// keepLogs copies a machine's logs out of its folder, which doctor is about to remove, and says where they are.
func keepLogs(base string, e *envs.Env) {
	to := filepath.Join(envs.Dir(base), ".doctor-logs", e.Name)
	_ = os.RemoveAll(to)
	if err := os.MkdirAll(to, 0o700); err != nil {
		return
	}
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(e.ConsoleLog(base)), "*.log"))
	for _, l := range logs {
		if b, err := os.ReadFile(l); err == nil {
			_ = os.WriteFile(filepath.Join(to, filepath.Base(l)), b, 0o600)
		}
	}
	fmt.Println("logs of", e.Name, "are in", to)
}

// sealChecks looks for ways out of the machine: this computer's localhost, and folders shared with others.
func sealChecks(base string, e *envs.Env, in func(string) (string, error), check func(string, bool, string)) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		check("this computer's localhost is closed", false, err.Error())
		return
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "vmgen-secret") }))
	port := l.Addr().(*net.TCPAddr).Port
	get := func(host string) string {
		out, _ := in(fmt.Sprintf("curl -s -m 3 http://%s:%d", host, port))
		return out
	}
	reached := ""
	for _, h := range []string{"10.0.2.2", "10.0.2.3", "127.0.0.1", "169.254.2.2"} {
		if get(h) != "" {
			reached += " " + h
		}
	}
	out, err := in("curl -s -o /dev/null -m 10 -w '%{http_code}' https://deb.debian.org")
	check("internet", err == nil, out)
	check("this computer's localhost is closed", reached == "", reached)
	// a server here that listens on all addresses must not answer on this computer's LAN, Docker or VPN address
	if all, err := net.Listen("tcp", "0.0.0.0:0"); err == nil {
		defer all.Close()
		go http.Serve(all, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "vmgen-secret") }))
		ap := all.Addr().(*net.TCPAddr).Port
		hosts := envs.HostAddrs()
		through := ""
		for _, h := range hosts {
			if o, _ := in(fmt.Sprintf("curl -s -m 3 http://%s:%d", h, ap)); o != "" {
				through += " " + h
			}
		}
		check("this computer's other addresses are closed", through == "" && len(hosts) > 0, fmt.Sprintf("%d addresses%s", len(hosts), through))
	}
	open := func(want string) (bool, string) {
		t := time.Now()
		for time.Since(t) < 10*time.Second {
			if get("127.0.0.1") == want {
				return true, time.Since(t).Round(100 * time.Millisecond).String()
			}
			time.Sleep(200 * time.Millisecond)
		}
		return false, ""
	}
	err = envs.Allow(base, e, []int{port}, nil, io.Discard)
	ok, took := open("vmgen-secret")
	check("an allowed port is open", err == nil && ok, took)
	err = envs.Allow(base, e, nil, []int{port}, io.Discard)
	ok, took = open("")
	check("and closed when taken back", err == nil && ok, took)
	out, _ = in(`bash -lc 'IFS=:; for d in $PATH; do case $(realpath -m "$d") in /var/cache/vmgen*) echo "$d";; esac; done'`)
	check("no shared folder in PATH", out == "", out)
	out, err = in(`bash -lc 'readlink ~/.cargo/registry ~/.local/share/pnpm/store'`)
	check("cargo and pnpm downloads shared", err == nil && strings.Count(out, "/var/cache/vmgen/") == 2, "")
	mode, why := envs.FileSandbox()
	check("folder servers in a sandbox", true, strings.TrimSpace(mode+" "+why))
}

// tryChecks makes a try machine and looks for a way out of it.
func tryChecks(base string, check func(string, bool, string)) {
	const name = "vmgen-doctor-try"
	if old, err := envs.Load(base, name); err == nil {
		_ = envs.Remove(base, old)
	}
	src, err := os.MkdirTemp("", "vmgen-doctor-")
	if err != nil {
		check("try machine", false, err.Error())
		return
	}
	defer os.RemoveAll(src)
	bad := false
	report := check
	check = func(what string, ok bool, detail string) { bad = bad || !ok; report(what, ok, detail) }
	_ = os.WriteFile(filepath.Join(src, "go.mod"), []byte("module x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, ".env"), []byte("SECRET=1\n"), 0o600)
	t := time.Now()
	e, err := envs.Create(base, envs.Options{Name: name, Try: true, Memory: 1024, CPUs: 2}, io.Discard)
	if e != nil {
		defer func() {
			if bad {
				keepLogs(base, e)
			}
			_ = envs.Remove(base, e)
		}()
	}
	check("try machine", err == nil, time.Since(t).Round(10*time.Millisecond).String())
	if err != nil {
		fmt.Println(err)
		return
	}
	in := func(cmd string) (string, error) {
		c := e.SSH(base, false, "bash -lc "+sh.Quote(cmd))
		c.Stdin = nil
		b, err := c.CombinedOutput()
		return strings.TrimSpace(string(b)), err
	}
	_, err = envs.CopyIn(base, e, src, io.Discard)
	out, lerr := in("cd " + sh.Quote(e.Folder) + " && ls -A")
	check("try: code copied, not .env", err == nil && lerr == nil && out == "go.mod", strings.ReplaceAll(out, "\n", " "))
	out, _ = in("curl --noproxy '*' -s -m 5 https://deb.debian.org >/dev/null && echo direct; timeout 60 getent hosts example.com")
	check("try: no network of its own", out == "", out)
	out, _ = in("timeout 5 getent hosts example.com; echo $?; getent hosts localhost >/dev/null || echo no localhost")
	check("try: a name lookup fails at once", out == "2", strings.ReplaceAll(out, "\n", " "))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		defer l.Close()
		go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "vmgen-secret") }))
		port := l.Addr().(*net.TCPAddr).Port
		out, _ = in(fmt.Sprintf("for h in 10.0.2.2 127.0.0.1 localhost; do curl --noproxy '*' -s -m 3 http://$h:%d; "+
			"curl -s -m 3 --noproxy '' -x http://10.0.2.100:3128 http://$h:%d; done", port, port))
		check("try: localhost here is closed", !strings.Contains(out, "vmgen-secret"), "")
	}
	out, err = in("curl -s -m 20 -o /dev/null -w '%{http_code}' https://pypi.org/simple/six/")
	check("try: a listed site works", err == nil && out == "200", out)
	out, err = in("sudo apt-get update -q 2>&1 | grep -E '^(E|W):' | head -3; true")
	check("try: apt works", err == nil && out == "", out)
	out, _ = in("curl -s -m 10 https://example.com/ >/dev/null && echo reached")
	refused := e.Refused(base)
	check("try: another site is refused", out == "" && slices.Contains(refused, "example.com"), strings.Join(refused, " "))
	err = envs.AllowSites(base, e, []string{"example.com"}, nil, io.Discard)
	out, _ = in("curl -s -m 20 -o /dev/null -w '%{http_code}' https://example.com/")
	check("try: allowed at once", err == nil && out == "200", out)
	out, _ = in("findmnt -t virtiofs -no SOURCE | tr '\\n' ' '")
	check("try: no folder of yours", !strings.Contains(out, "project"), out)
}

// startTogether starts one machine from n places at the same moment, as an editor and a shell do.
func startTogether(base, name string, n int) error {
	errs := make(chan error, n)
	for range n {
		go func() {
			e, err := envs.Load(base, name)
			if err == nil {
				err = envs.Start(base, e, io.Discard)
			}
			errs <- err
		}()
	}
	var all []error
	for range n {
		all = append(all, <-errs)
	}
	return errors.Join(all...)
}

// doctorPresets makes a throwaway machine for each named preset and runs the preset's own check lines in it.
func doctorPresets(names []string) error {
	if len(names) == 0 {
		return ui.Die("usage: vmgen doctor --presets NAME... (vmgen sets lists them; each takes a few minutes)")
	}
	base := registry.Base()
	folder := filepath.Join(envs.Dir(base), ".doctor-project")
	var failed []string
	for _, n := range names {
		s, ok := envs.Sets[n]
		if !ok || len(s.Checks) == 0 {
			return ui.Die("%q is not a preset with a check: line", n)
		}
		if old, err := envs.Load(base, "vmgen-doctor"); err == nil {
			_ = envs.Remove(base, old)
		}
		_ = os.RemoveAll(folder)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return err
		}
		t := time.Now()
		log := &strings.Builder{}
		e, err := envs.Create(base, envs.Options{Name: "vmgen-doctor", Folder: folder, Sets: []string{n},
			Memory: 2048, CPUs: 2}, log)
		for _, c := range s.Checks {
			if err != nil {
				break
			}
			run := e.SSH(base, false, "bash -lc "+sh.Quote(c))
			run.Stdin, run.Stdout, run.Stderr = nil, log, log
			if x := run.Run(); x != nil {
				err = fmt.Errorf("%q: %w", c, x)
			}
		}
		took := time.Since(t).Round(time.Second).String()
		if err != nil {
			out := strings.Split(strings.TrimSpace(log.String()), "\n")
			fmt.Println(strings.Join(out[max(0, len(out)-15):], "\n"))
			fmt.Printf("FAIL %-12s %s  %v\n", n, took, err)
			failed = append(failed, n)
		} else {
			fmt.Printf("ok   %-12s %s\n", n, took)
		}
		if e != nil {
			_ = envs.Remove(base, e)
		}
	}
	_ = os.RemoveAll(folder)
	if len(failed) > 0 {
		return ui.Die("presets that failed: %s", strings.Join(failed, " "))
	}
	return nil
}

func matched(s string) string {
	if s == "" {
		return "(none set here)"
	}
	return "matches"
}

// fetch gets the test server through the forward of port 18573 ("18573", or "18573>18574" when taken here).
func fetch(ports []string) string {
	p := ""
	for _, x := range ports {
		if inside, here, moved := strings.Cut(x, ">"); inside == "18573" {
			if p = inside; moved {
				p = here
			}
		}
	}
	if p == "" {
		return ""
	}
	c := http.Client{Timeout: time.Second}
	r, err := c.Get("http://127.0.0.1:" + p)
	if err != nil {
		return ""
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 100))
	return string(b)
}

func rss(pid int) string {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			return strings.TrimSpace(strings.TrimPrefix(l, "VmRSS:"))
		}
	}
	return "?"
}
