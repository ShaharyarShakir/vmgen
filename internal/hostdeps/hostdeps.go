// Package hostdeps makes vmgen work on any Linux host: it finds out which package manager the machine has, which programs are missing,
// and installs them (quickemu itself comes from its pinned GitHub release, since distro packages of it are old or absent).
// tools.go is the one table of what vmgen needs; priv.go finds the privilege tool; check.go feeds `vmgen doctor`.
package hostdeps

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Manager is a distro family's package manager.
type Manager struct {
	Name    string   // apt, dnf, pacman, zypper, nix, unknown
	Install []string // command prefix (a privilege tool is put in front)
	Search  string   // how to look a package up by hand
}

// Detect looks at /etc/os-release and the installed package managers.
func Detect() Manager {
	id := osRelease()
	switch {
	case strings.Contains(id, "nixos"):
		return Manager{Name: "nix"}
	case have("apt-get") && (strings.Contains(id, "debian") || strings.Contains(id, "ubuntu") || !have("dnf")):
		return Manager{"apt", []string{"apt-get", "install", "-y"}, "apt search"}
	case have("dnf"):
		return Manager{"dnf", []string{"dnf", "install", "-y"}, "dnf search"}
	case have("pacman"):
		return Manager{"pacman", []string{"pacman", "-S", "--needed", "--noconfirm"}, "pacman -Ss"}
	case have("zypper"):
		return Manager{"zypper", []string{"zypper", "--non-interactive", "install"}, "zypper search"}
	}
	return Manager{Name: "unknown"}
}

func osRelease() string {
	b, _ := os.ReadFile("/etc/os-release")
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "ID=") || strings.HasPrefix(l, "ID_LIKE=") {
			out = append(out, strings.ToLower(strings.Trim(l[strings.Index(l, "=")+1:], `"`)))
		}
	}
	return strings.Join(out, " ")
}

// ToolsDir is where vmgen keeps programs it fetched itself (quickemu).
func ToolsDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "vmgen", "tools")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share", "vmgen", "tools")
}

// AddToolsToPath puts vmgen's own tools directory first on PATH when it exists.
func AddToolsToPath() {
	bin := filepath.Join(ToolsDir(), "bin")
	if st, err := os.Stat(bin); err == nil && st.IsDir() {
		os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	}
}

// Missing returns the tools that are not there, at or above the given level of optionality (Optional includes everything).
func Missing(upTo Level) []Tool {
	var m []Tool
	for _, t := range Tools {
		if t.Level <= upTo && !t.Present() {
			m = append(m, t)
		}
	}
	return m
}

// Options changes what Plan puts in the install command.
type Options struct {
	TryUnverified bool // include package names that were not looked up in the distro's index
}

// InstallPlan says which distro packages to install for the missing tools, and what has to be done another way.
type InstallPlan struct {
	Packages   []string
	Unverified []string // tools whose package name is only a guess here (not installed unless asked)
	Manual     []string // tools without a package
	Quickemu   bool     // fetch the pinned release from GitHub
}

// Plan works out the install plan for the missing tools.
func Plan(mgr Manager, missing []Tool, o Options) InstallPlan {
	var p InstallPlan
	seen := map[string]bool{}
	for _, t := range missing {
		if t.Cmd == "quickemu" {
			p.Quickemu = true
			continue
		}
		pkg := t.pkg(mgr.Name)
		switch {
		case pkg.Name == "":
			line := t.Cmd + " (" + t.Need + ")"
			if t.Hint != "" {
				line += ": " + t.Hint
			}
			p.Manual = append(p.Manual, line)
		case !pkg.Verified && !o.TryUnverified:
			line := t.Cmd + " (" + t.Need + "): the package may be called '" + pkg.Name + "' on " + mgr.Name + ", but that name was not checked"
			if mgr.Search != "" {
				line += "; look it up with: " + mgr.Search + " " + t.Cmd
			}
			p.Unverified = append(p.Unverified, line)
		default:
			for _, n := range strings.Fields(pkg.Name) {
				if !seen[n] {
					seen[n] = true
					p.Packages = append(p.Packages, n)
				}
			}
		}
	}
	sort.Strings(p.Packages)
	return p
}

// InstallCommand is the full command line for the packages; priv is the privilege tool prefix (nil when already root).
func InstallCommand(mgr Manager, priv, pkgs []string) []string {
	cmd := append(append([]string{}, priv...), mgr.Install...)
	if mgr.Name == "apt" {
		update := append(append([]string{}, priv...), "apt-get", "update", "-qq")
		line := strings.Join(quoteAll(update), " ") + " && " + strings.Join(append(quoteAll(cmd), quoteAll(pkgs)...), " ")
		return []string{"sh", "-c", line}
	}
	return append(cmd, pkgs...)
}

// Display is a command line as one printable string.
func Display(cmd []string) string {
	if len(cmd) == 3 && cmd[0] == "sh" && cmd[1] == "-c" {
		return cmd[2]
	}
	return strings.Join(cmd, " ")
}

func quoteAll(a []string) []string {
	out := make([]string, len(a))
	for i, s := range a {
		out[i] = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return out
}
