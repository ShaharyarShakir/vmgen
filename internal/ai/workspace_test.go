package ai

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceEnv(t *testing.T) {
	hostEnv := WorkspaceEnv("host", 8765, "vmgw-test")
	if len(hostEnv) != 5 {
		t.Fatalf("expected 5 env items, got %d", len(hostEnv))
	}
	join := strings.Join(hostEnv, "\n")
	if !strings.Contains(join, "127.0.0.1:8765") {
		t.Errorf("hostEnv should contain 127.0.0.1:8765, got:\n%s", join)
	}
	if !strings.Contains(join, "vmgw-test") {
		t.Errorf("hostEnv should contain the key, got:\n%s", join)
	}

	vmEnv := WorkspaceEnv("vm", 8765, "vmgw-test")
	joinVM := strings.Join(vmEnv, "\n")
	if !strings.Contains(joinVM, "10.0.2.2:8765") {
		t.Errorf("vmEnv should contain 10.0.2.2:8765, got:\n%s", joinVM)
	}

	contEnv := WorkspaceEnv("container", 8765, "vmgw-test")
	joinCont := strings.Join(contEnv, "\n")
	if !strings.Contains(joinCont, "host.containers.internal:8765") {
		t.Errorf("contEnv should contain host.containers.internal:8765, got:\n%s", joinCont)
	}
}

func TestShellSnippet(t *testing.T) {
	snippet := ShellSnippet("host", 8765, "vmgw-test")
	if !strings.HasPrefix(snippet, "export OPENAI_BASE_URL=") {
		t.Errorf("expected snippet to start with export OPENAI_BASE_URL=, got:\n%s", snippet)
	}
}

func TestSetupToolConfigs(t *testing.T) {
	tmp := t.TempDir()
	baseURL := "http://127.0.0.1:8765/api/v1/ai"

	// Claude
	if err := SetupClaudeConfig(tmp, baseURL, "vmgw-test"); err != nil {
		t.Fatalf("SetupClaudeConfig failed: %v", err)
	}
	claudeData, err := os.ReadFile(filepath.Join(tmp, ".claude.json"))
	if err != nil {
		t.Fatalf("failed to read .claude.json: %v", err)
	}
	var claudeMap map[string]any
	if err := json.Unmarshal(claudeData, &claudeMap); err != nil || claudeMap["baseUrl"] != baseURL {
		t.Errorf("unexpected .claude.json content: %s", string(claudeData))
	}

	// Aider
	if err := SetupAiderConfig(tmp, baseURL, "vmgw-test"); err != nil {
		t.Fatalf("SetupAiderConfig failed: %v", err)
	}
	aiderData, err := os.ReadFile(filepath.Join(tmp, ".aider.conf.yml"))
	if err != nil {
		t.Fatalf("failed to read .aider.conf.yml: %v", err)
	}
	if !strings.Contains(string(aiderData), "openai-api-base: "+baseURL+"/v1") {
		t.Errorf("unexpected .aider.conf.yml content: %s", string(aiderData))
	}

	// OpenCode
	if err := SetupOpenCodeConfig(tmp, baseURL, "vmgw-test"); err != nil {
		t.Fatalf("SetupOpenCodeConfig failed: %v", err)
	}
	openCodeData, err := os.ReadFile(filepath.Join(tmp, ".opencode", "config.json"))
	if err != nil {
		t.Fatalf("failed to read config.json: %v", err)
	}
	var openCodeMap map[string]any
	if err := json.Unmarshal(openCodeData, &openCodeMap); err != nil || openCodeMap["apiKey"] != "vmgw-test" {
		t.Errorf("unexpected .opencode/config.json content: %s", string(openCodeData))
	}
}
