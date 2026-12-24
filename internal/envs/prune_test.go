package envs

import (
	"os"
	"path/filepath"
	"testing"

	"vmgen/internal/toolchain"
)

func TestUnusedToolsKeepsWhatAMachineUses(t *testing.T) {
	installed := []toolchain.ToolInfo{
		{Name: "node", Version: "22.23.5"}, {Name: "node", Version: "22.24.0"}, {Name: "node", Version: "20.1.0"},
		{Name: "rust", Version: "1.100.1"}, {Name: "rust", Version: "1.90.0"},
		{Name: "zig", Version: "0.14.0"},
		{Name: "github:anza-xyz/agave", Version: "4.4.2"},
	}
	all := []*Env{
		{Name: "a", Tools: []string{"node@22"}, Pins: map[string]string{"node@22": "22.24.0"}},
		// made before pins: nothing says which rust it uses, so every rust stays
		{Name: "b", Tools: []string{"rust"}},
		{Name: "c", Tools: []string{"github:anza-xyz/agave@4.4.2"}, Pins: map[string]string{"github:anza-xyz/agave@4.4.2": "4.4.2"}},
	}
	got := map[string]bool{}
	for _, u := range UnusedTools(installed, all) {
		got[u.Name+"@"+u.Version] = true
	}
	want := map[string]bool{"node@22.23.5": true, "node@20.1.0": true, "zig@0.14.0": true}
	if len(got) != len(want) {
		t.Fatalf("unused %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("%s should be unused: %v", k, got)
		}
	}
	// no machine at all: everything is unused
	if n := len(UnusedTools(installed, nil)); n != len(installed) {
		t.Errorf("no machines: %d unused", n)
	}
}

func TestEmptyFolderKeepsTheFolder(t *testing.T) {
	d := t.TempDir()
	if err := os.MkdirAll(filepath.Join(d, "cargo", "registry"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EmptyFolder(d); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(d); len(ents) != 0 {
		t.Errorf("left %d entries", len(ents))
	}
	if err := EmptyFolder(filepath.Join(d, "not-there")); err != nil {
		t.Errorf("a missing folder is empty already: %v", err)
	}
}
