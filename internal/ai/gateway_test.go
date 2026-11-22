package ai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMetricsTracker(t *testing.T) {
	m := &MetricsTracker{}
	m.Record(RequestLog{
		Timestamp: time.Now(),
		Model:     "test-model",
		Provider:  "test-provider",
		Status:    200,
		LatencyMs: 120,
		Tokens:    45,
	})
	m.Record(RequestLog{
		Timestamp: time.Now(),
		Model:     "test-model",
		Provider:  "test-provider",
		Status:    500,
		LatencyMs: 80,
		Tokens:    0,
	})

	total, success, failed, tokens, recent := m.Snapshot()
	if total != 2 || success != 1 || failed != 1 || tokens != 45 {
		t.Errorf("unexpected metrics: total=%d, ok=%d, fail=%d, tokens=%d", total, success, failed, tokens)
	}
	if len(recent) != 2 {
		t.Errorf("expected 2 recent logs, got %d", len(recent))
	}
}

func TestResolveRoute(t *testing.T) {
	v := DefaultVault()
	v.Ollama.Enabled = true
	v.DeepSeek.Enabled = true
	v.DeepSeek.APIKey = "sk-deepseek-test"
	v.OpenRouter.Enabled = true
	v.OpenRouter.APIKey = "sk-or-v1-test"

	// 1. Ollama route
	rt, err := ResolveRoute(v, "ollama/llama3")
	if err != nil || rt.Provider != "ollama" || rt.Model != "llama3" {
		t.Errorf("expected Ollama route, got %+v (err: %v)", rt, err)
	}

	// 2. DeepSeek direct route
	rtDS, err := ResolveRoute(v, "deepseek/deepseek-chat")
	if err != nil || rtDS.Provider != "deepseek" || rtDS.Model != "deepseek-chat" {
		t.Errorf("expected DeepSeek route, got %+v (err: %v)", rtDS, err)
	}

	// 3. OpenRouter route
	rtOR, err := ResolveRoute(v, "anthropic/claude-3.5-sonnet")
	if err != nil || rtOR.Provider != "openrouter" {
		t.Errorf("expected OpenRouter route, got %+v (err: %v)", rtOR, err)
	}

	// 4. Fallback alias
	rtDef, err := ResolveRoute(v, "default")
	if err != nil || rtDef.Provider != "openrouter" {
		t.Errorf("expected default route to resolve, got %+v (err: %v)", rtDef, err)
	}
}

func TestHandleModels(t *testing.T) {
	tmp := t.TempDir()
	v := DefaultVault()
	v.OpenRouter.Enabled = true
	v.OpenRouter.APIKey = "sk-test"
	_ = SaveVault(tmp, v)

	req := httptest.NewRequest("GET", "/api/v1/ai/v1/models", nil)
	w := httptest.NewRecorder()

	HandleModels(w, req, tmp)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var data struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		t.Fatalf("failed to decode models response: %v", err)
	}

	if data.Object != "list" || len(data.Data) == 0 {
		t.Errorf("expected non-empty model list, got: %+v", data)
	}
}
