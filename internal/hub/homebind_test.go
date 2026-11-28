package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Runs the real script with a fake machinectl. It does not prove how systemd-nspawn reads the file.
func TestDropHomeBindScript(t *testing.T) {
	dir, bin := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(bin, "machinectl"), []byte("#!/bin/sh\n[ \"$1\" = show ] && exit 1\nexit 0\n"), 0o755)
	f := filepath.Join(dir, "sp-a.nspawn")
	os.WriteFile(f, []byte("[Files]\nBind=/mnt/host\nBind=/mnt/host/proj:/workspace\n"), 0o644)
	run := func() string {
		c := exec.Command("bash", "-c", dropHomeBindScript("sp-a"))
		c.Env = append(os.Environ(), "VMGEN_NSPAWN_DIR="+dir, "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return string(out)
	}
	if out := run(); out != "VMGEN:HOMEBIND=REMOVED\n" {
		t.Fatalf("output %q", out)
	}
	b, _ := os.ReadFile(f)
	if string(b) != "[Files]\nBind=/mnt/host/proj:/workspace\n" {
		t.Fatalf("conf %q", b)
	}
	if out := run(); out != "" {
		t.Fatalf("second run changed something: %q", out)
	}
}
