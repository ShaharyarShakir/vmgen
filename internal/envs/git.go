package envs

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// --git gives a machine your Git identity and, while you are connected, your ssh agent. The settings are a
// file on the read-only "vmgen" share that Git inside reads as its system config, so it needs nothing in
// the base disk, and "git config --global" inside still wins. The private keys stay on this computer.

const guestGitConfig = "/mnt/vmgen/gitconfig"

// gitSettings are the settings worth having inside. It is a list of what to take, not of what to leave:
// credential helpers, signing, editors, pagers and paths name things that only exist here, or hold secrets.
var gitSettings = []string{
	"user.name", "user.email", "init.defaultbranch", "pull.", "push.", "fetch.", "rebase.", "rerere.",
	"alias.", "color.", "merge.conflictstyle", "diff.algorithm", "diff.colormoved", "core.autocrlf",
	"branch.sort", "tag.sort", "commit.verbose", "log.date", "help.autocorrect", "column.ui",
}

func takeSetting(key, value string) bool {
	// url.<new>.insteadof <old>: kept unless either address carries a login or token
	if strings.HasPrefix(key, "url.") {
		return (strings.HasSuffix(key, ".insteadof") || strings.HasSuffix(key, ".pushinsteadof")) &&
			!hasLogin(key) && !hasLogin(value)
	}
	for _, s := range gitSettings {
		if key == s || (strings.HasSuffix(s, ".") && strings.HasPrefix(key, s)) {
			return true
		}
	}
	return false
}

func hasLogin(s string) bool {
	_, rest, ok := strings.Cut(s, "://")
	if !ok {
		return false
	}
	host, _, _ := strings.Cut(rest, "/")
	return strings.Contains(host, "@")
}

// hasGlobalGitConfig says whether any of the files git reads as the global config is there.
func hasGlobalGitConfig() bool {
	one, set := os.LookupEnv("GIT_CONFIG_GLOBAL")
	files := []string{one}
	if !set {
		home, _ := os.UserHomeDir()
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			xdg = filepath.Join(home, ".config")
		}
		files = []string{filepath.Join(home, ".gitconfig"), filepath.Join(xdg, "git", "config")}
	}
	for _, f := range files {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			return true
		}
	}
	return false
}

// writeGitConfig puts your global Git settings, as they apply in the project folder (includeIf), on the
// share. Without --git it takes the file away.
func (e *Env) writeGitConfig(base string) error {
	p := filepath.Join(e.guestDir(base), "gitconfig")
	if !e.Git {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	out, err := exec.Command("git", "-C", e.Folder, "config", "--global", "--includes", "--null", "--list").Output()
	// without a global config git fails, with the same exit status as for a broken one
	if err != nil && hasGlobalGitConfig() {
		if x, ok := err.(*exec.ExitError); ok && len(x.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(x.Stderr)))
		}
		return fmt.Errorf("reading your git settings: %w", err)
	}
	tmp := p + ".tmp"
	// what the machine's own /etc/gitconfig says is still read
	if err := os.WriteFile(tmp, []byte("[include]\n\tpath = /etc/gitconfig\n"), 0o644); err != nil {
		return err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		key, value, ok := strings.Cut(entry, "\n")
		if !ok {
			value = "true" // a key on its own line
		}
		if key == "" || !takeSetting(key, value) {
			continue
		}
		// git does the quoting; no shell is involved
		if b, err := exec.Command("git", "config", "--file", tmp, "--add", key, value).CombinedOutput(); err != nil {
			return fmt.Errorf("git setting %s: %v: %s", strconv.Quote(key), err, b)
		}
	}
	return os.Rename(tmp, p)
}

// Login is SSH for your own sessions (shell and run). With --git it carries your ssh agent, on a
// connection of its own: the shared one, and vmgen's own commands and helper, never have the agent.
func (e *Env) Login(base string, tty bool, remote string) *exec.Cmd {
	c := e.SSH(base, tty, remote)
	if e.Git {
		// the first value of an option wins in ssh
		c.Args = append([]string{c.Args[0], "-o", "ForwardAgent=yes", "-o", "ControlMaster=no", "-o", "ControlPath=none"}, c.Args[1:]...)
	}
	return c
}

// AgentProblem says why pushing from a --git machine would not work, or "".
func AgentProblem() string {
	err := exec.Command("ssh-add", "-l").Run()
	if err == nil {
		return ""
	}
	if x, ok := err.(*exec.ExitError); ok && x.ExitCode() == 1 {
		return "your ssh agent holds no key, so git cannot push from inside: run ssh-add here"
	}
	return "no ssh agent is reachable here, so git cannot push from inside"
}
