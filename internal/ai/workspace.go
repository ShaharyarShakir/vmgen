package ai

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// WorkspaceEnv returns the environment variables for AI developer tools.
// targetType can be "host", "vm" (SLIRP gateway 10.0.2.2), or "container" (host.containers.internal).
func WorkspaceEnv(targetType string, port int, key string) []string {
	if port <= 0 {
		port = 8765
	}
	var hostAddr string
	switch targetType {
	case "vm":
		hostAddr = fmt.Sprintf("10.0.2.2:%d", port)
	case "container":
		hostAddr = fmt.Sprintf("host.containers.internal:%d", port)
	default:
		hostAddr = fmt.Sprintf("127.0.0.1:%d", port)
	}

	return []string{
		fmt.Sprintf("OPENAI_BASE_URL=http://%s/api/v1/ai/v1", hostAddr),
		"OPENAI_API_KEY=" + key,
		fmt.Sprintf("ANTHROPIC_BASE_URL=http://%s/api/v1/ai", hostAddr),
		"ANTHROPIC_API_KEY=" + key,
		fmt.Sprintf("AI_GATEWAY_URL=http://%s/api/v1/ai", hostAddr),
	}
}

// ShellSnippet generates shell export statements for terminal copy-paste.
func ShellSnippet(targetType string, port int, key string) string {
	envs := WorkspaceEnv(targetType, port, key)
	var out string
	for _, e := range envs {
		out += fmt.Sprintf("export %s\n", e)
	}
	return out
}

// SetupClaudeConfig writes a ~/.claude.json pointing to vmgen gateway.
func SetupClaudeConfig(homeDir, baseURL, key string) error {
	if homeDir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		homeDir = h
	}
	p := filepath.Join(homeDir, ".claude.json")
	cfg := map[string]any{
		"primaryApiKey": key,
		"baseUrl":       baseURL,
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0600)
}

// SetupAiderConfig writes a ~/.aider.conf.yml pointing to vmgen gateway.
func SetupAiderConfig(homeDir, baseURL, key string) error {
	if homeDir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		homeDir = h
	}
	p := filepath.Join(homeDir, ".aider.conf.yml")
	content := fmt.Sprintf("openai-api-base: %s/v1\nopenai-api-key: %s\nmodel: openai/anthropic/claude-3.5-sonnet\n", baseURL, key)
	return os.WriteFile(p, []byte(content), 0600)
}

// SetupOpenCodeConfig writes an ~/.opencode/config.json pointing to vmgen gateway.
func SetupOpenCodeConfig(homeDir, baseURL, key string) error {
	if homeDir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		homeDir = h
	}
	dir := filepath.Join(homeDir, ".opencode")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	p := filepath.Join(dir, "config.json")
	cfg := map[string]any{
		"endpoint": baseURL + "/v1",
		"apiKey":   key,
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0600)
}
