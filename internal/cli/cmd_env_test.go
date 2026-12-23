package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Checks how "vmgen new" reads its words and finds the project folder. Does not prove the environment is made.
func TestParseNewNameAndFolder(t *testing.T) {
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	dir := filepath.Join(tmp, "My_App.v2")
	for _, d := range []string{dir, filepath.Join(tmp, "x"), filepath.Join(dir, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args         []string
		name, folder string
	}{
		{nil, "my-app-v2", dir},
		{[]string{"."}, "my-app-v2", dir},
		{[]string{"api"}, "api", dir},
		{[]string{"api", "../x"}, "api", filepath.Join(tmp, "x")},
		{[]string{"../My_App.v2"}, "my-app-v2", dir},
		{[]string{".", "-n", "web"}, "web", dir},
		{[]string{"-n", "web", "sub"}, "web", filepath.Join(dir, "sub")},
		{[]string{"--with", "node", "."}, "my-app-v2", dir},
	}
	check := func() {
		for _, c := range cases {
			o, err := newOptions(c.args)
			if err != nil {
				t.Errorf("%q: %v", c.args, err)
				continue
			}
			if o.Name != c.name || o.Folder != c.folder {
				t.Errorf("%q: got %q %q, want %q %q", c.args, o.Name, o.Folder, c.name, c.folder)
			}
		}
	}
	check()
	for _, bad := range [][]string{{"a", "b", "c"}, {"-n", "x", "a", "b"}} {
		if _, _, err := parseNew(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}

	// inside a Git repository, the environment is for the repository's top folder
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if err := exec.Command("git", "init", "-q", dir).Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	cases = []struct {
		args         []string
		name, folder string
	}{
		{[]string{"."}, "my-app-v2", dir},
		{[]string{"api", "."}, "api", dir},
		{[]string{"../../x"}, "x", filepath.Join(tmp, "x")},
	}
	check()
}

func TestTrayUnitQuotesThePath(t *testing.T) {
	u := trayUnit(`/home/a b/100%/vmgen`)
	if !strings.Contains(u, `ExecStart="/home/a b/100%%/vmgen" tray`) || !strings.Contains(u, "WantedBy=default.target") {
		t.Fatal(u)
	}
}

func TestNewOptionsFromProject(t *testing.T) {
	d := t.TempDir()
	write := func(s string) { os.WriteFile(filepath.Join(d, "vmgen.yaml"), []byte(s), 0o644) }
	write("with: node\napt: jq\nmemory: 4096\nidle: 0\nports: [3000]\n")
	o, err := newOptions([]string{"web", d, "--with", "rust", "-c", "3"})
	if err != nil || strings.Join(o.Sets, " ") != "node rust" || o.Memory != 4096 || o.CPUs != 3 || o.Idle != 0 || len(o.Ports) != 1 {
		t.Fatalf("%v %+v", err, o)
	}
	if o, _ = newOptions([]string{"web", d, "-m", "1024", "--idle", "5"}); o.Memory != 1024 || o.CPUs != 2 || o.Idle != 5 {
		t.Fatalf("%+v", o)
	}
	// tests have no terminal, so what reaches out of the machine needs --trust
	write("with: mic\nallow: [5432]\n")
	if _, err := newOptions([]string{"web", d}); err == nil {
		t.Fatal("no question about the microphone and a localhost port")
	}
	if o, err = newOptions([]string{"web", d, "--trust"}); err != nil || len(o.Allow) != 1 {
		t.Fatalf("%v %+v", err, o)
	}
}
