package ai

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type ModelInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Provider    string `json:"provider"` // "openrouter", "anthropic", "openai", "deepseek", "gemini", "ollama"
	Description string `json:"description"`
	ContextLen  int    `json:"context_length"`
	Type        string `json:"type"` // "flagship", "coding", "fast", "reasoning"
}

// BuiltInModels lists the supported model catalog.
var BuiltInModels = []ModelInfo{
	{
		ID:          "anthropic/claude-3.7-sonnet",
		Name:        "Claude 3.7 Sonnet (Hybrid Reasoning)",
		Provider:    "anthropic",
		Description: "Latest Anthropic flagship with hybrid thinking and coding excellence.",
		ContextLen:  200000,
		Type:        "reasoning",
	},
	{
		ID:          "anthropic/claude-3.5-sonnet",
		Name:        "Claude 3.5 Sonnet",
		Provider:    "anthropic",
		Description: "Industry standard for programming, tool-use, and systems architecture.",
		ContextLen:  200000,
		Type:        "coding",
	},
	{
		ID:          "anthropic/claude-3.5-haiku",
		Name:        "Claude 3.5 Haiku",
		Provider:    "anthropic",
		Description: "Fast, highly responsive model ideal for autonomous workspace subagents.",
		ContextLen:  200000,
		Type:        "fast",
	},
	{
		ID:          "deepseek/deepseek-chat",
		Name:        "DeepSeek-V3",
		Provider:    "deepseek",
		Description: "High-intelligence open-weights architecture with low latency and low cost.",
		ContextLen:  64000,
		Type:        "coding",
	},
	{
		ID:          "deepseek/deepseek-reasoner",
		Name:        "DeepSeek-R1",
		Provider:    "deepseek",
		Description: "Reinforcement-learning reasoning model for complex algorithms and proofs.",
		ContextLen:  64000,
		Type:        "reasoning",
	},
	{
		ID:          "openai/gpt-4o",
		Name:        "GPT-4o",
		Provider:    "openai",
		Description: "OpenAI omni flagship with multimodal vision and fast code generation.",
		ContextLen:  128000,
		Type:        "flagship",
	},
	{
		ID:          "openai/gpt-4o-mini",
		Name:        "GPT-4o Mini",
		Provider:    "openai",
		Description: "Cost-efficient lightweight model for high-frequency editing.",
		ContextLen:  128000,
		Type:        "fast",
	},
	{
		ID:          "openai/o3-mini",
		Name:        "OpenAI o3-mini",
		Provider:    "openai",
		Description: "Fast reasoning model optimized for STEM and technical tasks.",
		ContextLen:  200000,
		Type:        "reasoning",
	},
	{
		ID:          "google/gemini-2.0-flash",
		Name:        "Gemini 2.0 Flash",
		Provider:    "gemini",
		Description: "Ultra-fast next-gen Google model with native tool execution.",
		ContextLen:  1000000,
		Type:        "fast",
	},
	{
		ID:          "google/gemini-2.0-pro-exp-02-05",
		Name:        "Gemini 2.0 Pro Experimental",
		Provider:    "gemini",
		Description: "Frontier multimodal model for deep code comprehension.",
		ContextLen:  2000000,
		Type:        "flagship",
	},
}

type ollamaTagsResponse struct {
	Models []struct {
		Name       string `json:"name"`
		Model      string `json:"model"`
		Size       int64  `json:"size"`
		Digest     string `json:"digest"`
		ModifiedAt string `json:"modified_at"`
	} `json:"models"`
}

// QueryOllamaModels queries local Ollama daemon on http://127.0.0.1:11434/api/tags.
func QueryOllamaModels(baseURL string) []ModelInfo {
	if baseURL == "" {
		baseURL = "http://127.0.0.1:11434"
	} else if strings.HasSuffix(baseURL, "/v1") {
		baseURL = strings.TrimSuffix(baseURL, "/v1")
	}
	url := strings.TrimRight(baseURL, "/") + "/api/tags"

	client := &http.Client{Timeout: 1200 * time.Millisecond}
	resp, err := client.Get(url)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var tr ollamaTagsResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil
	}

	var res []ModelInfo
	for _, m := range tr.Models {
		res = append(res, ModelInfo{
			ID:          "ollama/" + m.Name,
			Name:        "Ollama: " + m.Name,
			Provider:    "ollama",
			Description: "Local on-premise model running via Ollama daemon.",
			ContextLen:  32768,
			Type:        "coding",
		})
	}
	return res
}

// GetAvailableModels returns the list of models available according to vault provider configuration.
func GetAvailableModels(v AIVault) []ModelInfo {
	var list []ModelInfo

	// Local Ollama models
	if v.Ollama.Enabled {
		ollamaModels := QueryOllamaModels(v.Ollama.BaseURL)
		list = append(list, ollamaModels...)
	}

	// Cloud provider models
	hasOpenRouter := v.OpenRouter.Enabled && strings.TrimSpace(v.OpenRouter.APIKey) != ""
	hasAnthropic := v.Anthropic.Enabled && strings.TrimSpace(v.Anthropic.APIKey) != ""
	hasOpenAI := v.OpenAI.Enabled && strings.TrimSpace(v.OpenAI.APIKey) != ""
	hasDeepSeek := v.DeepSeek.Enabled && strings.TrimSpace(v.DeepSeek.APIKey) != ""
	hasGemini := v.Gemini.Enabled && strings.TrimSpace(v.Gemini.APIKey) != ""

	for _, m := range BuiltInModels {
		available := false
		switch m.Provider {
		case "anthropic":
			available = hasAnthropic || hasOpenRouter
		case "openai":
			available = hasOpenAI || hasOpenRouter
		case "deepseek":
			available = hasDeepSeek || hasOpenRouter
		case "gemini":
			available = hasGemini || hasOpenRouter
		}
		if available {
			list = append(list, m)
		}
	}

	return list
}
