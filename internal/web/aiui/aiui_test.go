package aiui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

func TestAIUIModule(t *testing.T) {
	mod := Module{}
	nav := mod.Nav()
	if len(nav) != 1 || nav[0].Path != "/ai" {
		t.Fatalf("unexpected nav items: %+v", nav)
	}

	tmp := t.TempDir()
	a := &app.App{
		Base: tmp,
		View: view.New("test"),
	}

	mux := http.NewServeMux()
	mod.Mount(mux, a)

	req := httptest.NewRequest("GET", "/ai", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200 OK from /ai, got %d", w.Code)
	}
}
