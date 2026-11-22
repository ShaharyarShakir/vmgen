package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Runs the real helper with real git on local repositories. Does not prove behaviour over the network or with ssh URLs.
func TestVmgenCloneUsesAndSurvivesTheMirror(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	os.MkdirAll(src, 0o755)
	git(t, src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("one"), 0o644)
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "first")

	helper := filepath.Join(tmp, "vmgen-clone")
	os.WriteFile(helper, []byte(GitCloneHelper), 0o755)
	cache := filepath.Join(tmp, "cache")
	run := func(dir string, args ...string) (string, error) {
		c := exec.Command("bash", append([]string{helper}, args...)...)
		c.Dir = tmp
		c.Env = append(os.Environ(), "VMGEN_GIT_CACHE="+cache, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_ALLOW_PROTOCOL=file")
		out, err := c.CombinedOutput()
		return string(out), err
	}
	if out, err := run(tmp, src, "one"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mirrors, _ := filepath.Glob(filepath.Join(cache, "*.git"))
	if len(mirrors) != 1 {
		t.Fatalf("want one mirror, have %v", mirrors)
	}
	// a new commit upstream reaches the next clone through the updated mirror
	os.WriteFile(filepath.Join(src, "b.txt"), []byte("two"), 0o644)
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "second")
	if out, err := run(tmp, src, "two"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(tmp, "two", "b.txt")); err != nil {
		t.Fatal("the second clone lacks the new commit")
	}
	if got := git(t, filepath.Join(tmp, "two"), "rev-list", "--count", "HEAD"); got != "2" {
		t.Fatalf("history: %s commits", got)
	}
	// --dissociate: the clone keeps working when the cache is pruned
	os.RemoveAll(cache)
	if git(t, filepath.Join(tmp, "two"), "fsck", "--no-progress") == "xx" || git(t, filepath.Join(tmp, "two"), "log", "--oneline") == "" {
		t.Fatal("clone depends on the mirror")
	}
	if _, err := os.Stat(filepath.Join(tmp, "two", ".git", "objects", "info", "alternates")); err == nil {
		t.Fatal("the clone still borrows objects from the mirror")
	}
	// refusals
	if _, err := run(tmp, src, "one"); err == nil {
		t.Fatal("cloned into an existing folder")
	}
	if _, err := run(tmp, "--upload-pack=evil", "x"); err == nil {
		t.Fatal("an option as URL was accepted")
	}
}

func TestBaseInstallsTheCloneHelper(t *testing.T) {
	s := innerSetup(100, "dev", "", 1000, "sudo", "")
	if !strings.Contains(s, "/usr/local/bin/vmgen-clone") || !strings.Contains(s, "chmod 755 /usr/local/bin/vmgen-clone") {
		t.Fatal("vmgen-clone is not installed in the machine")
	}
	bashSyntax(t, "inner", s)
	if out, err := exec.Command("bash", "-n", "-c", GitCloneHelper).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
