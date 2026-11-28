package hub

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Run against a temporary home, standing in for the machine's user.
func TestGitSyncKeepsSettingsMadeInside(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	env := append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(home, ".gitconfig"))
	sync := func(host string) {
		c := exec.Command("sh", "-s")
		c.Env, c.Stdin = env, strings.NewReader(gitSyncScript(base64.StdEncoding.EncodeToString([]byte(host))))
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	git := func(args ...string) string {
		c := exec.Command("git", append([]string{"config", "--global", "--includes"}, args...)...)
		c.Env = env
		out, _ := c.Output()
		return strings.TrimSpace(string(out))
	}
	old := "[user]\n\temail = host@example.com\n"
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(old), 0o644) // what earlier versions left
	sync(old)
	git("credential.helper", "store")
	sync("[user]\n\temail = new@example.com\n[pull]\n\trebase = true\n")
	if got := git("--get", "user.email"); got != "new@example.com" {
		t.Error("a change on the host did not arrive:", got)
	}
	if git("--get", "credential.helper") != "store" || git("--get", "pull.rebase") != "true" {
		t.Error("settings lost")
	}
	git("user.email", "inside@example.com")
	sync(old)
	if got := git("--get", "user.email"); got != "inside@example.com" {
		t.Error("a setting made inside was overridden:", got)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".gitconfig"))
	if strings.Count(string(b), ".gitconfig.vmgen-host") != 1 {
		t.Error(string(b))
	}
}
