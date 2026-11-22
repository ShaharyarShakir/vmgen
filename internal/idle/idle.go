// Package idle stops VMs nobody uses. A VM counts as busy while a connection is open to its ssh or forwarded ports,
// while QEMU uses IDLE_CPU_PCT percent of a CPU or more, while the web console is open, or while it is an installer
// that has not been ejected. Idle for the whole timeout means a graceful stop.
package idle

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var numRE = regexp.MustCompile(`^[0-9]+$`)

func cpuPct() int64 {
	if v := os.Getenv("VMGEN_IDLE_CPU_PCT"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return 5
}

// QemuPID finds the QEMU process of a VM from quickemu's pid file or by scanning /proc.
func QemuPID(base, name string) (int, bool) {
	if b, err := os.ReadFile(filepath.Join(base, name, name+".pid")); err == nil {
		p := strings.TrimSpace(string(b))
		if p != "" {
			if st, e := os.Stat("/proc/" + p); e == nil && st.IsDir() {
				n, _ := strconv.Atoi(p)
				return n, true
			}
		}
	}
	re := regexp.MustCompile("qemu.*" + regexp.QuoteMeta(name) + "/disk.qcow2")
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", n))
		if err != nil {
			continue
		}
		if re.MatchString(strings.ReplaceAll(string(b), "\x00", " ")) {
			return n, true
		}
	}
	return 0, false
}

// cpuTicks is utime + stime of a process.
func cpuTicks(pid int) (int64, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	s := string(b)
	if i := strings.LastIndex(s, ") "); i >= 0 {
		s = s[i+2:]
	}
	f := strings.Fields(s)
	if len(f) < 13 {
		return 0, false
	}
	u, e1 := strconv.ParseInt(f[11], 10, 64)
	k, e2 := strconv.ParseInt(f[12], 10, 64)
	if e1 != nil || e2 != nil {
		return 0, false
	}
	return u + k, true
}

// established counts connections whose local port is p.
func established(p int) int {
	n := 0
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Scan()
		for sc.Scan() {
			c := strings.Fields(sc.Text())
			if len(c) < 4 || c[3] != "01" {
				continue
			}
			i := strings.LastIndex(c[1], ":")
			if i < 0 {
				continue
			}
			if v, e := strconv.ParseInt(c[1][i+1:], 16, 32); e == nil && int(v) == p {
				n++
			}
		}
		fh.Close()
	}
	return n
}

// CheckOne records activity and stops the VM once it has been idle for its whole timeout.
func CheckOne(base, name string) error {
	m, err := registry.Load(base, name)
	if err != nil {
		return err
	}
	if !m.IdleOn() {
		return nil
	}
	mins, _ := strconv.ParseInt(m.Idle, 10, 64)
	sf := filepath.Join(base, name, ".idle")
	if !vmrun.Listening(m) {
		os.Remove(sf)
		return nil
	}
	now := time.Now().Unix()
	lastActive, lastTicks, lastT := now, "", ""
	if b, err := os.ReadFile(sf); err == nil {
		f := strings.Fields(strings.SplitN(string(b), "\n", 2)[0])
		if len(f) > 0 {
			if numRE.MatchString(f[0]) {
				lastActive, _ = strconv.ParseInt(f[0], 10, 64)
			}
		}
		if len(f) > 1 {
			lastTicks = f[1]
		}
		if len(f) > 2 {
			lastT = f[2]
		}
	}
	active := false
	conns := established(m.PortInt())
	for _, f := range m.Forwards() {
		hp, _, _ := strings.Cut(f, ":")
		if p, e := strconv.Atoi(hp); e == nil {
			conns += established(p)
		}
	}
	if conns > 0 {
		active = true
	}
	if m.Kind != "cloud" && m.Kind != "disk" && m.Installed != "1" {
		active = true
	}
	if st, e := os.Stat(filepath.Join(base, name, ".console")); e == nil && now-st.ModTime().Unix() < 90 {
		active = true
	}
	ticks := "-"
	var tk int64
	haveTicks := false
	if pid, ok := QemuPID(base, name); ok {
		if t, ok := cpuTicks(pid); ok {
			tk, haveTicks = t, true
			ticks = strconv.FormatInt(t, 10)
		}
	}
	if haveTicks && numRE.MatchString(lastTicks) && numRE.MatchString(lastT) {
		lt, _ := strconv.ParseInt(lastT, 10, 64)
		lk, _ := strconv.ParseInt(lastTicks, 10, 64)
		if now > lt {
			pct := (tk - lk) * 100 / (100 * (now - lt))
			if pct >= cpuPct() {
				active = true
			}
		}
	}
	if active {
		lastActive = now
	}
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d %s %d\n", lastActive, ticks, now)), 0o644); err != nil {
		return err
	}
	if now-lastActive >= mins*60 {
		ui.Info("stopping %s: idle for %s minutes", name, m.Idle)
		vmrun.Stop(base, m, false)
	}
	return nil
}

// CheckAll is one pass over every VM.
func CheckAll(base string) {
	for _, n := range registry.Names(base) {
		if err := CheckOne(base, n); err != nil {
			ui.Warn("idle check of %s failed", n)
		}
	}
}
