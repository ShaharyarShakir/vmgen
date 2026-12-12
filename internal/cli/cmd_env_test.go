package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Checks how "vmgen new" reads its words. Does not prove the environment is made.
func TestParseNewNameAndFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My_App.v2")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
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
		{nil, "my-app-v2", "."},
		{[]string{"."}, "my-app-v2", "."},
		{[]string{"api"}, "api", "."},
		{[]string{"api", "../x"}, "api", "../x"},
		{[]string{"../My_App.v2"}, "my-app-v2", "../My_App.v2"},
		{[]string{".", "-n", "web"}, "web", "."},
		{[]string{"-n", "web", "sub"}, "web", "sub"},
		{[]string{"--with", "node", "."}, "my-app-v2", "."},
	}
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
	for _, bad := range [][]string{{"a", "b", "c"}, {"-n", "x", "a", "b"}} {
		if _, err := parseNew(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}
