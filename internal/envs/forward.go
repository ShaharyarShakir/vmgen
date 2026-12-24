package envs

// Every running machine has one helper on this computer (vmgen _watch NAME). It holds one ssh connection into
// the machine and, over it, forwards the ports programs inside start listening on to 127.0.0.1 here, and, for a
// machine with waypipe (--with gui), shows the windows of programs inside on this computer's desktop.

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// guestDisplay is the Wayland display of programs inside a machine with windows.
const guestDisplay = "/tmp/vmgen-wayland"

// helperScript is the machine's end of the helper connection. It is read from the "vmgen" share, not installed
// in the base disk, so machines made before it get it too. $1 is "gui" (then $2 is the socket ssh forwards
// to this computer's waypipe) or "watch".
const helperScript = `#!/usr/bin/env bash
set -u
C=/mnt/vmgen
if [ "$1" = gui ] && command -v waypipe >/dev/null; then
  rm -f ` + guestDisplay + `
  exec waypipe --no-gpu -c none -s "$2" --display ` + guestDisplay + ` server -- bash $C/helper.sh watch
fi
# the idle stop must not count this connection; a machine on an older base disk gets the current idle stop
read -r _ port _ <<<"${SSH_CONNECTION:-}"
echo "$port" > /tmp/vmgen-helper
if ! cmp -s $C/idle.sh /usr/local/sbin/vmgen-idle; then
  sudo install -m 755 $C/idle.sh /usr/local/sbin/vmgen-idle && sudo systemctl restart vmgen-idle
fi
# a sound server of its own, only for the microphone: the computer's audio goes into a pipe it reads
if command -v pulseaudio >/dev/null; then
  export LC_ALL=C PULSE_SERVER=` + guestPulse + `
  if ! pactl info >/dev/null 2>&1; then
    # a runtime folder of its own: the Debian package also starts a sound server, which has no microphone
    PULSE_RUNTIME_PATH=/tmp/vmgen-pulse.run
    export PULSE_RUNTIME_PATH
    rm -f ` + guestMicPipe + `
    # no session bus: where one exists, the Debian package's server owns the name and ours would give up
    DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent pulseaudio -n -D --exit-idle-time=-1 --log-target=syslog \
      -L "module-native-protocol-unix socket=${PULSE_SERVER#unix:}" \
      -L 'module-pipe-source source_name=mic file=` + guestMicPipe + ` format=s16le rate=48000 channels=1' \
      -L 'module-null-sink sink_name=speaker'
    pactl set-default-source mic
  fi
  # "mic on" while a program here records (a paused stream does not count)
  mic() { if pactl list source-outputs | grep -q 'Corked: no'; then echo "mic on"; else echo "mic off"; fi; }
  pkill -f '^pactl subscribe' || true
  { mic; pactl subscribe | grep --line-buffered source-output | while read -r _; do mic || exit; done; } &
fi
# bring the services up after a start; the script does nothing when they already run
if grep -q 'podman pod' $C/services.sh 2>/dev/null; then
  bash $C/services.sh >/tmp/vmgen-services.log 2>&1 &
fi
# one line every 2 s; writing to a connection that is gone ends this script
while echo "ports $(ss -Htln | awk '{print $4}' | tr '\n' ' ')"; do sleep 2; done
`

// maxAutoPort leaves out the ports the kernel picks by itself (editor servers, language servers). 5355 is
// the system's own name lookup service (LLMNR).
const maxAutoPort = 32767

// listeningPorts reads one "ports ADDR:PORT..." line: the ports programs listen on for this machine.
func listeningPorts(line string) []int {
	var out []int
	for _, a := range strings.Fields(strings.TrimPrefix(line, "ports ")) {
		i := strings.LastIndexByte(a, ':')
		if i < 0 {
			continue
		}
		switch a[:i] {
		case "0.0.0.0", "127.0.0.1", "[::]", "[::1]", "*", "[::ffff:127.0.0.1]":
		default:
			continue
		}
		p, err := strconv.Atoi(a[i+1:])
		if err != nil || p < 1024 || p > maxAutoPort || p == 5355 || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

// portFree reports whether nothing here listens on 127.0.0.1 or ::1 at port p (a browser may try either).
func portFree(p int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
	if err != nil {
		return false
	}
	l.Close()
	c, err := net.DialTimeout("tcp", "[::1]:"+strconv.Itoa(p), 200*time.Millisecond)
	if err == nil {
		c.Close()
		return false
	}
	return true
}

// forwarder keeps this computer's forwards in step with what listens inside.
type forwarder struct {
	fixed []int       // ports QEMU already forwards (-p)
	have  map[int]int // port inside -> port here
	add   func(here, inside int) error
	drop  func(here, inside int) error
	free  func(int) bool
}

// update applies the ports now listening inside and reports whether anything changed.
func (f *forwarder) update(now []int) (changed bool) {
	for inside, here := range f.have {
		if !slices.Contains(now, inside) {
			_ = f.drop(here, inside)
			delete(f.have, inside)
			changed = true
		}
	}
	for _, inside := range now {
		if _, ok := f.have[inside]; ok || slices.Contains(f.fixed, inside) {
			continue
		}
		// the same number if it is free here, else the next free one
		for here := inside; here < inside+20 && here <= 65535; here++ {
			if f.free(here) && f.add(here, inside) == nil {
				f.have[inside] = here
				changed = true
				break
			}
		}
	}
	return changed
}

func (f *forwarder) String() string {
	var in []int
	for p := range f.have {
		in = append(in, p)
	}
	sort.Ints(in)
	var b strings.Builder
	for _, p := range in {
		fmt.Fprintf(&b, "%d:%d\n", p, f.have[p])
	}
	return b.String()
}

// PortList is what reaches this computer: -p ports, then the ones forwarded by themselves ("3000>3001" when
// 3000 was taken here).
func (e *Env) PortList(base string) []string {
	var out []string
	for _, p := range e.Ports {
		out = append(out, strconv.Itoa(p))
	}
	if e.PID(base) == 0 {
		return out
	}
	b, _ := os.ReadFile(filepath.Join(e.runDir(), "ports"))
	for _, l := range strings.Fields(string(b)) {
		in, here, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		if in != here {
			in += ">" + here
		}
		out = append(out, in)
	}
	return out
}

// GUI reports whether programs inside can open windows: the machine has waypipe.
func (e *Env) GUI() bool { return !e.Try && slices.Contains(e.Packages, "waypipe") }

// writeHelper puts the helper's scripts on the share the machine reads.
func (e *Env) writeHelper(base string) error {
	d := e.guestDir(base)
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	for n, c := range map[string]string{"helper.sh": helperScript, "idle.sh": idleScript, "edits.pl": editsScript} {
		if err := writeAtomic(filepath.Join(d, n), []byte(c)); err != nil {
			return err
		}
		if err := os.Chmod(filepath.Join(d, n), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func lockFile(p string) (*os.File, bool) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, false
	}
	return f, true
}

// ensureHelper starts the helper of a running machine when it has none, and waits a little for it, so a
// program started right after finds the display and the ports. A failure here never fails the start.
func (e *Env) ensureHelper(base string, out io.Writer) {
	lock := filepath.Join(e.runDir(), "watch.lock")
	if err := os.MkdirAll(e.runDir(), 0o700); err != nil {
		return
	}
	f, free := lockFile(lock)
	if !free {
		return // it runs
	}
	f.Close()
	self, err := os.Executable()
	if err != nil || filepath.Base(self) == "envs.test" {
		return
	}
	if err := e.writeHelper(base); err != nil {
		fmt.Fprintln(out, "note: ports and windows are not forwarded:", err)
		return
	}
	if e.GUI() {
		if _, err := hostWaypipe(base, out); err != nil {
			fmt.Fprintln(out, "note: windows will not show:", err)
		}
	}
	logf, err := os.OpenFile(filepath.Join(e.dir(base), "helper.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	defer logf.Close()
	ready := filepath.Join(e.runDir(), "helper.ready")
	os.Remove(ready)
	c := exec.Command(self, "_watch", e.Name)
	c.Stdout, c.Stderr = logf, logf
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		fmt.Fprintln(out, "note: ports and windows are not forwarded:", err)
		return
	}
	go func() { _ = c.Wait() }()
	if !waitFile(ready, 5*time.Second) {
		fmt.Fprintln(out, "note: forwarding of ports and windows is not up yet; see", logf.Name())
	}
	if b, err := os.ReadFile(e.editsNote()); err == nil {
		fmt.Fprint(out, string(b))
	}
}

// stopHelper ends the helper with everything it started.
func (e *Env) stopHelper() {
	b, err := os.ReadFile(filepath.Join(e.runDir(), "watch.pid"))
	if err != nil {
		return
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 1 {
		return
	}
	cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !strings.HasSuffix(string(cmd), "\x00_watch\x00"+e.Name+"\x00") {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM) // it leads its own process group
	for i := 0; i < 50; i++ {
		f, free := lockFile(filepath.Join(e.runDir(), "watch.lock"))
		if free {
			f.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Watch is the helper: it runs as long as the machine does.
func Watch(base string, e *Env) error {
	run := e.runDir()
	lock, ok := lockFile(filepath.Join(run, "watch.lock"))
	if !ok {
		return nil
	}
	defer lock.Close()
	if err := os.WriteFile(filepath.Join(run, "watch.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	for n := 0; e.PID(base) != 0; n++ {
		if err := e.helperSession(base, n); err != nil {
			fmt.Println(time.Now().Format(time.TimeOnly), err)
		}
		_ = os.Remove(filepath.Join(run, "ports"))
		time.Sleep(time.Second)
		if fresh, err := Load(base, e.Name); err == nil {
			e = fresh
		}
	}
	return nil
}

// startWaypipe runs this computer's end of the window connection, listening on sock.
func startWaypipe(wp, sock, display, name string) (stop func(), err error) {
	// the security context tells the desktop these windows come from a sandbox, so it can keep them from
	// reading the screen; a desktop without that protocol gets the windows without it
	for _, secctx := range [][]string{{"--secctx", "vmgen-" + name}, nil} {
		_ = os.Remove(sock)
		args := append([]string{"--no-gpu", "-c", "none", "-s", sock, "--title-prefix", "[" + name + "] "}, secctx...)
		c := exec.Command(wp, append(args, "client")...)
		c.Env = append(os.Environ(), "WAYLAND_DISPLAY="+display)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		if err := c.Start(); err != nil {
			return nil, fmt.Errorf("waypipe: %w", err)
		}
		exited := make(chan struct{})
		go func() { _ = c.Wait(); close(exited) }()
		stop = func() { _ = c.Process.Kill(); <-exited }
		if waitFile(sock, 3*time.Second) {
			// without the protocol it exits right after making the socket
			select {
			case <-exited:
			case <-time.After(150 * time.Millisecond):
				return stop, nil
			}
		}
		stop()
		if secctx != nil {
			fmt.Println("this desktop has no security context; showing windows without it")
		}
	}
	return nil, fmt.Errorf("waypipe did not start")
}

// helperSession is one connection into the machine, until it breaks.
func (e *Env) helperSession(base string, n int) error {
	run := e.runDir()
	control := filepath.Join(run, "watch")
	_ = os.Remove(control)
	// the first value of an option wins in ssh, so these go before the shared options
	args := []string{"-o", "ControlPath=" + control, "-o", "ControlMaster=yes", "-o", "ControlPersist=no"}
	args = append(args, e.sshOptions(base)...)
	args = append(args, "-T", "-p", strconv.Itoa(e.SSHPort(base)))
	remote := "exec bash /mnt/vmgen/helper.sh watch"

	if display := hostDisplay(); e.GUI() && display != "" {
		wp, err := hostWaypipe(base, os.Stdout)
		if err != nil {
			fmt.Println("windows will not show:", err)
		} else {
			here := filepath.Join(run, "wp.sock")
			_ = os.Remove(here)
			stop, err := startWaypipe(wp, here, display, e.Name)
			if err != nil {
				return err
			}
			defer stop()
			there := fmt.Sprintf("/tmp/vmgen-wp-%d-%d.sock", os.Getpid(), n)
			args = append(args, "-o", "ExitOnForwardFailure=yes", "-R", there+":"+here)
			remote = "exec bash /mnt/vmgen/helper.sh gui " + there
		}
	}

	c := exec.Command("ssh", append(args, "127.0.0.1", "--", remote)...)
	c.Stderr = os.Stdout
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	lines, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return fmt.Errorf("ssh: %w", err)
	}
	ctl := func(op string, here, inside int) error {
		x := exec.Command("ssh", "-F", "none", "-o", "ControlPath="+control, "-O", op,
			"-L", fmt.Sprintf("127.0.0.1:%d:localhost:%d", here, inside), "127.0.0.1")
		if b, err := x.CombinedOutput(); err != nil {
			return fmt.Errorf("%s %d: %v: %s", op, inside, err, strings.TrimSpace(string(b)))
		}
		fmt.Printf("%s %s %d here -> %d inside\n", time.Now().Format(time.TimeOnly), op, here, inside)
		return nil
	}
	allowed := &opener{
		do: func(op string, port int) error {
			x := exec.Command("ssh", "-F", "none", "-o", "ControlPath="+control, "-O", op,
				"-R", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", port, port), "127.0.0.1")
			if b, err := x.CombinedOutput(); err != nil {
				return fmt.Errorf("allowed port %d: %v: %s", port, err, strings.TrimSpace(string(b)))
			}
			return nil
		},
		say: func(err error) { fmt.Println(time.Now().Format(time.TimeOnly), err) },
	}
	_ = os.Remove(e.allowedFile())
	atStart, _ := os.ReadFile(e.dnsFile())
	dns := "10.0.2.3"
	f := &forwarder{fixed: e.Ports, have: map[int]int{}, free: portFree,
		add:  func(here, inside int) error { return ctl("forward", here, inside) },
		drop: func(here, inside int) error { return ctl("cancel", here, inside) }}
	mic := &recorder{control: control}
	defer mic.stop()
	edits := e.watchEdits(control)
	defer edits.stop()
	s := bufio.NewScanner(lines)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		// only a machine made with a microphone may turn it on, whatever it sends
		if on, ok := strings.CutPrefix(s.Text(), "mic "); ok && e.Mic() {
			if on == "on" {
				mic.start()
			} else {
				mic.stop()
			}
			continue
		}
		if !strings.HasPrefix(s.Text(), "ports ") {
			continue
		}
		if ip := guestNameServer(string(atStart), hostNameServer()); !e.Try && ip != "" && ip != dns {
			x := exec.Command("ssh", "-F", "none", "-o", "ControlPath="+control, "127.0.0.1", "--", setNameServer(ip))
			if b, err := x.CombinedOutput(); err != nil {
				fmt.Printf("name server %s: %v: %s\n", ip, err, strings.TrimSpace(string(b)))
			} else {
				dns = ip
			}
		}
		before := allowed.open
		if fresh, err := Load(base, e.Name); err == nil && allowed.update(fresh.Allow) {
			_ = writeAtomic(e.allowedFile(), []byte(strings.Trim(fmt.Sprint(allowed.open), "[]")))
		}
		// an allowed port listens inside too, and must not come back here; this list may still have one taken back
		f.fixed = slices.Concat(e.Ports, before, allowed.open)
		if f.update(listeningPorts(s.Text())) {
			_ = writeAtomic(filepath.Join(run, "ports"), []byte(f.String()))
		}
		edits.connected()
		_ = os.WriteFile(filepath.Join(run, "helper.ready"), nil, 0o600)
	}
	if err := c.Wait(); err != nil {
		return fmt.Errorf("connection ended: %w", err)
	}
	return nil
}
