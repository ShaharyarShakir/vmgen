package envs

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Runs the real git on this computer; it does not prove that git inside a machine reads the file.
func TestWriteGitConfig(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	global := filepath.Join(dir, "global")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	cfg := "[user]\n\tname = A \"B\" # not a comment\n\temail = a@example.com\n\tsigningkey = /home/a/key\n" +
		"[commit]\n\tgpgsign = true\n[credential]\n\thelper = store\n[pull]\n\trebase\n" +
		"[url \"git@github.com:\"]\n\tinsteadOf = https://github.com/\n" +
		"[url \"https://me:token@example.com/\"]\n\tinsteadOf = https://example.com/\n"
	if err := os.WriteFile(global, []byte(strings.Replace(cfg, `A "B" # not a comment`, `"A \"B\" # not a comment"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	e := &Env{Name: "a", Folder: dir, Git: true}
	if err := os.MkdirAll(e.guestDir(base), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.writeGitConfig(base); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(e.guestDir(base), "gitconfig")
	get := func(key string) string {
		b, _ := exec.Command("git", "config", "--file", p, "--get", key).Output()
		return strings.TrimSuffix(string(b), "\n")
	}
	for key, want := range map[string]string{
		"user.name": `A "B" # not a comment`, "user.email": "a@example.com", "pull.rebase": "true",
		"url.git@github.com:.insteadof": "https://github.com/", "user.signingkey": "", "commit.gpgsign": "",
		"credential.helper": "",
	} {
		if got := get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), "token") {
		t.Errorf("a token went into the machine:\n%s", b)
	}
	e.Git = false
	if err := e.writeGitConfig(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("the file stayed after --without git")
	}
}

// Someone who never set git up still gets a machine with --git; a config with a mistake is said.
func TestGitConfigMissingOrBroken(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL") // empty would mean "no file" to git; t.Setenv puts the old value back
	base := t.TempDir()
	e := &Env{Name: "a", Folder: t.TempDir(), Git: true}
	if err := os.MkdirAll(e.guestDir(base), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.writeGitConfig(base); err != nil {
		t.Errorf("no global config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.writeGitConfig(base); err == nil || !strings.Contains(err.Error(), ".gitconfig") {
		t.Errorf("a broken config must be named: %v", err)
	}
}

// Only your own sessions of a --git machine carry the agent, and so does its editor ssh config.
func TestAgentOnlyForYourSessions(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "a", Git: true}
	if !slices.Contains(e.Login(base, false, "true").Args, "ForwardAgent=yes") {
		t.Error("login without the agent")
	}
	if slices.Contains(e.SSH(base, false, "true").Args, "ForwardAgent=yes") {
		t.Error("vmgen's own commands carry the agent")
	}
	if err := os.MkdirAll(e.dir(base), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := e.save(base); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(SSHConfig(base, "vmgen"), "ForwardAgent yes") {
		t.Error("editors get no agent")
	}
	if !strings.Contains(SSHConfig(base, "vmgen"), "AddKeysToAgent no") {
		t.Error("vmgen's key could land in your agent, which --git machines can use")
	}
	e.Git = false
	if slices.Contains(e.Login(base, false, "true").Args, "ForwardAgent=yes") {
		t.Error("agent without --git")
	}
}

// Runs the line in the bash here, with a PS1 like Debian's.
func TestShortPrompt(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	script := shortPrompt + `PS1='\u@\h:\w\$ '; eval "$PROMPT_COMMAND"; printf %s "$PS1"`
	c := exec.Command("bash", "--norc", "--noprofile", "-c", script)
	c.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := c.Output()
	if err != nil || string(out) != `\u@\h:\W\$ ` {
		t.Errorf("PS1 = %q, %v", out, err)
	}
}
