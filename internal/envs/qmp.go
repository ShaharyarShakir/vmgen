package envs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"syscall"
	"time"
)

// QMP is QEMU's control socket. vmgen uses it to ask what state the machine is in and to press its power button,
// so neither depends on ssh working inside.

func (e *Env) qmpSock() string { return filepath.Join(e.runDir(), "qmp.sock") }

// qmp runs one command and returns its "return" value.
func qmp(sock, command string, args any) (json.RawMessage, error) {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(c)
	if _, err := r.ReadBytes('\n'); err != nil { // greeting
		return nil, err
	}
	send := func(cmd string, a any) (json.RawMessage, error) {
		msg := map[string]any{"execute": cmd}
		if a != nil {
			msg["arguments"] = a
		}
		b, _ := json.Marshal(msg)
		if _, err := c.Write(append(b, '\n')); err != nil {
			return nil, err
		}
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return nil, err
			}
			var resp struct {
				Return json.RawMessage        `json:"return"`
				Error  *struct{ Desc string } `json:"error"`
				Event  string                 `json:"event"`
			}
			if err := json.Unmarshal(line, &resp); err != nil {
				return nil, err
			}
			if resp.Event != "" {
				continue
			}
			if resp.Error != nil {
				return nil, fmt.Errorf("qemu: %s", resp.Error.Desc)
			}
			return resp.Return, nil
		}
	}
	if _, err := send("qmp_capabilities", nil); err != nil {
		return nil, err
	}
	return send(command, args)
}

// Status is QEMU's view of a running machine: "running", or why it stopped (for example "io-error"),
// or "" when it cannot be asked.
func (e *Env) Status(base string) string {
	if e.PID(base) == 0 {
		return ""
	}
	raw, err := qmp(e.qmpSock(), "query-status", nil)
	if err != nil {
		return ""
	}
	var st struct{ Status string }
	if json.Unmarshal(raw, &st) != nil {
		return ""
	}
	return st.Status
}

// Explain says what a QEMU state other than "running" means for the user.
func Explain(status string) string {
	switch status {
	case "io-error":
		return "paused: this computer's disk was full (free space, then: vmgen start NAME)"
	case "paused", "suspended":
		return "paused"
	case "guest-panicked", "internal-error", "shutdown":
		return status + " (see: vmgen log NAME; vmgen stop NAME, then start it)"
	}
	return status
}

// minFreeToResume is how much free space the disk folder needs before a machine paused on a full disk
// goes on; less, and it would only pause again.
const minFreeToResume = 1 << 30

// resume lets a running machine go on when QEMU paused it. QEMU pauses on a write error, for example when
// this computer's disk ran full (once a 29 GB core dump of another program did that, and it looked like a
// freeze). Without this the machine stays paused after the space is back.
func (e *Env) resume(base string, out io.Writer) error {
	st := e.Status(base)
	if st != "io-error" && st != "paused" {
		return nil
	}
	if st == "io-error" {
		var fs syscall.Statfs_t
		if err := syscall.Statfs(e.dir(base), &fs); err == nil && int64(fs.Bavail)*fs.Bsize < minFreeToResume {
			return fmt.Errorf("%s is paused because this computer's disk is full; free some space (at least 1 GB in %s), then: vmgen start %s",
				e.Name, e.dir(base), e.Name)
		}
	}
	if _, err := qmp(e.qmpSock(), "cont", nil); err != nil {
		return fmt.Errorf("resuming %s: %w", e.Name, err)
	}
	fmt.Fprintf(out, "%s was paused (%s); resumed\n", e.Name, st)
	return nil
}
