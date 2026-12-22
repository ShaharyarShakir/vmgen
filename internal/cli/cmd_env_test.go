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
			o, err := parseNew(c.args)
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
		if _, err := parseNew(bad); err == nil {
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
