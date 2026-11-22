package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SharePaths: where a share's virtiofsd socket lives.
func ShareSock(base, vm, tag string) string { return filepath.Join(base, vm, "vfs-"+tag+".sock") }

func consoleArgs(base, name string) string {
	s := filepath.Join(base, name, "vnc.sock")
	if len(s) >= 100 { // unix socket paths are limited to about 107 bytes
		return ""
	}
	return "-vnc unix:" + s
}

func dataArgs(base string, m *Meta) string {
	if m.DataDisk == "" {
		return ""
	}
	return fmt.Sprintf("-drive file=%s/%s/data.qcow2,if=none,id=vmgen-data,format=qcow2 -device virtio-blk-pci,drive=vmgen-data,serial=vmgendata", base, m.Name)
}

func shareArgs(base string, m *Meta) string {
	sh := Shares(base, m.Name)
	if len(sh) == 0 {
		return ""
	}
	out := fmt.Sprintf("-object memory-backend-memfd,id=vmgen-mem,size=%s,share=on -numa node,memdev=vmgen-mem", m.RAM)
	for _, s := range sh {
		out += fmt.Sprintf(" -chardev socket,id=vfs-%s,path=%s -device vhost-user-fs-pci,chardev=vfs-%s,tag=%s", s.Tag, ShareSock(base, m.Name, s.Tag), s.Tag, s.Tag)
	}
	return out
}

var macRE = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

func nicArgs(m *Meta) string {
	raw := strings.TrimSpace(m.NIC)
	if raw == "" {
		return ""
	}
	var path, mac string
	if i := strings.Index(raw, ","); i >= 0 {
		path = strings.TrimSpace(raw[:i])
		mac = strings.TrimSpace(raw[i+1:])
	} else {
		path = raw
	}
	path = strings.TrimPrefix(path, "addr.path=")

	if !macRE.MatchString(mac) {
		// Generate valid locally administered MAC (52:54:00:...) based on VM name
		var h uint32 = 2166136261
		for i := 0; i < len(m.Name); i++ {
			h ^= uint32(m.Name[i])
			h *= 16777619
		}
		mac = fmt.Sprintf("52:54:00:%02x:%02x:%02x", byte(h>>16), byte(h>>8), byte(h))
	}
	return fmt.Sprintf("-netdev stream,id=vmnic,server=off,addr.type=unix,addr.path=%s -device virtio-net-pci,netdev=vmnic,mac=%s", path, mac)
}

var ownedConf = regexp.MustCompile(`^(cpu_cores|ram|port_forwards|extra_args|disk_size)=`)

// WriteConf writes the quickemu config $base/NAME.conf for a VM with the given extra HOST:GUEST forwards (the same file the bash version writes).
func WriteConf(base string, m *Meta, forwards []string) error {
	guest := "22"
	if m.Kind == "talos" {
		guest = "50000" // Talos has no ssh: the port is its API
	}
	pf := fmt.Sprintf("\"%s:%s\"", m.Port, guest)
	for _, f := range forwards {
		pf += fmt.Sprintf(" \"%s\"", f)
	}
	kind := m.Kind
	if kind == "" {
		kind = "cloud"
	}
	boot := ""
	switch kind {
	case "quickget", "disk", "talos":
	case "iso":
		if m.Installed != "1" {
			boot = fmt.Sprintf("iso=\".images/%s\"", m.IsoFile)
		}
	default:
		boot = fmt.Sprintf("fixed_iso=\"%s/seed.iso\"", m.Name)
	}
	var b strings.Builder
	baseConf := filepath.Join(base, m.Name, "base.conf")
	if data, err := os.ReadFile(baseConf); err == nil && kind == "quickget" {
		// quickget wrote the OS-specific settings (UEFI, TPM, drivers...); keep them, override what vmgen manages
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			if ownedConf.MatchString(line) || (m.Installed == "1" && strings.HasPrefix(line, "iso=")) {
				continue
			}
			b.WriteString(line + "\n")
		}
		fmt.Fprintf(&b, "disk_size=\"%s\"\n", m.Size)
	} else {
		fmt.Fprintf(&b, "guest_os=\"linux\"\ndisk_img=\"%s/disk.qcow2\"\n", m.Name)
		if boot != "" {
			b.WriteString(boot + "\n")
		}
		if kind != "iso" || m.Installed == "1" {
			b.WriteString("preallocation=\"metadata\"\n")
		}
	}
	fmt.Fprintf(&b, "cpu_cores=\"%s\"\nram=\"%s\"\nport_forwards=(%s)\n", m.CPUs, m.RAM, pf)
	// the bash version joins four possibly empty parts with single spaces and trims one space from each end; kept exactly
	ea := consoleArgs(base, m.Name) + " " + dataArgs(base, m) + " " + shareArgs(base, m) + " " + nicArgs(m)
	ea = strings.TrimPrefix(ea, " ")
	ea = strings.TrimSuffix(ea, " ")
	if ea != "" {
		fmt.Fprintf(&b, "extra_args=\"%s\"\n", ea)
	}
	return os.WriteFile(filepath.Join(base, m.Name+".conf"), []byte(b.String()), 0o644)
}
