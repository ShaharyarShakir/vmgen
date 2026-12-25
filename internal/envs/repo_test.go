package envs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// worktree makes a repository and a worktree of it with the real git.
func worktree(t *testing.T) (repo, wt string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not here")
	}
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(d, "main"), filepath.Join(d, "my fix")
	for _, a := range [][]string{{"init", "-q", main},
		{"-C", main, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "1"},
		{"-C", main, "worktree", "add", "-q", wt, "-b", "fix"}} {
		c := exec.Command("git", a...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", a, err, b)
		}
	}
	return filepath.Join(main, ".git"), wt
}

func TestFindRepo(t *testing.T) {
	want, wt := worktree(t)
	repo, name, err := FindRepo(wt)
	if err != nil || repo != want || !strings.HasPrefix(name, "my") {
		t.Fatalf("%q %q %v", repo, name, err)
	}
	if _, _, err := FindRepo(filepath.Dir(want)); err == nil {
		t.Error("the main repository is not a worktree")
	}
	// a project that claims to be a worktree of a repository that does not know it
	other := t.TempDir()
	b, _ := os.ReadFile(filepath.Join(wt, ".git"))
	os.WriteFile(filepath.Join(other, ".git"), b, 0o600)
	if _, _, err := FindRepo(other); err == nil {
		t.Error("the repository names another folder as this worktree")
	}
	os.WriteFile(filepath.Join(other, ".git"), []byte("gitdir: /r/.git/modules/x"), 0o600)
	if _, _, err := FindRepo(other); err == nil {
		t.Error("a submodule is not a worktree")
	}
}

func TestCheckRepoRefusesLinks(t *testing.T) {
	repo, wt := worktree(t)
	_, name, err := FindRepo(wt)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"refs", "logs", "objects", filepath.Join("worktrees", name)} {
		p := filepath.Join(repo, d)
		os.Rename(p, p+".real")
		os.Symlink(p+".real", p)
		if checkRepo(repo, name) == nil {
			t.Errorf("%s is a link and was taken", d)
		}
		os.Remove(p)
		os.Rename(p+".real", p)
	}
	if err := checkRepo(repo, name); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if checkRepo(repo, bad) == nil {
			t.Errorf("name %q was taken", bad)
		}
	}
}

// The mounts are real, the server is a stand-in: it writes where virtiofsd would. That virtiofsd serves these mounts
// to a machine is for vmgen doctor.
func TestRepoServerWritesOnlyItsParts(t *testing.T) {
	if ok, why := canLayer(); !ok {
		t.Skip(why)
	}
	if err := exec.Command("unshare", "--user", "--map-root-user", "--mount", "true").Run(); err != nil {
		t.Skip("no user namespaces here (a build sandbox?)")
	}
	repo, wt := worktree(t)
	_, name, err := FindRepo(wt)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(repo, "worktrees", "other"), 0o700)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "virtiofsd"), []byte("#!/usr/bin/env bash\necho \"args $*\"; cd \"$1\"; w=$2\n"+
		"for d in objects refs logs \"worktrees/$w\" . hooks worktrees worktrees/other; do touch \"$d/x\" 2>/dev/null && echo \"wrote $d\"; done\n"+
		"echo x >> config && echo wrote config; mv refs refs2 && echo moved refs; true\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	b, err := repoServer(repo, name, []string{repo, name}).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	var wrote []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "wrote") || strings.HasPrefix(l, "moved") {
			wrote = append(wrote, l)
		}
	}
	if got := strings.Join(wrote, ","); got != "wrote objects,wrote refs,wrote logs,wrote worktrees/"+name {
		t.Errorf("%s\n%s", got, b)
	}
	if strings.Contains(string(b), "--readonly") {
		t.Error("the mounts failed:", string(b))
	}
}

func TestRepoShareAndMount(t *testing.T) {
	e := &Env{Name: "fix", Folder: "/p/fix"}
	if len(e.shares("/b")) != 4 || e.repoMount() != "" {
		t.Error("no repository was asked for")
	}
	e.Repo, e.Worktree = "/p/my web/.git", "fix"
	s := e.shares("/b")
	if last := s[len(s)-1]; len(s) != 5 || last.tag != "repo" || last.dir != e.Repo {
		t.Errorf("%+v", s)
	}
	if b, err := exec.Command("bash", "-n", "-c", e.repoMount()).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, b)
	}
	e.noRepo = true
	if len(e.shares("/b")) != 4 {
		t.Error("shared although it cannot be")
	}
	// a clone is for another folder
	c, _, err := e.settingsFor(CloneOptions{Name: "b", Folder: "/p/b"})
	if err != nil || c.Repo != "" || c.Worktree != "" {
		t.Errorf("%+v %v", c, err)
	}
}

func TestSetRepo(t *testing.T) {
	repo, wt := worktree(t)
	e := &Env{Name: "fix", Folder: wt, Memory: 1024, CPUs: 1}
	if err := (Change{Repo: true}).apply(e); err != nil || e.Repo != repo {
		t.Fatalf("%q %v", e.Repo, err)
	}
	if err := (Change{Without: []string{"repo"}}).apply(e); err != nil || e.Repo != "" || e.Worktree != "" {
		t.Errorf("%+v %v", e, err)
	}
	if err := (Change{Repo: true}).apply(&Env{Name: "t", Try: true, Folder: wt, Memory: 1024, CPUs: 1}); err == nil {
		t.Error("a try machine got a repository")
	}
}
