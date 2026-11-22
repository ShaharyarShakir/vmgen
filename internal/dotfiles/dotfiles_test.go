package dotfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
func TestExtrasAreOptIn(t *testing.T) {
	dir := t.TempDir()
	none, err := GuestScriptOpts("dev", dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	all, _ := GuestScript("dev", dir)
	if !strings.Contains(none, "VMGEN_EXTRAS=0\n") || !strings.Contains(all, "VMGEN_EXTRAS=1\n") {
		t.Fatal("the extras switch is missing")
	}
	// every ripgrep/fzf/neovim step is behind the switch
	for _, w := range []string{"pkg ripgrep", "pkg fzf", "nvim-linux"} {
		i := strings.Index(none, w)
		if i < 0 {
			t.Fatalf("%s step gone", w)
		}
		if !strings.Contains(none[:i], `"$VMGEN_EXTRAS" = 1`) {
			t.Errorf("%s is not behind VMGEN_EXTRAS", w)
		}
	}
}

func TestPayloadIsDeterministic(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, ".zshrc"), []byte("x"), 0o644)
	a, err := Payload(d)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	os.Chtimes(filepath.Join(d, ".zshrc"), time.Now(), time.Now())
	b, _ := Payload(d)
	if a != b {
		t.Fatal("payload changes between runs, so the base key would too")
	}
}
