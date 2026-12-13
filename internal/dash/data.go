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

// row is one line of a table: cells for the columns, plus what the detail pane shows.
type row struct {
	name    string
	cells   []string
	running bool
	paused  bool // QEMU stopped it; start resumes it
	detail  [][2]string
}

type snapshot struct {
	envs      []row
	installed map[string]string // tool name -> versions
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

// collect reads everything the tables show. It runs off the UI loop.
func collect(base string) snapshot {
	var snap snapshot
	for _, e := range envs.List(base) {
		state, mem := "stopped", "-"
		if pid := e.PID(base); pid > 0 {
			state, mem = "running", rss(pid)
			if st := e.Status(base); st != "" && st != "running" {
				state = st // QEMU paused it, for example on a disk error
				if st == "io-error" {
					state = "paused: disk full"
				}
			}
		}
		with := strings.Join(e.Sets, ",")
		ports := "-"
		if list := e.PortList(base); len(list) > 0 {
			ports = strings.Join(list, " ")
		}
		snap.envs = append(snap.envs, row{
			name: e.Name, running: state != "stopped", paused: state != "stopped" && state != "running",
			cells: []string{e.Name, state, mem, dash(with), e.Folder},
			detail: [][2]string{{"folder", e.Folder}, {"tools", dash(strings.Join(e.Tools, " "))},
				{"packages", dash(strings.Join(e.Packages, " "))}, {"ports", ports},
				{"memory", strconv.Itoa(e.Memory) + "M at most"}, {"cpus", strconv.Itoa(e.CPUs)},
				{"idle stop", strconv.Itoa(e.Idle) + " min"}, {"ssh", "ssh " + e.Name + ".vmgen"}},
		})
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

// catalogue lists every tool mise can install, as [name, source] pairs.
func catalogue(base string) [][2]string {
	cmd, err := toolchain.MiseCmd(base, "registry")
	if err != nil {
		return nil
	}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var list [][2]string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) >= 2 {
			list = append(list, [2]string{f[0], f[1]})
		}
	}
	return list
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

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
