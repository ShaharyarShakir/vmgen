package envs

// What a machine is and uses, read from this computer only: its files, /proc and QEMU's control socket. Nothing
// here starts a machine, connects to its ssh (that would reset its idle time) or takes its lock.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// State is "stopped", "running" or "paused"; for a paused machine, why is QEMU's word for it, such as "io-error".
func (e *Env) State(base string) (state, why string) {
	if e.PID(base) == 0 {
		return "stopped", ""
	}
	if st := e.Status(base); st != "" && st != "running" {
		return "paused", st
	}
	return "running", ""
}

// Port is a port inside and the one that reaches it on this computer's 127.0.0.1.
type Port struct {
	Inside int  `json:"inside"`
	Here   int  `json:"here"`
	Always bool `json:"always"` // from -p; the others are there while a program inside listens
}

// PortMap is PortList with numbers.
func (e *Env) PortMap(base string) []Port {
	out := []Port{}
	for i, p := range e.PortList(base) {
		in, here, moved := strings.Cut(p, ">")
		if !moved {
			here = in
		}
		a, err1 := strconv.Atoi(in)
		b, err2 := strconv.Atoi(here)
		if err1 == nil && err2 == nil {
			out = append(out, Port{Inside: a, Here: b, Always: i < len(e.Ports)})
		}
	}
	return out
}

// Tool is one tool of a machine: what was asked for and the exact version it has ("" when it is not known, as
// for a nightly toolchain).
type Tool struct {
	Spec    string `json:"spec"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ToolList is the machine's tools with their pinned versions.
func (e *Env) ToolList() []Tool {
	out := []Tool{}
	for _, s := range e.Tools {
		n, _ := splitSpec(s)
		out = append(out, Tool{Spec: s, Name: n, Version: e.Pins[s]})
	}
	return out
}

// ServiceInfo is one service of a machine; Image has a checksum when it is pinned.
type ServiceInfo struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	Port  int    `json:"port"`
}

func (e *Env) ServiceList() []ServiceInfo {
	out := []ServiceInfo{}
	for _, n := range e.Services {
		s := ServiceInfo{Name: n, Image: Services[n].Image, Port: Services[n].Port}
		if i := e.Images[n]; i != "" {
			s.Image = i
		}
		out = append(out, s)
	}
	return out
}

// DiskUse is the space the machine takes on this computer: its own disk (what differs from the base disk, with
// its snapshots) and its download cache.
func (e *Env) DiskUse(base string) (disk, cache int64) {
	if e.Try {
		cache = blocks(filepath.Join(e.dir(base), "cache"))
	} else {
		cache = blocks(e.CacheLayer(base))
	}
	return blocks(e.Disk(base)), cache
}

// blocks is the space a file, or everything in a folder, really takes. Links are not followed, and a file with
// several names counts once. What cannot be read is left out.
func blocks(path string) int64 {
	type file struct{ dev, ino uint64 }
	seen := map[file]bool{}
	var sum int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			f := file{uint64(st.Dev), st.Ino}
			if seen[f] {
				return nil
			}
			seen[f] = true
		}
		sum += st.Blocks * 512
		return nil
	})
	return sum
}

// Use is what processes use: memory now and processor time since each started.
type Use struct {
	Processes   int     `json:"processes"`
	MemoryBytes int64   `json:"memory_bytes"`
	CPUSeconds  float64 `json:"cpu_seconds"`
	CPUPercent  float64 `json:"cpu_percent"` // while it was measured; 100 is one processor
}

// Usage is one machine's use of this computer.
type Usage struct {
	Name          string `json:"name"`
	State         string `json:"state"`
	Reason        string `json:"reason"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	QEMU          Use    `json:"qemu"`
	Helpers       Use    `json:"helpers"` // folder servers, network, port and window forwarding
	Total         Use    `json:"total"`
	DiskBytes     int64  `json:"disk_bytes"`
	CacheBytes    int64  `json:"cache_bytes"`
}

// clockTicks is the unit of processor time in /proc; Linux shows it to programs as 100 a second on every system.
const clockTicks = 100

// proc is one process from /proc.
type proc struct {
	pid, parent   int
	ticks, start  int64 // processor time used, and when it started after boot
	resident, shm int64 // bytes; shm is the part shared with other processes through shared memory
	args          []string
}

// readProc reads one process; root is /proc.
func readProc(root string, pid int) (proc, bool) {
	p := proc{pid: pid}
	d := filepath.Join(root, strconv.Itoa(pid))
	b, err := os.ReadFile(filepath.Join(d, "stat"))
	if err != nil {
		return p, false
	}
	// the name, in brackets, may hold spaces and brackets itself
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 {
		return p, false
	}
	num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	p.parent, p.ticks, p.start = int(num(f[1])), num(f[11])+num(f[12]), num(f[19])
	status, _ := os.ReadFile(filepath.Join(d, "status"))
	for _, l := range strings.Split(string(status), "\n") {
		if f := strings.Fields(l); len(f) > 1 {
			switch f[0] {
			case "VmRSS:":
				p.resident = num(f[1]) << 10
			case "RssShmem:":
				p.shm = num(f[1]) << 10
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(d, "cmdline")); err == nil && len(b) > 0 {
		p.args = strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
	}
	return p, true
}

func readProcs(root string) map[int]proc {
	out := map[int]proc{}
	entries, _ := os.ReadDir(root)
	for _, d := range entries {
		if pid, err := strconv.Atoi(d.Name()); err == nil {
			if p, ok := readProc(root, pid); ok {
				out[pid] = p
			}
		}
	}
	return out
}

// helpers are the processes that work for the machine beside QEMU, with everything they started. Your own
// shells and editors in it are not among them.
func (e *Env) helpers(all map[int]proc, qemu int) []int {
	run := e.runDir() + "/"
	watch := 0
	if b, err := os.ReadFile(run + "watch.pid"); err == nil {
		watch, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	mine := map[int]bool{qemu: true}
	for pid, p := range all {
		a := p.args
		if len(a) == 0 {
			continue
		}
		if isProgram(a, "virtiofsd") && hasPart(a, "--socket-path="+run) ||
			(isProgram(a, "passt") || isProgram(a, "pasta")) && hasPart(a, passtSock(e.runDir())) ||
			pid == watch && len(a) == 3 && a[1] == "_watch" && a[2] == e.Name {
			mine[pid] = true
		}
	}
	for grew := true; grew; {
		grew = false
		for pid, p := range all {
			if !mine[pid] && mine[p.parent] {
				mine[pid], grew = true, true
			}
		}
	}
	var out []int
	for pid := range mine {
		if pid != qemu {
			out = append(out, pid)
		}
	}
	slices.Sort(out)
	return out
}

// usage compares two looks at /proc, some time apart. shared says whether memory shared with other processes counts:
// the helpers have the machine's own memory mapped, which is already in QEMU's.
func usage(pids []int, before, after map[int]proc, apart time.Duration, shared bool) Use {
	var u Use
	var ticks, during int64
	for _, pid := range pids {
		p, ok := after[pid]
		if !ok {
			continue
		}
		u.Processes++
		u.MemoryBytes += p.resident
		if !shared {
			u.MemoryBytes -= p.shm
		}
		ticks += p.ticks
		// a number can be given to another process in between
		if b, ok := before[pid]; ok && b.start == p.start {
			during += p.ticks - b.ticks
		}
	}
	u.CPUSeconds = float64(ticks) / clockTicks
	if s := apart.Seconds(); s > 0 {
		u.CPUPercent = float64(int64(float64(during)/clockTicks/s*1000+0.5)) / 10
	}
	return u
}

func (u Use) plus(o Use) Use {
	sum := Use{Processes: u.Processes + o.Processes, MemoryBytes: u.MemoryBytes + o.MemoryBytes,
		CPUSeconds: u.CPUSeconds + o.CPUSeconds, CPUPercent: u.CPUPercent + o.CPUPercent}
	// sums of tenths and hundredths, without 0.30000000000000004
	sum.CPUSeconds = float64(int64(sum.CPUSeconds*clockTicks+0.5)) / clockTicks
	sum.CPUPercent = float64(int64(sum.CPUPercent*10+0.5)) / 10
	return sum
}

func sinceBoot(root string) float64 {
	b, _ := os.ReadFile(filepath.Join(root, "uptime"))
	var s float64
	_, _ = fmt.Sscan(string(b), &s)
	return s
}

// Stats measures what machines use on this computer now. It takes as long as measure, once for all of them,
// and no time when none runs.
func Stats(base string, list []*Env, measure time.Duration) []Usage {
	out := make([]Usage, len(list))
	pids := make([]int, len(list))
	running := false
	for i, e := range list {
		out[i].Name = e.Name
		out[i].State, out[i].Reason = e.State(base)
		out[i].DiskBytes, out[i].CacheBytes = e.DiskUse(base)
		pids[i] = e.PID(base)
		running = running || pids[i] != 0
	}
	if !running {
		return out
	}
	start := time.Now()
	before := readProcs("/proc")
	time.Sleep(measure)
	apart := time.Since(start)
	after := readProcs("/proc")
	boot := sinceBoot("/proc")
	for i, e := range list {
		if pids[i] == 0 || e.PID(base) != pids[i] { // it stopped meanwhile
			out[i].State, out[i].Reason = e.State(base)
			continue
		}
		u := &out[i]
		if q, ok := after[pids[i]]; ok {
			u.UptimeSeconds = max(0, int64(boot-float64(q.start)/clockTicks))
		}
		u.QEMU = usage([]int{pids[i]}, before, after, apart, true)
		u.Helpers = usage(e.helpers(after, pids[i]), before, after, apart, false)
		u.Total = u.QEMU.plus(u.Helpers)
	}
	return out
}
