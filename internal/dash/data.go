// Package dash is vmgen's full-screen terminal dashboard. It reads state from the same files the commands
// use and changes it only by running the vmgen binary, so both always behave the same.
package dash

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"vmgen/internal/envs"
	"vmgen/internal/toolchain"
)

// row is one machine as the dashboard shows it.
type row struct {
	env     envs.Env
	state   string // "running", "stopped", or why QEMU paused it
	running bool
	memory  string // what it uses here now
	ports   []string
	changed bool // its vmgen.yaml is not what it was made from
}

type snapshot struct {
	envs      []row
	installed map[string]string // tool name -> versions in the shared store
}

type sample struct {
	cpuBusy, cpuTotal  uint64
	memUsed, memTotal  uint64 // MiB
	diskFree, diskSize uint64 // MiB
}

func readSample(base string) sample {
	var s sample
	if f, err := os.Open("/proc/stat"); err == nil {
		sc := bufio.NewScanner(f)
		if sc.Scan() {
			for i, v := range strings.Fields(sc.Text())[1:] {
				n, _ := strconv.ParseUint(v, 10, 64)
				if i >= 8 { // guest time is already counted in user time
					break
				}
				s.cpuTotal += n
				if i != 3 && i != 4 { // idle, iowait
					s.cpuBusy += n
				}
			}
		}
		f.Close()
	}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		sc := bufio.NewScanner(f)
		var avail uint64
		for sc.Scan() {
			fl := strings.Fields(sc.Text())
			if len(fl) < 2 {
				continue
			}
			n, _ := strconv.ParseUint(fl[1], 10, 64)
			switch fl[0] {
			case "MemTotal:":
				s.memTotal = n / 1024
			case "MemAvailable:":
				avail = n / 1024
			}
		}
		f.Close()
		s.memUsed = s.memTotal - min(avail, s.memTotal)
	}
	var st syscall.Statfs_t
	if syscall.Statfs(base, &st) == nil {
		s.diskSize = st.Blocks * uint64(st.Bsize) >> 20
		s.diskFree = st.Bavail * uint64(st.Bsize) >> 20
	}
	return s
}

// collect reads everything the screen shows. It runs off the UI loop.
func collect(base string) snapshot {
	var snap snapshot
	for _, e := range envs.List(base) {
		r := row{env: *e, state: "stopped", memory: "-"}
		if pid := e.PID(base); pid > 0 {
			r.state, r.running, r.memory = "running", true, rss(pid)
			if st := e.Status(base); st != "" && st != "running" {
				r.state = st // QEMU paused it, for example on a disk error
				if st == "io-error" {
					r.state = "paused: disk full"
				}
			}
		}
		r.ports = e.PortList(base)
		r.changed = e.FileChanged()
		snap.envs = append(snap.envs, r)
	}
	snap.installed = map[string]string{}
	if list, err := toolchain.List(base); err == nil {
		for _, t := range list {
			if cur := snap.installed[t.Name]; cur != "" {
				snap.installed[t.Name] = cur + " " + t.Version
			} else {
				snap.installed[t.Name] = t.Version
			}
		}
	}
	return snap
}

type usage struct {
	name string
	mib  uint64
}

// storage sizes each folder of vmgen's home by the blocks it really occupies, largest first.
func storage(base string) []usage {
	out := []usage{}
	entries, _ := os.ReadDir(base)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var bytes int64
		_ = filepath.WalkDir(filepath.Join(base, e.Name()), func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, err := d.Info(); err == nil {
				if st, ok := info.Sys().(*syscall.Stat_t); ok {
					bytes += st.Blocks * 512
				}
			}
			return nil
		})
		if bytes >= 1<<20 {
			out = append(out, usage{e.Name(), uint64(bytes) >> 20})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mib > out[j].mib })
	return out
}

func rss(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return "-"
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "VmRSS:" {
			n, _ := strconv.Atoi(f[1])
			return strconv.Itoa(n/1024) + "M"
		}
	}
	return "-"
}
