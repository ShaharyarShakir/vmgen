package folders

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// These use a made-up home folder. They do not prove anything about zoxide: merge gets its history as a list.

func tree(t *testing.T, dirs ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestProjects(t *testing.T) {
	home := tree(t, "code/app/.git", "code/app/web", "code/lib/.git", "notes", ".cache/dep/.git", "x/node_modules/pkg/.git",
		"code/app/inner/.git")
	outside := tree(t, "other/.git")
	found := repos(home)
	slices.Sort(found)
	want := []string{filepath.Join(home, "code/app"), filepath.Join(home, "code/lib")}
	if !slices.Equal(found, want) {
		t.Fatalf("found %v", found)
	}
	history := []string{filepath.Join(home, "notes"), filepath.Join(home, "code/app/web"), home, "/", outside,
		filepath.Join(home, ".cache/dep"), filepath.Join(home, "gone")}
	got := merge(home, history, found, func(f string) bool { _, err := os.Stat(f); return err == nil })
	want = []string{filepath.Join(home, "notes"), filepath.Join(home, "code/app"), filepath.Join(home, "code/lib")}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestSubfoldersAndChoices(t *testing.T) {
	root := tree(t, "a/deep", "b", ".git/objects", "node_modules/x", "target/debug", "odd$name")
	if err := os.Symlink("/", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if got := Subfolders(root); !slices.Equal(got, []string{"a", "b", "a/deep"}) {
		t.Fatalf("got %v", got)
	}
	if got := Choices(root, filepath.Join(root, "a/deep")); !slices.Equal(got, []string{"a/deep", ".", "a", "b"}) {
		t.Fatalf("got %v", got)
	}
	if got := Choices(root, "/"); got[0] != "." {
		t.Fatalf("from outside it starts at %q", got[0])
	}
	if got := Choices(filepath.Join(root, "b"), "/"); got != nil {
		t.Fatalf("nothing to choose, got %v", got)
	}
}

func TestResolve(t *testing.T) {
	root := tree(t, "src/api", "docs")
	outside := tree(t, "x")
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "src")
	for _, c := range []struct{ wd, path, want string }{
		{"/", "docs", "docs"}, {src, "api", "src/api"}, {src, "docs", "docs"}, {src, ".", "src"}, {"/", ".", ""},
		{"/", filepath.Join(root, "docs"), "docs"},
	} {
		got, ok := Resolve(root, c.wd, c.path)
		if !ok || got != filepath.Join(root, c.want) {
			t.Errorf("from %s, %q gave %q %v", c.wd, c.path, got, ok)
		}
	}
	for _, p := range []string{"..", "out", "out/x", "nope", outside, "/etc"} {
		if got, ok := Resolve(root, "/", p); ok {
			t.Errorf("%q was let through as %q", p, got)
		}
	}
}
