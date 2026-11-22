// Package sshconf writes ~/.ssh/vmgen.conf (one Host block per VM) and manages the Include line in ~/.ssh/config.
package sshconf

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

const mark = "# vmgen: managed include (remove with: vmgen ssh-config --remove)"

func home() string { h, _ := os.UserHomeDir(); return h }

func ConfPath() string {
	if p := os.Getenv("VMGEN_SSH_CONF"); p != "" {
		return p
	}
	return filepath.Join(home(), ".ssh", "vmgen.conf")
}

func MainPath() string {
	if p := os.Getenv("VMGEN_SSH_MAIN"); p != "" {
		return p
	}
	return filepath.Join(home(), ".ssh", "config")
}

func Tilde(p string) string {
	if h := home(); h != "" && strings.HasPrefix(p, h+"/") {
		return "~" + p[len(h):]
	}
	return p
}

// Render builds the managed file: one Host block per VM that has a login user.
// Render builds the managed file; wake is the path of the vmgen script that wakes idle VMs ("" leaves ProxyCommand out).
func Render(base, wake string) (string, int) {
	var b strings.Builder
	b.WriteString("# Managed by vmgen. Do not edit: this file is regenerated.\n")
	count := 0
	for _, n := range registry.Names(base) {
		m, err := registry.Load(base, n)
		if err != nil || m.VMUser == "" {
			continue
		}
		count++
		fmt.Fprintf(&b, "\nHost %s\n    HostName localhost\n    Port %s\n    User %s\n", n, m.Port, m.VMUser)
		if m.IdleOn() && wake != "" {
			fmt.Fprintf(&b, "    ProxyCommand bash %s _wake %s\n", wake, n)
		}
		if m.Key != "" {
			fmt.Fprintf(&b, "    IdentityFile %s\n    IdentitiesOnly yes\n", m.KeyPath())
		}
		if m.Hub == "1" {
			b.WriteString("    ForwardAgent yes\n")
		}
		b.WriteString("    StrictHostKeyChecking no\n    UserKnownHostsFile /dev/null\n    LogLevel ERROR\n")
	}
	writeSpaceHosts(&b, base)
	return b.String(), count
}

// spaceVal reads one setting of a space ($BASE/.spaces/NAME.env, KEY=VALUE lines; the first match wins, as in the bash version).
func spaceVal(base, space, key string) string {
	b, err := os.ReadFile(filepath.Join(base, ".spaces", space+".env"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, key+"=") {
			return l[len(key)+1:]
		}
	}
	return ""
}

// writeSpaceHosts adds a `Host space-NAME` block for each space that has its own ssh server (vmgen space zed). The server listens on the
// hub's loopback and is carried to this computer by a tunnel, so the block points at localhost:sshport with the hub's login key.
func writeSpaceHosts(b *strings.Builder, base string) {
	files, _ := filepath.Glob(filepath.Join(base, ".spaces", "*.env"))
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".env"))
	}
	sort.Strings(names)
	me := ""
	if u, err := user.Current(); err == nil {
		me = u.Username
	}
	for _, s := range names {
		port := spaceVal(base, s, "sshport")
		if port == "" {
			continue
		}
		hub := spaceVal(base, s, "hub")
		if !registry.Exists(base, hub) {
			continue
		}
		key := ""
		if m, err := registry.Load(base, hub); err == nil {
			key = m.KeyPath()
		}
		fmt.Fprintf(b, "\nHost space-%s\n    HostName localhost\n    Port %s\n    User %s\n", s, port, me)
		if key != "" {
			fmt.Fprintf(b, "    IdentityFile %s\n    IdentitiesOnly yes\n", key)
		}
		b.WriteString("    StrictHostKeyChecking no\n    UserKnownHostsFile /dev/null\n    LogLevel ERROR\n")
	}
}

func Write(base, wake string) (int, error) {
	conf := ConfPath()
	if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
		return 0, err
	}
	text, n := Render(base, wake)
	tmp, err := os.CreateTemp(filepath.Dir(conf), filepath.Base(conf)+".")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil {
		return 0, err
	}
	tmp.Close()
	os.Chmod(tmp.Name(), 0o600)
	return n, os.Rename(tmp.Name(), conf)
}

func Included() bool {
	b, err := os.ReadFile(MainPath())
	if err != nil {
		return false
	}
	base := filepath.Base(ConfPath())
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.EqualFold(f[0], "include") && strings.Contains(line, base) {
			return true
		}
	}
	return false
}

func isSymlink(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

func IncludeInstall() error {
	if Included() {
		return nil
	}
	main := MainPath()
	line := "Include " + Tilde(ConfPath())
	if isSymlink(main) {
		ui.Warn("%s is a symlink (managed elsewhere?), so I left it alone. Add this line at the very top of it:", main)
		fmt.Fprintln(os.Stderr, "  "+line)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(main), 0o700); err != nil {
		return err
	}
	old, err := os.ReadFile(main)
	mode := os.FileMode(0o600)
	if err == nil {
		if st, e := os.Stat(main); e == nil {
			mode = st.Mode().Perm()
		}
		if _, e := os.Stat(main + ".vmgen-backup"); e != nil {
			os.WriteFile(main+".vmgen-backup", old, mode)
		}
	}
	// Include must come before any Host/Match block
	return writeAtomic(main, []byte(mark+"\n"+line+"\n\n"+string(old)), mode)
}

func IncludeRemove() error {
	main := MainPath()
	b, err := os.ReadFile(main)
	if err != nil {
		return nil
	}
	if isSymlink(main) {
		ui.Warn("%s is a symlink, so I left it alone. Remove the 'Include %s' line yourself.", main, Tilde(ConfPath()))
		return nil
	}
	base := filepath.Base(ConfPath())
	var out []string
	skipBlank := false
	lines := strings.Split(string(b), "\n")
	trailing := len(lines) > 0 && lines[len(lines)-1] == ""
	if trailing {
		lines = lines[:len(lines)-1]
	}
	for _, l := range lines {
		f := strings.Fields(l)
		switch {
		case l == mark:
			skipBlank = true
		case len(f) > 0 && strings.EqualFold(f[0], "include") && strings.Contains(l, base):
			skipBlank = true
		case skipBlank && l == "":
			skipBlank = false
		default:
			skipBlank = false
			out = append(out, l)
		}
	}
	text := strings.Join(out, "\n")
	if len(out) > 0 {
		text += "\n"
	}
	st, _ := os.Stat(main)
	return writeAtomic(main, []byte(text), st.Mode().Perm())
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	tmp.Close()
	os.Chmod(tmp.Name(), mode)
	return os.Rename(tmp.Name(), path)
}
