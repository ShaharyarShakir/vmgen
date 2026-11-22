package hostdeps

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// Level says how much vmgen needs a tool.
type Level int

const (
	Core        Level = iota // vmgen cannot create or run a VM without it
	Recommended              // a normal feature stops working (shared folders, TPM, browser terminals...); installed by default
	Optional                 // only for a niche feature (microVMs, boxes, Kubernetes); installed only with --all
)

func (l Level) String() string { return [...]string{"required", "recommended", "optional"}[l] }

// Pkg is the package that provides a tool on one distro family. Verified means the name was looked up in that distro's package index;
// an unverified name is only a best guess, so vmgen never runs an install command with it unless asked (--try-unverified).
// An empty Name means the tool is not packaged there.
type Pkg struct {
	Name     string // one or more space-separated package names
	Verified bool
}

func v(name string) Pkg { return Pkg{name, true} }
func u(name string) Pkg { return Pkg{name, false} }

var none = Pkg{}

func pk(apt, dnf, pacman, zypper Pkg) map[string]Pkg {
	return map[string]Pkg{"apt": apt, "dnf": dnf, "pacman": pacman, "zypper": zypper}
}

// Tool is one program (or, with Probe, one thing on disk) vmgen depends on.
type Tool struct {
	Cmd   string // the command looked up on PATH, or a label when Probe is set
	Need  string // what vmgen uses it for
	Level Level
	Pkgs  map[string]Pkg // keyed by Manager.Name
	Hint  string         // what to do when there is no package
	Probe func() bool    // replaces the PATH lookup
}

func (t Tool) pkg(mgr string) Pkg { return t.Pkgs[mgr] }

// Package names were checked against Debian trixie (packages.debian.org), Fedora rawhide (mdapi.fedoraproject.org) and the current Arch
// repositories (archlinux.org/packages) and assume an x86_64 host. openSUSE names could not be checked and are all unverified.
// Older releases of a distro may lack some of them (ttyd, virtiofsd...); the install command then fails with the package manager's own message.
var (
	pkgQemuSys = pk(v("qemu-system-x86"), v("qemu-kvm"), v("qemu-system-x86"), u("qemu-x86"))
	pkgQemuImg = pk(v("qemu-utils"), v("qemu-img"), v("qemu-img"), u("qemu-tools"))
	pkgSSH     = pk(v("openssh-client"), v("openssh-clients"), v("openssh"), u("openssh-clients"))
	pkgSame    = func(name string) map[string]Pkg { return pk(v(name), v(name), v(name), u(name)) }
)

// Tools is the single list of what vmgen runs. `vmgen setup`, `vmgen doctor` and the install plan are all derived from it.
var Tools = []Tool{
	{Cmd: "quickemu", Need: "creates and starts VMs", Level: Core, Pkgs: pk(none, none, none, none),
		Hint: "vmgen setup --install fetches quickemu " + QuickemuVersion + " from GitHub"},
	{Cmd: "qemu-system-x86_64", Need: "runs the VMs", Level: Core, Pkgs: pkgQemuSys},
	{Cmd: "qemu-img", Need: "disk images and snapshots", Level: Core, Pkgs: pkgQemuImg},
	{Cmd: "uefi firmware", Need: "UEFI boot (quickemu)", Level: Core, Probe: uefiPresent,
		Pkgs: pk(v("ovmf"), v("edk2-ovmf"), v("edk2-ovmf"), u("qemu-ovmf-x86_64"))},
	{Cmd: "cloud-localds", Need: "cloud-init seed disks", Level: Core,
		Pkgs: pk(v("cloud-image-utils"), v("cloud-utils-cloud-localds"), v("cloud-image-utils"), u("cloud-utils"))},
	{Cmd: "ssh", Need: "logging in to VMs", Level: Core, Pkgs: pkgSSH},
	{Cmd: "ssh-keygen", Need: "creating VM login keys", Level: Core, Pkgs: pkgSSH},
	{Cmd: "curl", Need: "downloads", Level: Core, Pkgs: pkgSame("curl")},
	{Cmd: "wget", Need: "image downloads", Level: Core, Pkgs: pk(v("wget"), v("wget2-wget"), v("wget"), u("wget"))},
	{Cmd: "awk", Need: "text processing in the bash version and quickemu", Level: Core, Pkgs: pkgSame("gawk")},
	{Cmd: "jq", Need: "JSON in the bash version (goes away when the Go port is complete)", Level: Core, Pkgs: pkgSame("jq")},
	{Cmd: "python3", Need: "the old web UI (goes away when the Go port is complete)", Level: Core,
		Pkgs: pk(v("python3"), v("python3"), v("python"), u("python3"))},

	{Cmd: "virtiofsd", Need: "shared folders", Level: Recommended, Pkgs: pkgSame("virtiofsd")},
	{Cmd: "swtpm", Need: "TPM for Windows 11 guests", Level: Recommended, Pkgs: pkgSame("swtpm")},
	{Cmd: "socat", Need: "serial console", Level: Recommended, Pkgs: pkgSame("socat")},
	{Cmd: "ttyd", Need: "terminals in the browser", Level: Recommended, Pkgs: pkgSame("ttyd")},
	{Cmd: "rsync", Need: "push / pull files", Level: Recommended, Pkgs: pkgSame("rsync")},
	{Cmd: "inotifywait", Need: "push --watch (polls without it)", Level: Recommended, Pkgs: pkgSame("inotify-tools")},
	{Cmd: "mise", Need: "polyglot toolchains and shared tools (vmgen tools)", Level: Recommended, Pkgs: pkgSame("mise"),
		Hint: "mise.jdx.dev: curl https://mise.run | sh"},

	{Cmd: "podman", Need: "boxes and containers on this computer", Level: Optional, Pkgs: pkgSame("podman")},
	{Cmd: "distrobox", Need: "boxes (vmgen box)", Level: Optional, Pkgs: pkgSame("distrobox")},
	{Cmd: "nft", Need: "microVM networking (vmgen mvm setup)", Level: Optional, Pkgs: pkgSame("nftables")},
	{Cmd: "mke2fs", Need: "microVM root disks", Level: Optional, Pkgs: pkgSame("e2fsprogs")},
	{Cmd: "fakeroot", Need: "microVM root disks", Level: Optional, Pkgs: pkgSame("fakeroot")},
	{Cmd: "zstd", Need: "microVM kernel download", Level: Optional, Pkgs: pkgSame("zstd")},
	{Cmd: "firecracker", Need: "microVMs", Level: Optional, Pkgs: pk(none, none, none, none),
		Hint: "not in distro repositories: github.com/firecracker-microvm/firecracker/releases"},
	{Cmd: "kubectl", Need: "Kubernetes clusters", Level: Optional, Pkgs: pk(none, none, none, none),
		Hint: "kubernetes.io/docs/tasks/tools"},
	{Cmd: "helm", Need: "Kubernetes charts", Level: Optional, Pkgs: pk(none, none, none, none), Hint: "helm.sh/docs/intro/install"},
	{Cmd: "aws", Need: "AWS CLI for Floci", Level: Optional, Pkgs: pk(none, none, none, none), Hint: "docs.aws.amazon.com/cli"},
}

func have(cmd string) bool { _, err := exec.LookPath(cmd); return err == nil }

func (t Tool) Present() bool {
	if t.Probe != nil {
		return t.Probe()
	}
	return have(t.Cmd)
}

// uefiPresent looks for OVMF firmware in the places distros put it. A quickemu from the Nix store brings its own.
func uefiPresent() bool {
	if p, err := exec.LookPath("quickemu"); err == nil {
		if r, err := filepath.EvalSymlinks(p); err == nil && strings.HasPrefix(r, "/nix/store/") {
			return true
		}
	}
	for _, g := range []string{
		"/usr/share/OVMF/*.fd", "/usr/share/ovmf/*.fd", "/usr/share/qemu/OVMF*.fd",
		"/usr/share/edk2/*/OVMF_CODE*.fd", "/usr/share/edk2/ovmf/OVMF_CODE*", "/usr/share/edk2-ovmf/*/OVMF_CODE*",
		"/usr/share/edk2/x64/OVMF_CODE*", "/usr/share/qemu/ovmf-x86_64*",
	} {
		if m, _ := filepath.Glob(g); len(m) > 0 {
			return true
		}
	}
	return false
}
