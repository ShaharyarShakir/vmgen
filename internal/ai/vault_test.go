package ai

import (
	"path/filepath"
	"testing"
)

func TestVaultSaveLoad(t *testing.T) {
	tmp := t.TempDir()
	v := DefaultVault()
	v.OpenRouter.APIKey = "sk-or-v1-abcdef1234567890"
	v.Anthropic.APIKey = "sk-ant-testkey1234567890"
	v.DefaultModel = "anthropic/claude-3.5-sonnet"

	if err := SaveVault(tmp, v); err != nil {
		t.Fatalf("SaveVault failed: %v", err)
	}

	loaded := LoadVault(tmp)
	if loaded.OpenRouter.APIKey != v.OpenRouter.APIKey {
		t.Errorf("expected OpenRouter key %q, got %q", v.OpenRouter.APIKey, loaded.OpenRouter.APIKey)
	}
	if loaded.Anthropic.APIKey != v.Anthropic.APIKey {
		t.Errorf("expected Anthropic key %q, got %q", v.Anthropic.APIKey, loaded.Anthropic.APIKey)
	}
	if loaded.DefaultModel != v.DefaultModel {
		t.Errorf("expected default model %q, got %q", v.DefaultModel, loaded.DefaultModel)
	}
}

func TestMaskKey(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", "Not configured"},
		{"1234", "••••••••"},
		{"sk-ant-api03-abcdefghijklmnop", "sk-ant-••••••••mnop"},
		{"sk-or-v1-1234567890123456", "sk-or-••••••••3456"},
		{"customkey9876543210", "cust••••••••3210"},
	}

	for _, tc := range tests {
		got := MaskKey(tc.in)
		if got != tc.want {
			t.Errorf("MaskKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestVaultFile(t *testing.T) {
	tmp := t.TempDir()
	p := VaultFile(tmp)
	if p == "" {
		t.Fatalf("expected non-empty vault file path")
	}
	// With no existing file, defaults to config home vmgen/ai_vault.json
	if filepath.Base(p) != "ai_vault.json" {
		t.Errorf("expected base ai_vault.json, got %q", filepath.Base(p))
	}
}
