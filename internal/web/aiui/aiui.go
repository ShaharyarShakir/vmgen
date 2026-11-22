package aiui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"vmgen/internal/ai"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "AI Gateway", Path: "/ai", Icon: "sparkles", Group: "Compute", Order: 41}}
}

type MaskedVault struct {
	OpenRouterKey string
	AnthropicKey  string
	OpenAIKey     string
	GeminiKey     string
	DeepSeekKey   string
	OllamaURL     string
}

type PageData struct {
	Tab          string // "models", "playground", "workspace"
	Vault        ai.AIVault
	MaskedVault  MaskedVault
	Models       []ai.ModelInfo
	TotalReqs    int64
	SuccessReqs  int64
	FailedReqs   int64
	TotalTokens  int64
	RecentLogs   []ai.RequestLog
	Keys         []ai.KeyInfo
	NewKey       string // shown once, right after it is made
	SnippetHost  string
	SnippetVM    string
	SnippetCont  string
	Message      string
	Error        string
	ChatPrompt   string
	ChatModel    string
	ChatResponse string
	ProviderTest map[string]string // provider -> "ok: message" or "err: message"
}

type handler struct {
	a *app.App
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a: a}

	// AI REST API Gateway Endpoints
	mux.HandleFunc("POST /api/v1/ai/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		ai.HandleChatCompletions(w, r, a.Base)
	})
	mux.HandleFunc("POST /api/v1/ai/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		ai.HandleChatCompletions(w, r, a.Base)
	})
	mux.HandleFunc("POST /api/v1/ai/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		ai.HandleAnthropicMessages(w, r, a.Base)
	})
	mux.HandleFunc("POST /api/v1/ai/messages", func(w http.ResponseWriter, r *http.Request) {
		ai.HandleAnthropicMessages(w, r, a.Base)
	})
	mux.HandleFunc("GET /api/v1/ai/v1/models", func(w http.ResponseWriter, r *http.Request) {
		ai.HandleModels(w, r, a.Base)
	})
	mux.HandleFunc("GET /api/v1/ai/models", func(w http.ResponseWriter, r *http.Request) {
		ai.HandleModels(w, r, a.Base)
	})

	// Web UI Endpoints
	mux.HandleFunc("GET /ai", h.view)
	mux.HandleFunc("POST /ai/vault", h.saveVault)
	mux.HandleFunc("POST /ai/test/{provider}", h.testProvider)
	mux.HandleFunc("POST /ai/chat", h.playgroundChat)
	mux.HandleFunc("POST /ai/setup-tool", h.setupTool)
	mux.HandleFunc("POST /ai/keys", h.newKey)
	mux.HandleFunc("POST /ai/keys/{id}/revoke", h.revokeKey)
}

func (h *handler) pageData(tab string) PageData {
	if tab == "" {
		tab = "models"
	}
	v := ai.LoadVault(h.a.Base)
	total, success, failed, tokens, recent := ai.Metrics.Snapshot()
	models := ai.GetAvailableModels(v)

	return PageData{
		Tab:   tab,
		Vault: v,
		MaskedVault: MaskedVault{
			OpenRouterKey: ai.MaskKey(v.OpenRouter.APIKey),
			AnthropicKey:  ai.MaskKey(v.Anthropic.APIKey),
			OpenAIKey:     ai.MaskKey(v.OpenAI.APIKey),
			GeminiKey:     ai.MaskKey(v.Gemini.APIKey),
			DeepSeekKey:   ai.MaskKey(v.DeepSeek.APIKey),
			OllamaURL:     v.Ollama.BaseURL,
		},
		Models:       models,
		TotalReqs:    total,
		SuccessReqs:  success,
		FailedReqs:   failed,
		TotalTokens:  tokens,
		RecentLogs:   recent,
		Keys:         ai.Keys(h.a.Base),
		SnippetHost:  ai.ShellSnippet("host", h.a.Port, keyHint),
		SnippetVM:    ai.ShellSnippet("vm", h.a.Port, keyHint),
		SnippetCont:  ai.ShellSnippet("container", h.a.Port, keyHint),
		ProviderTest: make(map[string]string),
	}
}

func (h *handler) render(w http.ResponseWriter, r *http.Request, d PageData) {
	if r.Header.Get("HX-Request") == "true" {
		h.a.View.Fragment(w, "aiui/ai.html", "panel", d)
	} else {
		h.a.View.Page(w, "AI Gateway", "/ai", "aiui/ai.html", d)
	}
}

func (h *handler) view(w http.ResponseWriter, r *http.Request) {
	tab := r.URL.Query().Get("tab")
	h.render(w, r, h.pageData(tab))
}

func (h *handler) saveVault(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		d := h.pageData("models")
		d.Error = "Invalid form submission"
		h.render(w, r, d)
		return
	}

	curr := ai.LoadVault(h.a.Base)

	// Helper to update API key only if user provided a new non-empty, non-masked string
	updateKey := func(input string, current string) string {
		input = strings.TrimSpace(input)
		if input == "" || strings.Contains(input, "••••") {
			return current
		}
		return input
	}

	curr.OpenRouter.APIKey = updateKey(r.FormValue("openrouter_key"), curr.OpenRouter.APIKey)
	curr.OpenRouter.Enabled = r.FormValue("openrouter_enabled") == "on" || curr.OpenRouter.APIKey != ""

	curr.Anthropic.APIKey = updateKey(r.FormValue("anthropic_key"), curr.Anthropic.APIKey)
	curr.Anthropic.Enabled = r.FormValue("anthropic_enabled") == "on" || curr.Anthropic.APIKey != ""

	curr.OpenAI.APIKey = updateKey(r.FormValue("openai_key"), curr.OpenAI.APIKey)
	curr.OpenAI.Enabled = r.FormValue("openai_enabled") == "on" || curr.OpenAI.APIKey != ""

	curr.Gemini.APIKey = updateKey(r.FormValue("gemini_key"), curr.Gemini.APIKey)
	curr.Gemini.Enabled = r.FormValue("gemini_enabled") == "on" || curr.Gemini.APIKey != ""

	curr.DeepSeek.APIKey = updateKey(r.FormValue("deepseek_key"), curr.DeepSeek.APIKey)
	curr.DeepSeek.Enabled = r.FormValue("deepseek_enabled") == "on" || curr.DeepSeek.APIKey != ""

	ollamaURL := strings.TrimSpace(r.FormValue("ollama_url"))
	if ollamaURL != "" {
		curr.Ollama.BaseURL = ollamaURL
	}
	curr.Ollama.Enabled = r.FormValue("ollama_enabled") == "on"

	if dm := strings.TrimSpace(r.FormValue("default_model")); dm != "" {
		curr.DefaultModel = dm
	}
	if fm := strings.TrimSpace(r.FormValue("fast_model")); fm != "" {
		curr.FastModel = fm
	}
	if rm := strings.TrimSpace(r.FormValue("reason_model")); rm != "" {
		curr.ReasonModel = rm
	}
	curr.Failover = r.FormValue("failover") == "on"

	if err := ai.SaveVault(h.a.Base, curr); err != nil {
		d := h.pageData("models")
		d.Error = "Failed to save AI vault: " + err.Error()
		h.render(w, r, d)
		return
	}

	d := h.pageData("models")
	d.Message = "AI Key Vault credentials updated successfully"
	h.render(w, r, d)
}

func (h *handler) testProvider(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "models"
	}
	v := ai.LoadVault(h.a.Base)
	ok, msg := ai.TestProvider(provider, v)

	d := h.pageData(tab)
	if ok {
		d.Message = fmt.Sprintf("[%s] %s", strings.ToUpper(provider), msg)
		d.ProviderTest[provider] = "ok: " + msg
	} else {
		d.Error = fmt.Sprintf("[%s] Test failed: %s", strings.ToUpper(provider), msg)
		d.ProviderTest[provider] = "err: " + msg
	}
	h.render(w, r, d)
}

func (h *handler) playgroundChat(w http.ResponseWriter, r *http.Request) {
	model := strings.TrimSpace(r.FormValue("model"))
	prompt := strings.TrimSpace(r.FormValue("prompt"))

	d := h.pageData("playground")
	d.ChatModel = model
	d.ChatPrompt = prompt

	if prompt == "" {
		d.Error = "Please enter a prompt for the AI playground"
		h.render(w, r, d)
		return
	}

	v := ai.LoadVault(h.a.Base)
	target, err := ai.ResolveRoute(v, model)
	if err != nil {
		d.Error = "Routing error: " + err.Error()
		h.render(w, r, d)
		return
	}

	// Prepare simple chat completions payload
	payloadMap := map[string]any{
		"model": target.Model,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		"stream": false,
	}
	payloadBytes, _ := json.Marshal(payloadMap)

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.URL, bytes.NewReader(payloadBytes))
	if err != nil {
		d.Error = "Failed to build request: " + err.Error()
		h.render(w, r, d)
		return
	}

	req.Header.Set("Content-Type", "application/json")
	if target.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+target.APIKey)
	}
	for k, val := range target.Headers {
		req.Header.Set(k, val)
	}

	client := &http.Client{Timeout: 60 * 1000 * 1000 * 1000} // 60s
	resp, err := client.Do(req)
	if err != nil {
		d.Error = "Completion request failed: " + err.Error()
		h.render(w, r, d)
		return
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		d.Error = fmt.Sprintf("Upstream returned HTTP %d: %s", resp.StatusCode, string(respBytes))
		h.render(w, r, d)
		return
	}

	// Parse content from OpenAI or Anthropic response
	var generic map[string]any
	if err := json.Unmarshal(respBytes, &generic); err == nil {
		// OpenAI format: choices[0].message.content
		if choices, ok := generic["choices"].([]any); ok && len(choices) > 0 {
			if ch0, ok := choices[0].(map[string]any); ok {
				if msg, ok := ch0["message"].(map[string]any); ok {
					if content, ok := msg["content"].(string); ok {
						d.ChatResponse = content
					}
				}
			}
		}
		// Anthropic format: content[0].text
		if d.ChatResponse == "" {
			if contentArr, ok := generic["content"].([]any); ok && len(contentArr) > 0 {
				if c0, ok := contentArr[0].(map[string]any); ok {
					if text, ok := c0["text"].(string); ok {
						d.ChatResponse = text
					}
				}
			}
		}
	}

	if d.ChatResponse == "" {
		d.ChatResponse = string(respBytes)
	}

	h.render(w, r, d)
}

func (h *handler) setupTool(w http.ResponseWriter, r *http.Request) {
	tool := r.FormValue("tool")
	d := h.pageData("workspace")
	key, kerr := ai.NewKey(h.a.Base, "host: "+tool)
	if kerr != nil {
		d.Error = "Could not make a gateway key: " + kerr.Error()
		h.render(w, r, d)
		return
	}
	d.Keys = ai.Keys(h.a.Base)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d/api/v1/ai", h.a.Port)

	var err error
	switch tool {
	case "claude":
		err = ai.SetupClaudeConfig("", baseURL, key)
		if err == nil {
			d.Message = "Configured Claude Code CLI (~/.claude.json) pointing to vmgen Gateway"
		}
	case "aider":
		err = ai.SetupAiderConfig("", baseURL, key)
		if err == nil {
			d.Message = "Configured Aider (~/.aider.conf.yml) pointing to vmgen Gateway"
		}
	case "opencode":
		err = ai.SetupOpenCodeConfig("", baseURL, key)
		if err == nil {
			d.Message = "Configured OpenCode (~/.opencode/config.json) pointing to vmgen Gateway"
		}
	default:
		err = fmt.Errorf("unknown tool %s", tool)
	}

	if err != nil {
		d.Error = "Tool setup error: " + err.Error()
	}
	h.render(w, r, d)
}

// keyHint stands in for a real key in the copy-paste snippets until one is made.
const keyHint = "PASTE-A-GATEWAY-KEY"

func (h *handler) newKey(w http.ResponseWriter, r *http.Request) {
	d := h.pageData("workspace")
	key, err := ai.NewKey(h.a.Base, r.FormValue("label"))
	if err != nil {
		d.Error = err.Error()
		h.render(w, r, d)
		return
	}
	d.NewKey = key
	d.Keys = ai.Keys(h.a.Base)
	d.SnippetHost = ai.ShellSnippet("host", h.a.Port, key)
	d.SnippetVM = ai.ShellSnippet("vm", h.a.Port, key)
	d.SnippetCont = ai.ShellSnippet("container", h.a.Port, key)
	d.Message = "Key made. Copy it now: it cannot be shown again."
	h.render(w, r, d)
}

func (h *handler) revokeKey(w http.ResponseWriter, r *http.Request) {
	d := h.pageData("workspace")
	if err := ai.RevokeKey(h.a.Base, r.PathValue("id")); err != nil {
		d.Error = err.Error()
	} else {
		d.Message = "Key revoked. Anything using it stops working."
	}
	d.Keys = ai.Keys(h.a.Base)
	h.render(w, r, d)
}
