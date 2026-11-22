package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheCommand(t *testing.T) {
	base := t.TempDir()
	t.Setenv("VMGEN_HOME", base)
	os.MkdirAll(filepath.Join(base, ".images"), 0o755)
	f := filepath.Join(base, ".images", "old.iso")
	os.WriteFile(f, make([]byte, 10), 0o644)
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(f, old, old) // files changed in the last 30 minutes are never pruned
	if err := cmdCache([]string{"prune", "-n"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal("dry run removed the file")
	}
	if err := cmdCache([]string{"prune", "nonsense"}); err == nil {
		t.Fatal("bad kind accepted")
	}
	if err := cmdCache([]string{"prune", "images", "-y"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err == nil {
		t.Fatal("not removed")
	}
	if err := cmdCache(nil); err != nil {
		t.Fatal(err)
	}
}
