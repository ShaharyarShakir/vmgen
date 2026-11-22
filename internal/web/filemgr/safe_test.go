package filemgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVMPathQuotes(t *testing.T) {
	_, q, err := vmPath("/home/u/it's; rm -rf ~")
	if err != nil || q != `'/home/u/it'\''s; rm -rf ~'` {
		t.Fatalf("%q %v", q, err)
	}
	for _, bad := range []string{"", "rel/path", "/a\nb", "/a\x00b"} {
		if _, _, err := vmPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestProtectedVM(t *testing.T) {
	for p, want := range map[string]bool{"/": true, "/etc": true, "/home": true, "/home/u": true, "/root": true, "/home/u/x": false, "/srv/app": false, "/tmp/a": false} {
		if protectedVM(p, "u") != want {
			t.Errorf("%s: want %v", p, want)
		}
	}
	// "/*" style input is cleaned to a protected top-level path or quoted, never globbed
	if _, q, _ := vmPath("/*"); !strings.HasPrefix(q, "'") {
		t.Error("glob not quoted")
	}
}

func TestEntryName(t *testing.T) {
	for _, bad := range []string{"", "..", "a/b", `a\b`, "a\nb"} {
		if _, err := entryName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if n, err := entryName(" ok.txt "); err != nil || n != "ok.txt" {
		t.Error(n, err)
	}
}

func TestSpaceFullConfined(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	ok := []string{"/workspace", "/workspace/src", "/workspace/src/new.txt", "/workspace/src/../src"}
	for _, p := range ok {
		if _, err := spaceFull(root, p); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	bad := []string{"/etc/passwd", "/workspace/../etc", "/workspaceX/a", "/workspace/link", "/workspace/link/secret", "/workspace/link/new", "/", "/workspace/a\x00b"}
	for _, p := range bad {
		if _, err := spaceFull(root, p); err == nil {
			t.Errorf("%s accepted", p)
		}
	}
}

func TestSpaceFullRefusesBrokenSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "not-yet")
	if err := os.Symlink(outside, filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop", filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/workspace/dangling", "/workspace/loop", "/workspace/dangling/x"} {
		if _, err := spaceFull(root, p); err == nil {
			t.Errorf("%s accepted: a write would create %s", p, outside)
		}
	}
	if _, err := spaceFull(root, "/workspace/new-file.txt"); err != nil {
		t.Errorf("an ordinary new file was refused: %v", err)
	}
}

func TestProtectedVMSystemTrees(t *testing.T) {
	for p, want := range map[string]bool{"/usr/lib": true, "/var/lib": true, "/home/other": true, "/boot/grub": true, "/usr/lib/x": false, "/var/www/site": false, "/srv": true, "/opt/app": false} {
		if protectedVM(p, "u") != want {
			t.Errorf("%s: want %v", p, want)
		}
	}
}
