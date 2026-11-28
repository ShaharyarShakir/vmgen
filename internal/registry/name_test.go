package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExistsRefusesPaths(t *testing.T) {
	base := filepath.Join(t.TempDir(), "vms")
	os.MkdirAll(base, 0o700)
	os.WriteFile(filepath.Join(base, "..", "out.meta"), nil, 0o600)
	os.WriteFile(filepath.Join(base, "ok.meta"), nil, 0o600)
	if !Exists(base, "ok") {
		t.Error("ok")
	}
	for _, bad := range []string{"../out", "..", "", ".", "a/b"} {
		if Exists(base, bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
