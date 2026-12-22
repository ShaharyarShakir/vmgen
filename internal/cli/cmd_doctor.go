package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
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
	var e *envs.Env
	ok := timed("new (node, first boot)", func() error {
		var err error
		e, err = envs.Create(base, envs.Options{Name: name, Folder: folder, Sets: []string{"node"},
			Git: true, Memory: 1024, CPUs: 2}, io.Discard)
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
	_, err = in("test -w /var/cache/vmgen/cargo && ! touch /opt/vmgen-tools/.x 2>/dev/null")
	check("cache writable, tools read-only", err == nil, "")
	out, err = in("TERM=xterm-kitty infocmp >/dev/null && echo $UV_LINK_MODE")
	check("kitty terminal known, uv copies", err == nil && out == "copy", out)
	// git inside must say what git here says
	mine, _ := exec.Command("git", "-C", folder, "config", "--global", "--includes", "user.email").Output()
	out, _ = in("git config user.email")
	check("git settings (--git)", out == strings.TrimSpace(string(mine)), matched(out))
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		c := e.Login(base, false, "test -S \"$SSH_AUTH_SOCK\"")
		c.Stdin = nil
		check("ssh agent in your sessions", c.Run() == nil, envs.AgentProblem())
		_, aerr := in("test -z \"$SSH_AUTH_SOCK\"")
		check("no agent for vmgen's commands", aerr == nil, "")
	}
	out, err = in("getent hosts deb.debian.org | head -1")
	check("DNS", err == nil && out != "", out)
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
	if pid := e.PID(base); pid != 0 {
		check("memory here (QEMU RSS)", true, rss(pid))
	}
	timed("stop", func() error { return envs.Stop(base, e) })
	check("stopped", e.PID(base) == 0, "")
	timed("start again, 3 commands at once", func() error { return startTogether(base, name, 3) })
	out, err = in("echo reached")
	check("reached after that", err == nil && out == "reached", out)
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
