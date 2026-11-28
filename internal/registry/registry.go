package registry

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Base is the folder holding the VMs: $VMGEN_HOME, default ~/.vms.
func Base() string {
	if v := os.Getenv("VMGEN_HOME"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	dotVms := filepath.Join(h, ".vms")
	if _, err := os.Stat(dotVms); err == nil {
		return dotVms
	}
	plainVms := filepath.Join(h, "vms")
	if _, err := os.Stat(plainVms); err == nil {
		return plainVms
	}
	return dotVms
}

// Names lists every VM, sorted.
func Names(base string) []string {
	files, _ := filepath.Glob(filepath.Join(base, "*.meta"))
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".meta"))
	}
	sort.Strings(out)
	return out
}

// Exists reports whether a VM with this name is registered.
func Exists(base, name string) bool {
	if name == "" || strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") {
		return false // a name from a web address must not walk out of the VM folder
	}
	_, err := os.Stat(filepath.Join(base, name+".meta"))
	return err == nil
}

// Load reads a VM's record.
func Load(base, name string) (*Meta, error) {
	if !Exists(base, name) {
		return nil, fmt.Errorf("no such VM: %s (see: vmgen ls)", name)
	}
	m, err := ParseMeta(filepath.Join(base, name+".meta"))
	if err != nil {
		return nil, err
	}
	if m.Name == "" {
		m.Name = name
	}
	return m, nil
}

// Listening reports whether something accepts connections on this TCP port on this computer.
func Listening(port int) bool {
	if port <= 0 {
		return false
	}
	want := fmt.Sprintf("%04X", port)
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Scan() // header
		for sc.Scan() {
			cols := strings.Fields(sc.Text())
			if len(cols) < 4 || cols[3] != "0A" { // 0A = LISTEN
				continue
			}
			if i := strings.LastIndex(cols[1], ":"); i >= 0 && cols[1][i+1:] == want {
				fh.Close()
				return true
			}
		}
		fh.Close()
	}
	return false
}

// State is "running" or "stopped".
func State(m *Meta) string {
	if Listening(m.PortInt()) {
		return "running"
	}
	return "stopped"
}

// ClaimedPorts lists every host port an existing VM uses (ssh and forwards).
func ClaimedPorts(base string) []int {
	var out []int
	for _, n := range Names(base) {
		m, err := ParseMeta(filepath.Join(base, n+".meta"))
		if err != nil {
			continue
		}
		if p := m.PortInt(); p > 0 {
			out = append(out, p)
		}
		for _, f := range m.Forwards() {
			if p, err := strconv.Atoi(strings.SplitN(f, ":", 2)[0]); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// PickPort chooses a free ssh port for a new VM, starting from a number derived from its name.
func PickPort(base, name string) int {
	p := 2200 + int(Cksum([]byte(name+"\n"))%700)
	taken := map[int]bool{}
	for _, c := range ClaimedPorts(base) {
		taken[c] = true
	}
	for taken[p] || Listening(p) {
		p++
	}
	return p
}

// SuggestName proposes BASE-1, BASE-2 ... for the first free name.
func SuggestName(base, b string) string {
	if b == "" {
		b = "vm"
	}
	for i := 1; ; i++ {
		n := fmt.Sprintf("%s-%d", b, i)
		if _, err := os.Stat(filepath.Join(base, n+".conf")); err == nil {
			continue
		}
		if st, err := os.Stat(filepath.Join(base, n)); err == nil && st.IsDir() {
			continue
		}
		return n
	}
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

// NameError says why a VM name cannot be used, or "" when it is fine.
func NameError(base, n string) string {
	if !nameRE.MatchString(n) {
		return "use only letters, digits and hyphens (no underscores)"
	}
	if len(n) > 63 {
		return "too long for a hostname (max 63)"
	}
	if _, err := os.Stat(filepath.Join(base, n+".conf")); err == nil {
		return "'" + n + "' already exists"
	}
	if st, err := os.Stat(filepath.Join(base, n)); err == nil && st.IsDir() {
		return "'" + n + "' already exists"
	}
	return ""
}

// Share is a host folder mounted in a VM.
type Share struct {
	Tag, HostPath, GuestPath string
	Mode                     string // ro, rw or raw
	ReadOnly                 bool
}

// Shares reads $base/NAME.shares (tab-separated: tag, host path, guest path, ro).
func Shares(base, name string) []Share {
	b, err := os.ReadFile(filepath.Join(base, name+".shares"))
	if err != nil {
		return nil
	}
	var out []Share
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		for len(f) < 4 {
			f = append(f, "")
		}
		out = append(out, Share{Tag: f[0], HostPath: f[1], GuestPath: f[2], Mode: f[3], ReadOnly: f[3] == "ro"})
	}
	return out
}

// Filter says which VMs a command can use: any, running, display, stopped, ssh, installer.
func Matches(m *Meta, filter string) bool {
	st := State(m)
	switch filter {
	case "running", "display":
		return st == "running"
	case "stopped":
		return st == "stopped"
	case "ssh":
		idle := m.Idle != "" && m.Idle[0] != '0' && m.Idle[0] != '-' && strings.Trim(m.Idle, "0123456789") == ""
		return m.VMUser != "" && (st == "running" || idle)
	case "installer":
		return m.Kind != "cloud" && m.Kind != "disk" && m.Installed != "1"
	}
	return true
}

// Label is one aligned line for the picker: NAME STATE IMAGE SIZE SSH.
func Label(m *Meta) string {
	tag := m.Tag
	if len(tag) > 18 {
		tag = tag[:18]
	}
	ssh := "console only"
	if m.VMUser != "" {
		ssh = "ssh :" + m.Port
	}
	return fmt.Sprintf("%-18s %-8s %-18s %2s CPU %-5s %s", m.Name, State(m), tag, m.CPUs, m.RAM, ssh)
}

// WriteShares saves the share list (the file is removed when it is empty).
func WriteShares(base, name string, list []Share) error {
	p := filepath.Join(base, name+".shares")
	if len(list) == 0 {
		os.Remove(p)
		return nil
	}
	var b strings.Builder
	for _, s := range list {
		b.WriteString(s.Tag + "\t" + s.HostPath + "\t" + s.GuestPath + "\t" + s.Mode + "\n")
	}
	return os.WriteFile(p, []byte(b.String()), 0o644)
}
