package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type RequestLog struct {
	Timestamp time.Time `json:"timestamp"`
	Model     string    `json:"model"`
	Provider  string    `json:"provider"`
	Status    int       `json:"status"`
	LatencyMs int64     `json:"latency_ms"`
	Tokens    int       `json:"tokens"`
	Error     string    `json:"error,omitempty"`
}

type MetricsTracker struct {
	mu          sync.RWMutex
	TotalReqs   int64
	SuccessReqs int64
	FailedReqs  int64
	TotalTokens int64
	RecentLogs  []RequestLog
}

var Metrics = &MetricsTracker{
	RecentLogs: make([]RequestLog, 0, 50),
}

func (m *MetricsTracker) Record(log RequestLog) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.TotalReqs++
	if log.Status >= 200 && log.Status < 300 {
		m.SuccessReqs++
	} else {
		m.FailedReqs++
	}
	m.TotalTokens += int64(log.Tokens)

	if len(m.RecentLogs) >= 50 {
		m.RecentLogs = m.RecentLogs[1:]
	}
	m.RecentLogs = append(m.RecentLogs, log)
}

func (m *MetricsTracker) Snapshot() (total, success, failed, tokens int64, recent []RequestLog) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	copied := make([]RequestLog, len(m.RecentLogs))
	copy(copied, m.RecentLogs)
	return m.TotalReqs, m.SuccessReqs, m.FailedReqs, m.TotalTokens, copied
}

type chatPayload struct {
	Model    string          `json:"model"`
	Messages json.RawMessage `json:"messages"`
	Stream   bool            `json:"stream,omitempty"`
}

type chatResponse struct {
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// RouteTarget specifies where to dispatch an AI completion.
type RouteTarget struct {
	Provider string
	URL      string
	APIKey   string
	Headers  map[string]string
	Model    string
}

// ResolveRoute resolves which upstream AI provider handles the model request.
func ResolveRoute(v AIVault, reqModel string) (RouteTarget, error) {
	if reqModel == "" || reqModel == "default" {
		reqModel = v.DefaultModel
	} else if reqModel == "fast" {
		reqModel = v.FastModel
	} else if reqModel == "reasoning" {
		reqModel = v.ReasonModel
	}

	// 1. Ollama local model
	if strings.HasPrefix(reqModel, "ollama/") || (v.Ollama.Enabled && !strings.Contains(reqModel, "/")) {
		actual := strings.TrimPrefix(reqModel, "ollama/")
		base := strings.TrimRight(v.Ollama.BaseURL, "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		return RouteTarget{
			Provider: "ollama",
			URL:      base + "/chat/completions",
			Model:    actual,
		}, nil
	}

	// 2. DeepSeek direct
	if strings.HasPrefix(reqModel, "deepseek/") && v.DeepSeek.Enabled && v.DeepSeek.APIKey != "" {
		actual := strings.TrimPrefix(reqModel, "deepseek/")
		base := strings.TrimRight(v.DeepSeek.BaseURL, "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		return RouteTarget{
			Provider: "deepseek",
			URL:      base + "/chat/completions",
			APIKey:   v.DeepSeek.APIKey,
			Model:    actual,
		}, nil
	}

	// 3. Google Gemini direct
	if (strings.HasPrefix(reqModel, "google/") || strings.HasPrefix(reqModel, "gemini")) && v.Gemini.Enabled && v.Gemini.APIKey != "" {
		actual := strings.TrimPrefix(reqModel, "google/")
		base := strings.TrimRight(v.Gemini.BaseURL, "/")
		return RouteTarget{
			Provider: "gemini",
			URL:      base + "/chat/completions",
			APIKey:   v.Gemini.APIKey,
			Model:    actual,
		}, nil
	}

	// 4. OpenAI direct
	if strings.HasPrefix(reqModel, "openai/") && v.OpenAI.Enabled && v.OpenAI.APIKey != "" {
		actual := strings.TrimPrefix(reqModel, "openai/")
		base := strings.TrimRight(v.OpenAI.BaseURL, "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		return RouteTarget{
			Provider: "openai",
			URL:      base + "/chat/completions",
			APIKey:   v.OpenAI.APIKey,
			Model:    actual,
		}, nil
	}

	// 5. OpenRouter gateway (handles Claude, DeepSeek, OpenAI, Mistral, Llama, etc.)
	if v.OpenRouter.Enabled && v.OpenRouter.APIKey != "" {
		targetModel := reqModel
		if strings.HasPrefix(targetModel, "claude-") {
			targetModel = "anthropic/" + targetModel
		}
		base := strings.TrimRight(v.OpenRouter.BaseURL, "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		return RouteTarget{
			Provider: "openrouter",
			URL:      base + "/chat/completions",
			APIKey:   v.OpenRouter.APIKey,
			Headers: map[string]string{
				"HTTP-Referer": "http://127.0.0.1:8765",
				"X-Title":      "vmgen AI Gateway",
			},
			Model: targetModel,
		}, nil
	}

	// 6. Direct Anthropic fallback via Messages API
	if (strings.HasPrefix(reqModel, "anthropic/") || strings.HasPrefix(reqModel, "claude")) && v.Anthropic.Enabled && v.Anthropic.APIKey != "" {
		actual := strings.TrimPrefix(reqModel, "anthropic/")
		base := strings.TrimRight(v.Anthropic.BaseURL, "/")
		return RouteTarget{
			Provider: "anthropic",
			URL:      base + "/messages",
			APIKey:   v.Anthropic.APIKey,
			Headers: map[string]string{
				"x-api-key":         v.Anthropic.APIKey,
				"anthropic-version": "2023-06-01",
			},
			Model: actual,
		}, nil
	}

	return RouteTarget{}, fmt.Errorf("no enabled provider found in AI Key Vault capable of routing model '%s'", reqModel)
}

// HandleChatCompletions routes incoming OpenAI-compatible requests to the target provider.
func HandleChatCompletions(w http.ResponseWriter, r *http.Request, base string) {
	start := time.Now()
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "bad request body", http.StatusBadRequest)
		return
	}
	_ = r.Body.Close()

	var p chatPayload
	if err := json.Unmarshal(bodyBytes, &p); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}

	v := LoadVault(base)
	target, err := ResolveRoute(v, p.Model)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error": {"message": %q, "type": "routing_error"}}`, err.Error()), http.StatusBadGateway)
		return
	}

	// Adjust model in request payload to target provider's expected name
	var rawMap map[string]any
	if err := json.Unmarshal(bodyBytes, &rawMap); err == nil {
		rawMap["model"] = target.Model
		bodyBytes, _ = json.Marshal(rawMap)
	}

	outReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.URL, bytes.NewReader(bodyBytes))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	outReq.Header.Set("Content-Type", "application/json")
	if target.APIKey != "" {
		outReq.Header.Set("Authorization", "Bearer "+target.APIKey)
	}
	for k, v := range target.Headers {
		outReq.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 180 * time.Second}
	resp, err := client.Do(outReq)
	if err != nil {
		dur := time.Since(start).Milliseconds()
		Metrics.Record(RequestLog{
			Timestamp: time.Now(),
			Model:     p.Model,
			Provider:  target.Provider,
			Status:    http.StatusBadGateway,
			LatencyMs: dur,
			Error:     err.Error(),
		})
		http.Error(w, fmt.Sprintf(`{"error": {"message": %q, "type": "upstream_error"}}`, err.Error()), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	dur := time.Since(start).Milliseconds()

	// If streaming SSE
	if p.Stream && resp.StatusCode == http.StatusOK {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(resp.StatusCode)

		flusher, ok := w.(http.Flusher)
		buf := make([]byte, 4096)
		totalBytes := 0
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				totalBytes += n
				_, _ = w.Write(buf[:n])
				if ok {
					flusher.Flush()
				}
			}
			if rerr != nil {
				break
			}
		}

		Metrics.Record(RequestLog{
			Timestamp: time.Now(),
			Model:     p.Model,
			Provider:  target.Provider,
			Status:    resp.StatusCode,
			LatencyMs: dur,
			Tokens:    totalBytes / 4, // heuristic for streaming
		})
		return
	}

	// Non-streaming response
	respBytes, _ := io.ReadAll(resp.Body)
	for k, v := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "content-type") {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)

	tokens := 0
	var cr chatResponse
	if err := json.Unmarshal(respBytes, &cr); err == nil && cr.Usage.TotalTokens > 0 {
		tokens = cr.Usage.TotalTokens
	}

	Metrics.Record(RequestLog{
		Timestamp: time.Now(),
		Model:     p.Model,
		Provider:  target.Provider,
		Status:    resp.StatusCode,
		LatencyMs: dur,
		Tokens:    tokens,
	})
}

// HandleAnthropicMessages routes Anthropic Claude format requests directly or via OpenRouter.
func HandleAnthropicMessages(w http.ResponseWriter, r *http.Request, base string) {
	start := time.Now()
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "bad request body", http.StatusBadRequest)
		return
	}
	_ = r.Body.Close()

	v := LoadVault(base)

	// If direct Anthropic key is present, forward directly to Anthropic API
	if v.Anthropic.Enabled && v.Anthropic.APIKey != "" {
		url := strings.TrimRight(v.Anthropic.BaseURL, "/")
		if !strings.HasSuffix(url, "/messages") {
			url += "/messages"
		}
		outReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(bodyBytes))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		outReq.Header.Set("Content-Type", "application/json")
		outReq.Header.Set("x-api-key", v.Anthropic.APIKey)
		outReq.Header.Set("anthropic-version", "2023-06-01")

		client := &http.Client{Timeout: 180 * time.Second}
		resp, err := client.Do(outReq)
		if err != nil {
			Metrics.Record(RequestLog{
				Timestamp: time.Now(),
				Model:     "claude",
				Provider:  "anthropic",
				Status:    http.StatusBadGateway,
				LatencyMs: time.Since(start).Milliseconds(),
				Error:     err.Error(),
			})
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		for k, val := range resp.Header {
			w.Header()[k] = val
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}

	// Else if OpenRouter key is present, Claude Code can also run through OpenRouter
	if v.OpenRouter.Enabled && v.OpenRouter.APIKey != "" {
		// OpenRouter supports OpenAI format directly
		target, err := ResolveRoute(v, "anthropic/claude-3.5-sonnet")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		outReq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, target.URL, bytes.NewReader(bodyBytes))
		outReq.Header.Set("Content-Type", "application/json")
		outReq.Header.Set("Authorization", "Bearer "+target.APIKey)
		client := &http.Client{Timeout: 180 * time.Second}
		resp, err := client.Do(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}

	http.Error(w, `{"error": {"message": "Anthropic API key is not configured in vmgen AI Key Vault"}}`, http.StatusBadGateway)
}

// HandleModels returns an OpenAI-compatible list of available models.
func HandleModels(w http.ResponseWriter, r *http.Request, base string) {
	v := LoadVault(base)
	models := GetAvailableModels(v)

	type modelEntry struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	type modelList struct {
		Object string       `json:"object"`
		Data   []modelEntry `json:"data"`
	}

	res := modelList{
		Object: "list",
		Data:   make([]modelEntry, 0, len(models)),
	}
	now := time.Now().Unix()
	for _, m := range models {
		res.Data = append(res.Data, modelEntry{
			ID:      m.ID,
			Object:  "model",
			Created: now,
			OwnedBy: m.Provider,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// TestProvider performs a lightweight check against the provider's API.
func TestProvider(provider string, v AIVault) (bool, string) {
	client := &http.Client{Timeout: 5 * time.Second}
	switch provider {
	case "ollama":
		url := strings.TrimRight(v.Ollama.BaseURL, "/")
		if strings.HasSuffix(url, "/v1") {
			url = strings.TrimSuffix(url, "/v1")
		}
		url += "/api/tags"
		resp, err := client.Get(url)
		if err != nil {
			return false, "Ollama daemon unreachable: " + err.Error()
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true, "Ollama connected successfully"
		}
		return false, fmt.Sprintf("Ollama returned status %d", resp.StatusCode)

	case "openrouter":
		if strings.TrimSpace(v.OpenRouter.APIKey) == "" {
			return false, "OpenRouter API Key not set"
		}
		req, _ := http.NewRequest("GET", "https://openrouter.ai/api/v1/auth/key", nil)
		req.Header.Set("Authorization", "Bearer "+v.OpenRouter.APIKey)
		resp, err := client.Do(req)
		if err != nil {
			return false, "OpenRouter connection error: " + err.Error()
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true, "OpenRouter key authenticated"
		}
		return false, fmt.Sprintf("OpenRouter returned status %d", resp.StatusCode)

	case "anthropic":
		if strings.TrimSpace(v.Anthropic.APIKey) == "" {
			return false, "Anthropic API Key not set"
		}
		req, _ := http.NewRequest("POST", "https://api.anthropic.com/v1/messages", strings.NewReader(`{"model":"claude-3-5-haiku-20241022","max_tokens":1,"messages":[{"role":"user","content":"ping"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", v.Anthropic.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		resp, err := client.Do(req)
		if err != nil {
			return false, "Anthropic connection error: " + err.Error()
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true, "Anthropic API verified"
		}
		return false, fmt.Sprintf("Anthropic returned status %d", resp.StatusCode)

	case "openai":
		if strings.TrimSpace(v.OpenAI.APIKey) == "" {
			return false, "OpenAI API Key not set"
		}
		req, _ := http.NewRequest("GET", "https://api.openai.com/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+v.OpenAI.APIKey)
		resp, err := client.Do(req)
		if err != nil {
			return false, "OpenAI connection error: " + err.Error()
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true, "OpenAI API verified"
		}
		return false, fmt.Sprintf("OpenAI returned status %d", resp.StatusCode)

	case "gemini":
		if strings.TrimSpace(v.Gemini.APIKey) == "" {
			return false, "Gemini API Key not set"
		}
		req, _ := http.NewRequest("GET", "https://generativelanguage.googleapis.com/v1beta/models", nil)
		req.Header.Set("x-goog-api-key", v.Gemini.APIKey) // not in the URL: Go puts the URL in its error messages
		resp, err := client.Do(req)
		if err != nil {
			return false, "Gemini connection error: " + Scrub(err.Error(), v.Gemini.APIKey)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true, "Gemini API verified"
		}
		return false, fmt.Sprintf("Gemini returned status %d", resp.StatusCode)

	case "deepseek":
		if strings.TrimSpace(v.DeepSeek.APIKey) == "" {
			return false, "DeepSeek API Key not set"
		}
		req, _ := http.NewRequest("GET", "https://api.deepseek.com/models", nil)
		req.Header.Set("Authorization", "Bearer "+v.DeepSeek.APIKey)
		resp, err := client.Do(req)
		if err != nil {
			return false, "DeepSeek connection error: " + err.Error()
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return true, "DeepSeek API verified"
		}
		return false, fmt.Sprintf("DeepSeek returned status %d", resp.StatusCode)
	}

	return false, "unknown provider"
}

// Scrub removes secrets from text that is about to be shown or logged.
func Scrub(s string, secrets ...string) string {
	for _, x := range secrets {
		if x = strings.TrimSpace(x); len(x) >= 6 {
			s = strings.ReplaceAll(s, x, "[hidden]")
		}
	}
	return s
}
