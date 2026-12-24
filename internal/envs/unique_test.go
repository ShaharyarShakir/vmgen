package envs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These check lists and files only; no machine is made.

const twiceFile = "with: [rust, 'node,rust']\napt: [jq, jq]\nservices: [redis, redis]\nports: [3000, 3001, 3000]\nallow: [5432, 5433, 5432]\n"

func once(t *testing.T, e *Env) {
	t.Helper()
	if !slices.Equal(e.Sets, []string{"rust", "node"}) || !slices.Equal(e.Ports, []int{3000, 3001}) ||
		!slices.Equal(e.Allow, []int{5432, 5433}) || !slices.Equal(e.Services, []string{"redis"}) {
		t.Errorf("sets %v, ports %v, allow %v, services %v", e.Sets, e.Ports, e.Allow, e.Services)
	}
	for _, l := range [][]string{e.Tools, e.Packages} {
		if n := len(slices.Compact(slices.Sorted(slices.Values(l)))); n == 0 || n != len(l) {
			t.Errorf("empty or twice: %v", l)
		}
	}
}

func TestFlagsAndProjectFileListOnce(t *testing.T) {
	_, p, err := projectIn(t, twiceFile)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Sets: []string{"node", "rust", "zig"}, Packages: []string{"jq", "fd-find"}, Services: []string{"redis", "postgres"}}
	o.FromProject(p)
	if !slices.Equal(o.Sets, []string{"rust", "node", "zig"}) || !slices.Equal(o.Packages, []string{"jq", "fd-find"}) ||
		!slices.Equal(o.Services, []string{"redis", "postgres"}) {
		t.Fatalf("%v %v %v", o.Sets, o.Packages, o.Services)
	}
}

func TestApplyListsOnce(t *testing.T) {
	_, p, err := projectIn(t, twiceFile)
	if err != nil {
		t.Fatal(err)
	}
	if asks, err := p.Asks(nil); err != nil || len(asks) != 2 {
		t.Errorf("asks %q %v", asks, err)
	}
	e := &Env{}
	if err := p.onto(e); err != nil {
		t.Fatal(err)
	}
	e.needs()
	once(t, e)
}

func TestSetListsOnce(t *testing.T) {
	e := &Env{Name: "web", Memory: 2048, CPUs: 2, Allow: []int{5432, 5433}}
	c := Change{With: []string{"rust,node"}, Apt: []string{"jq", "jq"}, Service: []string{"redis", "redis"}, Ports: &[]int{3000, 3001, 3000}}
	for range 2 {
		if err := c.apply(e); err != nil {
			t.Fatal(err)
		}
		once(t, e)
	}
}

// An environment that an older version stored with duplicates.
func TestStoredTwiceIsReadAndSavedOnce(t *testing.T) {
	base := t.TempDir()
	saved(t, base, &Env{Name: "web", Sets: []string{"rust", "node", "rust"}, Tools: []string{"rust@stable", "node@lts", "pnpm@latest", "node@lts"},
		Packages: []string{"jq", "jq"}, Services: []string{"redis", "redis"}, Ports: []int{3000, 3001, 3000}, Allow: []int{5432, 5433, 5432}})
	e, err := Load(base, "web")
	if err != nil {
		t.Fatal(err)
	}
	once(t, e)
	d := t.TempDir()
	if err := writeProject(d, ProjectFile, "", projectOf(e)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(d, ProjectFile))
	for _, w := range []string{"rust", "node", "jq", "redis", "3000", "5432"} {
		if strings.Count(string(b), w) != 1 {
			t.Errorf("%s is not there once:\n%s", w, b)
		}
	}
}

// Presets of your own are written out as their tools, which two of them can share.
func TestSaveOwnPresetsListsToolsOnce(t *testing.T) {
	for n, tools := range map[string][]string{"mine-a": {"jq@latest", "zig@0.13"}, "mine-b": {"zig@0.13", "go@latest"}} {
		Sets[n] = Set{Tools: tools}
		defer delete(Sets, n)
	}
	e := &Env{Sets: []string{"mine-a", "mine-b", "jq@latest"}}
	with, _ := expand(e.Sets)
	e.Tools = with.Tools
	if p := projectOf(e); !slices.Equal(p.With, words{"jq@latest", "zig@0.13", "go@latest"}) {
		t.Fatal(p.With)
	}
}
