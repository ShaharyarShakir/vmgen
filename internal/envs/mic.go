package envs

// The microphone of a machine (--with mic). This computer's sound server is never reachable from inside: while a
// program there records, pw-record here captures the microphone and the samples are written into a pipe that
// the machine's own sound server reads. Nothing goes the other way.

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"
)

const (
	guestPulse   = "unix:/tmp/vmgen-pulse"
	guestMicPipe = "/tmp/vmgen-mic.fifo"
)

// Mic reports whether programs inside can record: the machine has a sound server.
func (e *Env) Mic() bool { return !e.Try && slices.Contains(e.Packages, "pulseaudio") }

// recordArgs is the capture command's arguments; VMGEN_MIC names another source than the default microphone.
func recordArgs(source string) []string {
	args := []string{"--raw", "--format", "s16", "--rate", "48000", "--channels", "1", "--latency", "20ms"}
	if source != "" {
		args = append(args, "--target", source)
	}
	return append(args, "-")
}

// recorder is one capture: pw-record here, piped over the helper's ssh connection.
type recorder struct {
	control string // the ssh control socket
	cmds    []*exec.Cmd
}

func (r *recorder) start() {
	if r.cmds != nil {
		return
	}
	rec := exec.Command("pw-record", recordArgs(os.Getenv("VMGEN_MIC"))...)
	send := exec.Command("ssh", "-F", "none", "-o", "ControlPath="+r.control, "127.0.0.1", "--", "cat > "+guestMicPipe)
	if err := pipe(rec, send, os.Stdout); err != nil {
		fmt.Println(time.Now().Format(time.TimeOnly), "microphone:", err)
		return
	}
	r.cmds = []*exec.Cmd{rec, send}
	fmt.Println(time.Now().Format(time.TimeOnly), "microphone on")
}

func (r *recorder) stop() {
	if r.cmds == nil {
		return
	}
	for _, c := range r.cmds {
		_ = c.Process.Kill()
		_ = c.Wait()
	}
	r.cmds = nil
	fmt.Println(time.Now().Format(time.TimeOnly), "microphone off")
}

// pipe starts from | to; both end with this process.
func pipe(from, to *exec.Cmd, errs io.Writer) error {
	out, err := from.StdoutPipe()
	if err != nil {
		return err
	}
	to.Stdin = out
	for _, c := range []*exec.Cmd{from, to} {
		c.Stderr = errs
		c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	}
	if err := from.Start(); err != nil {
		return err
	}
	if err := to.Start(); err != nil {
		_ = from.Process.Kill()
		_ = from.Wait()
		return err
	}
	return nil
}
