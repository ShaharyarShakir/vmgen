package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckProjectFolder(t *testing.T) {
	h := t.TempDir()
	base := filepath.Join(h, ".vms")
	for _, d := range []string{".ssh", ".vms", "code/app", ".sshx"} {
		os.MkdirAll(filepath.Join(h, d), 0o700)
	}
	os.Symlink(filepath.Join(h, ".ssh"), filepath.Join(h, "code", "keys"))
	for _, ok := range []string{"code", "code/app", ".sshx"} {
		if err := checkProjectFolder(h, base, filepath.Join(h, ok)); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "..", ".ssh", ".ssh/sub", ".vms", ".config/x", ".local", "code/keys"} {
		if checkProjectFolder(h, base, filepath.Join(h, bad)) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
