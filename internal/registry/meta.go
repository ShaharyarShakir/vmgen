// Package registry reads and writes the VM registry: the *.meta files in $VMGEN_HOME, in the format the bash version uses.
package registry

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Meta is one VM's record. Every field is a string, exactly as in the file, so a load/write round trip changes nothing.
type Meta struct {
	Name, Distro, Tag, URL, Port, VMUser, CPUs, RAM, Size, FwdStr, Cockpit, Key, Created, ClonedFrom string
	Managed, SpecHash, Kind, IsoFile, Installed, DataDisk, Idle, AutoFwd, Hub, NIC                   string
}

func (m *Meta) fields() []struct {
	key string
	p   *string
} {
	return []struct {
		key string
		p   *string
	}{
		{"name", &m.Name}, {"distro", &m.Distro}, {"tag", &m.Tag}, {"url", &m.URL}, {"port", &m.Port}, {"vmuser", &m.VMUser},
		{"cpus", &m.CPUs}, {"ram", &m.RAM}, {"size", &m.Size}, {"fwd_str", &m.FwdStr}, {"cockpit", &m.Cockpit}, {"key", &m.Key},
		{"created", &m.Created}, {"cloned_from", &m.ClonedFrom}, {"managed", &m.Managed}, {"spec_hash", &m.SpecHash}, {"kind", &m.Kind},
		{"isofile", &m.IsoFile}, {"installed", &m.Installed}, {"datadisk", &m.DataDisk}, {"idle", &m.Idle}, {"autofwd", &m.AutoFwd},
		{"hub", &m.Hub}, {"nic", &m.NIC},
	}
}

// PortInt is the ssh port as a number (0 when unset).
func (m *Meta) PortInt() int { n, _ := strconv.Atoi(m.Port); return n }

// Forwards lists the extra HOST:GUEST port forwards.
func (m *Meta) Forwards() []string { return strings.Fields(m.FwdStr) }

// KeyPath is the private key next to the recorded public key.
func (m *Meta) KeyPath() string { return strings.TrimSuffix(m.Key, ".pub") }

// ParseMeta reads KEY=VALUE lines (values quoted by printf %q). Unknown keys are ignored.
func ParseMeta(path string) (*Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := &Meta{}
	byKey := map[string]*string{}
	for _, fl := range m.fields() {
		byKey[fl.key] = fl.p
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if p := byKey[k]; p != nil {
			*p = Unquote(v)
		}
	}
	if m.Kind == "" {
		m.Kind = "cloud" // VMs made before image kinds existed are cloud VMs
	}
	return m, sc.Err()
}

// Write saves the record as $base/NAME.meta (mode 600), the way write_meta does.
func (m *Meta) Write(base string) error {
	var b strings.Builder
	for _, fl := range m.fields() {
		b.WriteString(fl.key + "=" + Quote(*fl.p) + "\n")
	}
	p := filepath.Join(base, m.Name+".meta")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Chmod(p, 0o600)
}

var idleRE = regexp.MustCompile(`^[1-9][0-9]*$`)

// IdleOn says whether the VM stops itself when idle (and wakes on demand).
func (m *Meta) IdleOn() bool { return idleRE.MatchString(m.Idle) }
