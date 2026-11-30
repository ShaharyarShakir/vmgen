package hub

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"vmgen/internal/sh"

	"vmgen/internal/space"
)

// HostGitConfig reads the global git configuration from the host machine.
// It checks $GIT_CONFIG_GLOBAL, ~/.gitconfig, and $XDG_CONFIG_HOME/git/config (~/.config/git/config).
// If none of those files exist or are empty, it attempts to synthesize a minimal config using git config --global.
func HostGitConfig() []byte {
	// 1. $GIT_CONFIG_GLOBAL
	if envPath := os.Getenv("GIT_CONFIG_GLOBAL"); envPath != "" {
		if b, err := os.ReadFile(envPath); err == nil && len(b) > 0 {
			return b
		}
	}

	home, _ := os.UserHomeDir()

	// 2. ~/.gitconfig
	if home != "" {
		if b, err := os.ReadFile(filepath.Join(home, ".gitconfig")); err == nil && len(b) > 0 {
			return b
		}
	}

	// 3. $XDG_CONFIG_HOME/git/config or ~/.config/git/config
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" && home != "" {
		xdg = filepath.Join(home, ".config")
	}
	if xdg != "" {
		if b, err := os.ReadFile(filepath.Join(xdg, "git", "config")); err == nil && len(b) > 0 {
			return b
		}
	}

	// 4. Fallback: synthesize from git config --global user.name and user.email
	getName := func() string {
		out, err := exec.Command("git", "config", "--global", "user.name").Output()
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(out), "\r\n")
	}
	getEmail := func() string {
		out, err := exec.Command("git", "config", "--global", "user.email").Output()
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(out), "\r\n")
	}

	n, e := getName(), getEmail()
	if n == "" && e == "" {
		return nil
	}

	q := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	var sb strings.Builder
	sb.WriteString("[user]\n")
	if n != "" {
		sb.WriteString(fmt.Sprintf("\tname = \"%s\"\n", q.Replace(n)))
	}
	if e != "" {
		sb.WriteString(fmt.Sprintf("\temail = \"%s\"\n", q.Replace(e)))
	}
	return []byte(sb.String())
}

// HostGitConfigB64 returns the base64-encoded global git config from the host, or empty string.
func HostGitConfigB64() string {
	b := HostGitConfig()
	if len(b) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

// gitSyncScript runs inside the machine as its user. The host's settings go into their own file, which
// ~/.gitconfig includes first: what is set inside the machine (a token helper, another email) stays and wins.
func gitSyncScript(b64cfg string) string {
	return fmt.Sprintf(`set -eu
umask 022
h="$HOME/.gitconfig.vmgen-host"
c="$HOME/.gitconfig"
echo %s | base64 -d >"$h.new"
mv "$h.new" "$h"
if ! grep -qsF .gitconfig.vmgen-host "$c"; then
  # earlier versions copied the host file over ~/.gitconfig: an unchanged copy is dropped
  if cmp -s "$c" "$h"; then : >"$c"; fi
  { printf '[include]\n\tpath = ~/.gitconfig.vmgen-host\n'; cat "$c" 2>/dev/null || true; } >"$c.new"
  mv "$c.new" "$c"
fi
`, sh.Quote(b64cfg))
}

// SyncMachineGitConfig gives a running machine's user the host's global git settings. It runs inside the
// machine as that user, never as root from the hub, where a link made in the machine could lead outside it.
func SyncMachineGitConfig(base, hubName, machineName, user string) error {
	b64cfg := HostGitConfigB64()
	if b64cfg == "" {
		return nil
	}
	if user == "" {
		user = MachineUser(base, hubName, machineName)
		if user == "" {
			user = sh.EnvUser()
		}
	}
	argv := []string{"systemd-run", "--quiet", "--wait", "--collect", "--pipe", "-M", machineName}
	if user != "" && user != "root" {
		argv = append(argv, "--uid="+user)
	} else {
		argv = append(argv, "--setenv=HOME=/root")
	}
	cmd, err := space.HubSudo(base, hubName, false, append(argv, "/bin/sh", "-s")...)
	if err != nil {
		return err
	}
	cmd.Stdin = strings.NewReader(gitSyncScript(b64cfg))
	return cmd.Run()
}
