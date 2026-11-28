package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/space"
)

const fakeClaudeToken = "sk-ant-oat01-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestSavedLogin(t *testing.T) {
	base := t.TempDir()
	if err := saveLogin(base, "claude", fakeClaudeToken); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(loginFile(base, "claude"))
	if st.Mode().Perm() != 0o600 || readLogin(base, "claude") != fakeClaudeToken {
		t.Fatal(st.Mode(), readLogin(base, "claude"))
	}
	for _, bad := range []string{"", "sk-ant-api03-xxxx", fakeClaudeToken[:40], fakeClaudeToken + "'; rm -rf /", fakeClaudeToken + "\nx"} {
		if claudeTokenRe.MatchString(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	sp := &space.Space{Name: "x", Agents: "1"}
	if err := sp.Save(base); err != nil {
		t.Fatal(err)
	}
	if got, err := space.Load(base, "x"); err != nil || got.Agents != "1" {
		t.Fatal(got, err)
	}
}

// Run against a temporary home. It does not prove that T3 Code or Claude pick the token up.
func TestAgentsScript(t *testing.T) {
	home := t.TempDir()
	run := func(script string) string {
		c := exec.Command("bash", "-s")
		c.Stdin = strings.NewReader(script)
		c.Env = append(os.Environ(), "HOME="+home)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return string(out)
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(home, p)); return string(b) }
	paths := []string{"/opt/vmgen-tools/node/bin", "/opt/vmgen-tools/claude/bin", "/opt/vmgen-tools/oc/bin"}
	os.MkdirAll(filepath.Join(home, ".local/bin"), 0o755)
	os.WriteFile(filepath.Join(home, ".local/bin/opencode"), []byte("mine"), 0o755)

	if !strings.Contains(run(agentsScript(paths, fakeClaudeToken)), "VMGEN:CHANGED") {
		t.Error("first run did not report a change")
	}
	if strings.Contains(run(agentsScript(paths, fakeClaudeToken)), "VMGEN:CHANGED") {
		t.Error("second run reported a change")
	}
	st, _ := os.Stat(filepath.Join(home, ".vmgen-agents.env"))
	if st.Mode().Perm() != 0o600 || strings.Count(read(".zprofile"), ".vmgen-agents.env\" ]") != 1 {
		t.Error(st.Mode(), read(".zprofile"))
	}
	if l, _ := os.Readlink(filepath.Join(home, ".local/bin/claude")); l != "/opt/vmgen-tools/claude/bin/claude" || read(".local/bin/opencode") != "mine" {
		t.Error("links", l, read(".local/bin/opencode"))
	}
	out, err := exec.Command("bash", "-c", `HOME=`+home+`; . "$HOME/.profile"; printf %s "$CLAUDE_CODE_OAUTH_TOKEN"`).Output()
	if err != nil || string(out) != fakeClaudeToken {
		t.Fatal(string(out), err)
	}
	run(agentsOffScript)
	if read(".vmgen-agents.env") != "" || read(".local/bin/opencode") != "mine" {
		t.Error("off left the login or removed your own file")
	}
	if _, err := os.Lstat(filepath.Join(home, ".local/bin/claude")); err == nil {
		t.Error("off left the link")
	}
}
