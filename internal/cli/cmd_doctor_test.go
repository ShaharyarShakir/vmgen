package cli

import (
	"os"
	"path/filepath"
	"testing"

	"vmgen/internal/envs"
)

func TestKeepLogsOutlivesTheMachine(t *testing.T) {
	base := t.TempDir()
	e := &envs.Env{Name: "vmgen-doctor"}
	dir := filepath.Dir(e.ConsoleLog(base))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for n, s := range map[string]string{"console.log": "boot", "qemu.log": "", "env.json": "{}"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	keepLogs(base, e)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(envs.Dir(base), ".doctor-logs", e.Name)
	if b, err := os.ReadFile(filepath.Join(kept, "console.log")); err != nil || string(b) != "boot" {
		t.Errorf("console.log: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(kept, "env.json")); err == nil {
		t.Error("only logs are kept")
	}
	if len(envs.List(base)) != 0 {
		t.Error("the kept logs show up as an environment")
	}
}
