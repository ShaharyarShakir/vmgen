package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/detect"
	"vmgen/internal/envs"
)

func TestParseUp(t *testing.T) {
	o, err := parseUp([]string{"-y", "../x", "--code", "--git"})
	if err != nil || !o.yes || !o.git || o.editor != "code" || o.folder != "../x" {
		t.Fatalf("%+v %v", o, err)
	}
	for _, bad := range [][]string{{"a", "b"}, {"--nope"}} {
		if _, err := parseUp(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFreeName(t *testing.T) {
	base := t.TempDir()
	add := func(n string) {
		d := filepath.Join(envs.Dir(base), n)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "env.json"), []byte(`{"name":"`+n+`"}`), 0o644)
	}
	if n := freeName(base, "/p/web"); n != "web" {
		t.Fatal(n)
	}
	add("web")
	add("web-2")
	if n := freeName(base, "/q/web"); n != "web-3" {
		t.Fatal(n)
	}
	long := strings.Repeat("a", 31)
	add(long)
	if n := freeName(base, "/q/"+long); !envs.ValidName(n) || !strings.HasSuffix(n, "-2") {
		t.Fatal(n)
	}
}

func TestPlanText(t *testing.T) {
	f := &detect.Found{Why: [][2]string{{"node@22", "package.json"}, {"start: a\x1b[2K\nb", "x"}}, Notes: []string{"one"}}
	s := planText("web", "/p/web", nil, f)
	if !strings.Contains(s, "node@22  ") || strings.ContainsRune(s, 27) || !strings.Contains(s, "- one") {
		t.Fatalf("%q", s)
	}
	s = planText("web", "/p/web", &envs.Project{With: []string{"rust"}, Setup: []string{"make"}}, &detect.Found{})
	if !strings.Contains(s, "vmgen.yaml says") || !strings.Contains(s, "make") {
		t.Fatal(s)
	}
}
