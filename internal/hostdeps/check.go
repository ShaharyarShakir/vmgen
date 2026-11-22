package hostdeps

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

// Status of one doctor check.
type Status int

const (
	OK Status = iota
	Info
	Warn
	Bad
)

// Check is one line of `vmgen doctor`'s host section.
type Check struct {
	Status Status
	Text   string
	Fix    string
}

// Checks inspects the host: KVM access, every tool in the table, the quickemu version, the privilege tool and free disk space in base.
func Checks(base string) []Check {
	mgr := Detect()
	var out []Check
	out = append(out, kvmChecks(mgr)...)
	out = append(out, toolChecks(mgr)...)
	out = append(out, quickemuCheck()...)
	out = append(out, privCheck()...)
	out = append(out, spaceCheck(base)...)
	return out
}

func privWord() string {
	if n, err := PrivilegeName(); err == nil && n != "" {
		return n + " "
	}
	return ""
}

func kvmChecks(mgr Manager) []Check {
	st, err := os.Stat("/dev/kvm")
	if err != nil {
		return []Check{{Bad, "/dev/kvm does not exist (VMs would run without hardware acceleration, very slowly)",
			"enable virtualisation (VT-x / AMD-V) in the firmware; inside a VM enable nested virtualisation; then load the module: " +
				privWord() + "modprobe kvm_intel   (AMD: kvm_amd)"}}
	}
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
		f.Close()
		return []Check{{OK, "/dev/kvm usable", ""}}
	} else if !os.IsPermission(err) {
		return []Check{{Bad, "/dev/kvm cannot be opened: " + err.Error(), ""}}
	}
	group := "kvm"
	var gid int
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		gid = int(sys.Gid)
		if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil {
			group = g.Name
		}
	}
	u, err := user.Current()
	if err != nil {
		return []Check{{Bad, "/dev/kvm is not accessible to you", "add your user to the " + group + " group"}}
	}
	member := false
	if ids, err := u.GroupIds(); err == nil {
		for _, id := range ids {
			if id == strconv.Itoa(gid) {
				member = true
			}
		}
	}
	inSession := false
	if gs, err := os.Getgroups(); err == nil {
		for _, g := range gs {
			if g == gid {
				inSession = true
			}
		}
	}
	switch {
	case member && !inSession:
		return []Check{{Bad, "you are in the " + group + " group but this login session started before that", "log out and back in (or run: newgrp " + group + ")"}}
	case mgr.Name == "nix":
		return []Check{{Bad, "/dev/kvm is not accessible: your user is not in the " + group + " group",
			`add  users.users.` + u.Username + `.extraGroups = [ "` + group + `" ];  to your NixOS configuration, rebuild, and log in again`}}
	}
	return []Check{{Bad, "/dev/kvm is not accessible: your user is not in the " + group + " group",
		privWord() + "usermod -aG " + group + " " + u.Username + "   then log out and back in"}}
}

func toolChecks(mgr Manager) []Check {
	var out []Check
	present := map[Level][]string{}
	for _, t := range Tools {
		if t.Present() {
			present[t.Level] = append(present[t.Level], t.Cmd)
			continue
		}
		status := [...]Status{Bad, Warn, Info}[t.Level]
		out = append(out, Check{status, fmt.Sprintf("%s missing (%s, %s)", t.Cmd, t.Level, t.Need), fixFor(mgr, t)})
	}
	for _, l := range []Level{Core, Recommended, Optional} {
		if len(present[l]) > 0 {
			out = append(out, Check{OK, fmt.Sprintf("%s programs found: %s", l, strings.Join(present[l], " ")), ""})
		}
	}
	return out
}

func fixFor(mgr Manager, t Tool) string {
	if mgr.Name == "nix" {
		return "vmgen fetches it with nix-shell: vmgen setup --refresh"
	}
	if t.Cmd == "quickemu" {
		return "vmgen setup --install"
	}
	p := t.pkg(mgr.Name)
	switch {
	case p.Name == "" && t.Hint != "":
		return t.Hint
	case p.Name == "":
		return "no package known for this system"
	case !p.Verified:
		return "package name not checked here (maybe '" + p.Name + "'); look it up with: " + mgr.Search + " " + t.Cmd
	}
	if t.Level == Optional {
		return "vmgen setup --install --all   (package: " + p.Name + ")"
	}
	return "vmgen setup --install   (package: " + p.Name + ")"
}

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

func quickemuCheck() []Check {
	path, err := exec.LookPath("quickemu")
	if err != nil {
		return nil // already reported as missing
	}
	b, err := exec.Command(path, "--version").Output()
	ver := versionRE.FindString(string(b))
	if err != nil || ver == "" {
		return []Check{{Warn, "quickemu at " + path + " did not report a version", ""}}
	}
	switch {
	case ver == QuickemuVersion:
		return []Check{{OK, "quickemu " + ver + " (the version vmgen is built for)", ""}}
	case strings.HasPrefix(ver, "4.9."):
		return []Check{{Info, "quickemu " + ver + " (vmgen is built for " + QuickemuVersion + "; the same line, expected to work)", ""}}
	}
	return []Check{{Warn, "quickemu " + ver + " but vmgen is built for the 4.9.x scripts: new releases may change options and .conf format",
		"vmgen setup --install fetches " + QuickemuVersion + " into " + ToolsDir() + "/bin, which is searched first"}}
}

func privCheck() []Check {
	if os.Geteuid() == 0 {
		return []Check{{OK, "running as root (no privilege tool needed)", ""}}
	}
	p, err := Privilege()
	switch {
	case err != nil:
		return []Check{{Warn, err.Error(), "only package installs and `mvm setup` need it"}}
	case len(p) == 0:
		return []Check{{Info, "privilege tool: none (setting sudo = none)", ""}}
	}
	return []Check{{OK, "privilege tool: " + p[0], ""}}
}

func spaceCheck(base string) []Check {
	var s syscall.Statfs_t
	if err := syscall.Statfs(base, &s); err != nil {
		return []Check{{Info, "free space in " + base + ": unknown (" + err.Error() + ")", ""}}
	}
	gb := int64(s.Bavail) * int64(s.Bsize) >> 30
	if gb < 10 {
		return []Check{{Warn, fmt.Sprintf("free space for VMs: %d GB in %s", gb, base), "free some space there"}}
	}
	return []Check{{OK, fmt.Sprintf("free space for VMs: %d GB in %s", gb, base), ""}}
}
