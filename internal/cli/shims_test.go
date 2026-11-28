package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A fake tool store: npm here is a script that, like the real one, finds node next to the path it was
// called by. This does not prove the real npm behaves.
func TestNpmShimIsNotASymlink(t *testing.T) {
	d := t.TempDir()
	bin := filepath.Join(d, "opt/installs/node/22/bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\necho node-ran\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "npm"), []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/node\"\n"), 0o755)
	shims := filepath.Join(d, "shims")
	script := strings.NewReplacer("/opt/vmgen-tools", filepath.Join(d, "opt"), "/etc/vmgen/shims", shims, "/etc/environment", filepath.Join(d, "environment")).Replace(spaceToolShimsScript("node"))
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	out, err := exec.Command(filepath.Join(shims, "npm")).CombinedOutput()
	if err != nil || string(out) != "node-ran\n" {
		t.Fatalf("npm: %v %q", err, out)
	}
}
