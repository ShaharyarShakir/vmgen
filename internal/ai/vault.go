package ai

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type ProviderConfig struct {
	Enabled bool   `json:"enabled"`
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url,omitempty"`
}

type AIVault struct {
	OpenRouter ProviderConfig `json:"openrouter"`
	Anthropic  ProviderConfig `json:"anthropic"`
	OpenAI     ProviderConfig `json:"openai"`
	Gemini     ProviderConfig `json:"gemini"`
	DeepSeek   ProviderConfig `json:"deepseek"`
	Ollama     ProviderConfig `json:"ollama"`

	DefaultModel string `json:"default_model"`
	FastModel    string `json:"fast_model"`
	ReasonModel  string `json:"reason_model"`
	Failover     bool   `json:"failover"`
}

func DefaultVault() AIVault {
	return AIVault{
		OpenRouter: ProviderConfig{Enabled: false, BaseURL: "https://openrouter.ai/api/v1"},
		Anthropic:  ProviderConfig{Enabled: false, BaseURL: "https://api.anthropic.com/v1"},
		OpenAI:     ProviderConfig{Enabled: false, BaseURL: "https://api.openai.com/v1"},
		Gemini:     ProviderConfig{Enabled: false, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai"},
		DeepSeek:   ProviderConfig{Enabled: false, BaseURL: "https://api.deepseek.com/v1"},
		Ollama:     ProviderConfig{Enabled: true, BaseURL: "http://127.0.0.1:11434/v1"},

		DefaultModel: "anthropic/claude-3.5-sonnet",
		FastModel:    "deepseek/deepseek-chat",
		ReasonModel:  "deepseek/deepseek-reasoner",
		Failover:     true,
	}
}

// VaultFile returns the path where the AI keys vault is securely saved.
func VaultFile(base string) string {
	if v := os.Getenv("VMGEN_AI_VAULT"); v != "" {
		return v
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		h, _ := os.UserHomeDir()
		cfg = filepath.Join(h, ".config")
	}
	p := filepath.Join(cfg, "vmgen", "ai_vault.json")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	// Fall back to base directory
	if base != "" {
		bp := filepath.Join(base, ".ai_vault.json")
		if _, err := os.Stat(bp); err == nil {
			return bp
		}
	}
	return p
}

// LoadVault loads credentials and provider configuration from host vault.
func LoadVault(base string) AIVault {
	v := DefaultVault()
	p := VaultFile(base)
	b, err := os.ReadFile(p)
	if err != nil {
		return v
	}
	_ = json.Unmarshal(b, &v)

	// Ensure default URLs are set if empty
	if v.OpenRouter.BaseURL == "" {
		v.OpenRouter.BaseURL = "https://openrouter.ai/api/v1"
	}
	if v.Anthropic.BaseURL == "" {
		v.Anthropic.BaseURL = "https://api.anthropic.com/v1"
	}
	if v.OpenAI.BaseURL == "" {
		v.OpenAI.BaseURL = "https://api.openai.com/v1"
	}
	if v.Gemini.BaseURL == "" {
		v.Gemini.BaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"
	}
	if v.DeepSeek.BaseURL == "" {
		v.DeepSeek.BaseURL = "https://api.deepseek.com/v1"
	}
	if v.Ollama.BaseURL == "" {
		v.Ollama.BaseURL = "http://127.0.0.1:11434/v1"
	}

	return v
}

// SaveVault stores credentials securely on host with 0600 mode.
func SaveVault(base string, v AIVault) error {
	p := VaultFile(base)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0600)
}

// MaskKey hides all but the beginning and end of a secret key.
func MaskKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return "Not configured"
	}
	if len(key) <= 8 {
		return "••••••••"
	}
	prefixLen := 4
	if strings.HasPrefix(key, "sk-ant-") {
		prefixLen = 7
	} else if strings.HasPrefix(key, "sk-or-") {
		prefixLen = 6
	}
	if len(key) <= prefixLen+4 {
		return key[:prefixLen] + "••••"
	}
	return key[:prefixLen] + "••••••••" + key[len(key)-4:]
}
