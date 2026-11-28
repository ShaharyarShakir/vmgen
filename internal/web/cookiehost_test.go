package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// It does not prove how a browser scopes cookies for vmgen.localhost.
func TestSessionCookieStaysOnTheUIName(t *testing.T) {
	g := &guard{port: 8000, base: t.TempDir(), token: "tok", next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })}
	do := func(path, host, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = host
		if cookie != "" {
			r.Header.Set("Cookie", "vmgen_session="+cookie)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	for _, h := range []string{"127.0.0.1:8000", "localhost:8000"} {
		w := do("/?token=tok", h, "")
		if w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "http://vmgen.localhost:8000/?token=tok" {
			t.Errorf("%s: cookie %q location %q", h, w.Header().Get("Set-Cookie"), w.Header().Get("Location"))
		}
		w = do("/machines", h, "tok")
		if w.Code != 401 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
			t.Errorf("%s: an old cookie got %d %q", h, w.Code, w.Header().Get("Set-Cookie"))
		}
	}
	w := do("/?token=tok", "vmgen.localhost:8000", "")
	if c := w.Header().Get("Set-Cookie"); !strings.Contains(c, "vmgen_session=tok") || strings.Contains(c, "Domain=") {
		t.Errorf("cookie %q", c)
	}
	if w := do("/machines", "vmgen.localhost:8000", "tok"); w.Code != 200 {
		t.Errorf("UI cookie: %d", w.Code)
	}
	if w := do("/machines", "evil.localhost:8000", "tok"); w.Code != 403 {
		t.Errorf("other name: %d", w.Code)
	}
}
