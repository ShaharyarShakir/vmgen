package dotfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultDir(t *testing.T) {
	d := DefaultDir()
	if d == "" {
		t.Fatalf("DefaultDir() returned empty")
	}
	if _, err := os.Stat(filepath.Join(d, "starship.toml")); err != nil {
		t.Errorf("starship.toml not found in default dotfiles dir %s: %v", d, err)
	}
	if _, err := os.Stat(filepath.Join(d, "zsh", ".zshrc")); err != nil {
		t.Errorf("zsh/.zshrc not found in default dotfiles dir %s: %v", d, err)
	}
}

func TestGuestScript(t *testing.T) {
	sc, err := GuestScript("dev", "")
	if err != nil {
		t.Fatalf("GuestScript failed: %v", err)
	}
	if !strings.Contains(sc, "curl -fsSL https://starship.rs/install.sh | sh -s -- -y") {
		t.Errorf("GuestScript missing starship installer")
	}
	if !strings.Contains(sc, "command -v zsh") {
		t.Errorf("GuestScript missing zsh check")
	}
	if !strings.Contains(sc, "VMGEN_USER='dev'") {
		t.Errorf("GuestScript missing VMGEN_USER")
	}
}
