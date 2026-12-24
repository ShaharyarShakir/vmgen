package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These use a folder in a temporary place. That reset also stops running machines is checked by hand, not here.

func TestResetTargetsKeepYourOwnFiles(t *testing.T) {
	base := t.TempDir()
	for _, d := range []string{"envs", ".cache", ".tools", ".host", "presets", "services"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	remove, keep, err := resetTargets(base, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(remove, " "); got != ".cache .host .tools envs" {
		t.Errorf("remove %q", got)
	}
	if got := strings.Join(keep, " "); got != "presets services" {
		t.Errorf("keep %q", got)
	}
	remove, keep, _ = resetTargets(base, true)
	if strings.Join(remove, " ") != ".host envs" || !strings.Contains(strings.Join(keep, " "), ".cache") {
		t.Errorf("--keep-downloads: remove %q keep %q", remove, keep)
	}
	if r, k, err := resetTargets(filepath.Join(base, "nothing"), false); r != nil || k != nil || err != nil {
		t.Errorf("a folder that is not there is nothing to reset: %v %v %v", r, k, err)
	}
}

func TestResetRefusesFoldersItMustNeverEmpty(t *testing.T) {
	for _, b := range []string{"", "/", "/home/me", "/home/me/"} {
		if safeBase(b, "/home/me") == nil {
			t.Errorf("%q must be refused", b)
		}
	}
	if err := safeBase("/home/me/.vms", "/home/me"); err != nil {
		t.Error(err)
	}
}
