package envs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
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
