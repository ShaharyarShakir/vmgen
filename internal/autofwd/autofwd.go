// Package autofwd forwards the ports a VM starts listening on to localhost, like VS Code does.
// One ssh connection (a ControlMaster) stays open; every few seconds `ss -Htln` runs in the guest over it, new
// listening ports get `ssh -O forward -L`, vanished ones `-O cancel`. Forwards only ever bind 127.0.0.1.
// Guest ports below 1024 are offered on port+8000. The state file is JSON {guest_port: host_port}.
package autofwd

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Opts describe one watcher.
type Opts struct {
	Name, User, Key, State string
	SSHPort                int
	Skip                   []int
	Interval               time.Duration
	Once                   bool
}

var never = map[int]bool{22: true, 53: true, 111: true, 631: true}

func freeHostPort(p int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// ParsePorts reads ports from `ss -Htln` output.
func ParsePorts(text string) map[int]bool {
	out := map[int]bool{}
	for _, line := range strings.Split(text, "\n") {
		cols := strings.Fields(line)
		if len(cols) < 4 {
			continue
		}
		c := cols[3]
		tail := c[strings.LastIndex(c, ":")+1:]
		if n, err := strconv.Atoi(tail); err == nil && n > 0 && n < 65536 && tail != "" && tail[0] != '+' && tail[0] != '-' {
			out[n] = true
		}
	}
	return out
}

// Run watches until ctx ends, the VM stops answering (5 failures), or after one pass when Once is set.
func Run(ctx context.Context, o Opts) {
	if o.Interval == 0 {
		o.Interval = 2 * time.Second
	}
	skip := map[int]bool{}
	for k := range never {
		skip[k] = true
	}
	for _, s := range o.Skip {
		skip[s] = true
	}
	sock := filepath.Join(filepath.Dir(o.State), ".autofwd.sock")
	base := []string{"-p", strconv.Itoa(o.SSHPort), "-i", o.Key, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ControlMaster=auto",
		"-o", "ControlPath=" + sock, "-o", "ControlPersist=120"}
	dest := o.User + "@localhost"
	fwd := map[int]int{}
	fails := 0
	save := func() {
		keys := make([]int, 0, len(fwd))
		for k := range fwd {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		var b strings.Builder
		b.WriteString("{")
		for i, k := range keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(`"` + strconv.Itoa(k) + `": ` + strconv.Itoa(fwd[k]))
		}
		b.WriteString("}")
		tmp := o.State + ".tmp"
		if os.WriteFile(tmp, []byte(b.String()), 0o644) == nil {
			os.Rename(tmp, o.State)
		}
	}
	ctl := func(op string, g, h int) bool {
		args := append(append([]string{}, base...), "-O", op, "-L", "127.0.0.1:"+strconv.Itoa(h)+":127.0.0.1:"+strconv.Itoa(g), dest)
		return exec.CommandContext(context.Background(), "ssh", args...).Run() == nil
	}
	defer func() {
		if o.Once {
			return
		}
		for g, h := range fwd {
			ctl("cancel", g, h)
		}
		_ = exec.Command("ssh", append(append([]string{}, base...), "-O", "exit", dest)...).Run()
		os.Remove(o.State)
	}()
	for ctx.Err() == nil {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := exec.CommandContext(c, "ssh", append(append([]string{}, base...), dest, "ss -Htln")...).Output()
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fails++
			if fails >= 5 || o.Once {
				return
			}
			if !sleep(ctx, o.Interval) {
				return
			}
			continue
		}
		fails = 0
		now := map[int]bool{}
		for p := range ParsePorts(string(out)) {
			if !skip[p] {
				now[p] = true
			}
		}
		var gone, fresh []int
		for g := range fwd {
			if !now[g] {
				gone = append(gone, g)
			}
		}
		for g := range now {
			if _, ok := fwd[g]; !ok {
				fresh = append(fresh, g)
			}
		}
		sort.Ints(gone)
		sort.Ints(fresh)
		for _, g := range gone {
			ctl("cancel", g, fwd[g])
			delete(fwd, g)
		}
		for _, g := range fresh {
			h := g
			if g < 1024 {
				h = g + 8000
			}
			used := false
			for _, v := range fwd {
				if v == h {
					used = true
				}
			}
			if h > 65535 || used || !freeHostPort(h) {
				continue
			}
			if ctl("forward", g, h) {
				fwd[g] = h
			}
		}
		save()
		if o.Once || !sleep(ctx, o.Interval) {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// State reads a state file in file order: pairs of guest and host port.
func State(path string) [][2]string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out [][2]string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			break
		}
		var v json.Number
		dec.UseNumber()
		if dec.Decode(&v) != nil {
			break
		}
		out = append(out, [2]string{k.(string), v.String()})
	}
	return out
}

// Manage keeps one watcher per running VM that has auto-forwarding on, until ctx ends (what `vmgen serve` runs).
func Manage(ctx context.Context, base string, vms func() []VM) {
	every := 5 * time.Second
	if v := os.Getenv("VMGEN_AUTOFWD_EVERY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			every = time.Duration(n) * time.Second
		}
	}
	type watch struct {
		stop context.CancelFunc
		done chan struct{}
	}
	running := map[string]*watch{}
	for ctx.Err() == nil {
		want := map[string]VM{}
		for _, v := range vms() {
			want[v.Name] = v
		}
		for n, w := range running {
			select {
			case <-w.done: // the watcher ended on its own (the VM stopped answering)
				delete(running, n)
			default:
				if _, ok := want[n]; !ok {
					w.stop()
					delete(running, n)
				}
			}
		}
		for n, v := range want {
			if _, ok := running[n]; ok || v.Key == "" {
				continue
			}
			c, cancel := context.WithCancel(ctx)
			w := &watch{stop: cancel, done: make(chan struct{})}
			running[n] = w
			go func(v VM) {
				defer close(w.done)
				Run(c, Opts{Name: v.Name, SSHPort: v.Port, User: v.User, Key: v.Key, State: filepath.Join(base, v.Name, "autofwd.json"), Skip: v.Skip})
			}(v)
		}
		if !sleep(ctx, every) {
			break
		}
	}
	for _, w := range running {
		w.stop()
	}
}

// VM is what the manager needs to know about a machine.
type VM struct {
	Name, User, Key string
	Port            int
	Skip            []int
}
