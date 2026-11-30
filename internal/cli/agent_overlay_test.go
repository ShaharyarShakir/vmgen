package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"vmgen/internal/agent"
)

// The export script on a plain folder standing in for an upper layer. Whiteouts and opaque folders need a
// real overlay (checked by hand on the hub).
func TestExportScript(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	upper, lower := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(upper, "d"), 0o755)
	os.MkdirAll(filepath.Join(upper, "node_modules/x"), 0o755)
	os.MkdirAll(filepath.Join(upper, ".git"), 0o755)
	os.WriteFile(filepath.Join(upper, "d/f"), []byte("body"), 0o755)
	os.WriteFile(filepath.Join(upper, "node_modules/x/y"), []byte("y"), 0o644)
	os.WriteFile(filepath.Join(upper, ".git/config"), []byte("evil"), 0o644)
	os.Symlink("/etc/shadow", filepath.Join(upper, "l"))
	var out, errOut bytes.Buffer
	c := exec.Command("python3", "-I", "-c", exportPy, upper, lower)
	c.Stdout, c.Stderr = &out, &errOut
	if err := c.Run(); err != nil {
		t.Fatal(err, errOut.String())
	}
	l, err := agent.ReadLayer(&out, filepath.Join(t.TempDir(), "l"))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Ops) != 2 || l.Ops[0].Path != "d/f" || l.Ops[0].Mode != 0o755 || l.Ops[1].Link != "/etc/shadow" {
		t.Fatalf("%+v", l.Ops)
	}
	if b, _ := os.ReadFile(filepath.Join(l.Dir, "d/f")); string(b) != "body" || l.Skipped["node_modules"] != 1 {
		t.Fatalf("%q %v", b, l.Skipped)
	}
}

func TestOverlayScriptRefusesOptionCharacters(t *testing.T) {
	for _, p := range []string{"/mnt/host/a,upperdir=/etc", "/mnt/host/a:/etc", `/mnt/host/a\b`, "/mnt/host/a\nb"} {
		if _, err := overlayScript("0123abcd", p); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
}
