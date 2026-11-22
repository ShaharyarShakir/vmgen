package hub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostGitConfig(t *testing.T) {
	// Test when GIT_CONFIG_GLOBAL points to a custom file
	tmpDir := t.TempDir()
	customConfig := filepath.Join(tmpDir, "custom_gitconfig")
	content := "[user]\n\tname = Test User\n\temail = test@example.com\n"
	if err := os.WriteFile(customConfig, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write custom gitconfig: %v", err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", customConfig)

	cfg := HostGitConfig()
	if !strings.Contains(string(cfg), "Test User") {
		t.Fatalf("expected HostGitConfig to contain 'Test User', got: %s", string(cfg))
	}
	if !strings.Contains(string(cfg), "test@example.com") {
		t.Fatalf("expected HostGitConfig to contain 'test@example.com', got: %s", string(cfg))
	}

	b64 := HostGitConfigB64()
	if b64 == "" {
		t.Fatal("expected non-empty HostGitConfigB64")
	}
}
