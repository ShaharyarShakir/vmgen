package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"vmgen/internal/ai"
	"vmgen/internal/settings"
)

func TestGuardGateway(t *testing.T) {
	base := t.TempDir()
	key, _ := ai.NewKey(base, "t")
	g := &guard{port: 8000, base: base, token: "tok", next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })}
	do := func(method, path, host string, h map[string]string) int {
		r := httptest.NewRequest(method, path, nil)
		r.Host = host
		for k, v := range h {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w.Code
	}
	ai1 := "/api/v1/ai/v1/models"
	cases := []struct {
		name   string
		method string
		path   string
		host   string
		h      map[string]string
		want   int
	}{
		{"fixed old key", "GET", ai1, "10.0.2.2:8000", map[string]string{"Authorization": "Bearer vmgen-session"}, 401},
		{"vm with key", "GET", ai1, "10.0.2.2:8000", map[string]string{"Authorization": "Bearer " + key}, 200},
		{"x-api-key", "GET", ai1, "127.0.0.1:8000", map[string]string{"x-api-key": key}, 200},
		{"other private host", "GET", ai1, "192.168.1.5:8000", map[string]string{"Authorization": "Bearer " + key}, 403},
		{"key on the main UI", "GET", "/machines", "127.0.0.1:8000", map[string]string{"Authorization": "Bearer " + key}, 401},
		{"POST from a browser of another site", "POST", "/api/v1/ai/chat/completions", "127.0.0.1:8000", map[string]string{"x-api-key": key, "Origin": "http://evil.example"}, 403},
		{"POST from a tool, no browser headers", "POST", "/api/v1/ai/chat/completions", "10.0.2.2:8000", map[string]string{"x-api-key": key}, 200},
		{"UI POST without origin info", "POST", "/ai/keys", "127.0.0.1:8000", map[string]string{"Authorization": "Bearer tok"}, 403},
		{"UI POST same origin", "POST", "/ai/keys", "127.0.0.1:8000", map[string]string{"Authorization": "Bearer tok", "Origin": "http://127.0.0.1:8000"}, 200},
		{"UI POST from wails origin", "POST", "/ai/keys", "127.0.0.1:8000", map[string]string{"Authorization": "Bearer tok", "Origin": "wails://wails"}, 403},
	}
	for _, c := range cases {
		if got := do(c.method, c.path, c.host, c.h); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	ai.RevokeKey(base, ai.Keys(base)[0].ID)
	if got := do("GET", ai1, "10.0.2.2:8000", map[string]string{"Authorization": "Bearer " + key}); got != 401 {
		t.Errorf("revoked key: %d", got)
	}
}

func TestGuardPathAndOriginTricks(t *testing.T) {
	base := t.TempDir()
	key, _ := ai.NewKey(base, "t")
	g := &guard{port: 8000, base: base, token: "tok", next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })}
	do := func(method, path, host string, h map[string]string) int {
		r := httptest.NewRequest(method, path, nil)
		r.Host = host
		for k, v := range h {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w.Code
	}
	kh := map[string]string{"Authorization": "Bearer " + key}
	for _, p := range []string{"/api/v1/ai/../machines", "/api/v1/ai/v1/../../../jobs", "/api/v1/ai//../x", "/api/v1/ai/./models"} {
		if got := do("GET", p, "127.0.0.1:8000", kh); got != 401 {
			t.Errorf("gateway key on %s: %d, want 401", p, got)
		}
		if got := do("GET", p, "10.0.2.2:8000", map[string]string{"Authorization": "Bearer tok"}); got != 403 {
			t.Errorf("guest host on %s: %d, want 403", p, got)
		}
	}
	ui := map[string]string{"Authorization": "Bearer tok"}
	for name, h := range map[string]map[string]string{
		"null origin":           {"Origin": "null"},
		"null origin same-site": {"Origin": "null", "Sec-Fetch-Site": "same-origin"},
		"other port":            {"Origin": "http://127.0.0.1:9999"},
		"suffix host":           {"Origin": "http://127.0.0.1:8000.evil.example"},
		"cross-site fetch meta": {"Sec-Fetch-Site": "cross-site"},
		"same-site other port":  {"Sec-Fetch-Site": "same-site"},
		"referer prefix attack": {"Referer": "http://127.0.0.1:80001/x"},
		"referer other host":    {"Referer": "http://evil.example/http://127.0.0.1:8000/"},
	} {
		for k, v := range ui {
			h[k] = v
		}
		if got := do("POST", "/ai/keys", "127.0.0.1:8000", h); got != 403 {
			t.Errorf("%s: %d, want 403", name, got)
		}
	}
	for _, host := range []string{"evil.example:8000", "127.0.0.1", "127.0.0.1:8001", "localhost.evil.example:8000", "127.0.0.1:8000.evil.example", "[::1]:8000", ""} {
		if got := do("GET", "/", host, ui); got != 403 {
			t.Errorf("host %q: %d, want 403 (DNS rebinding)", host, got)
		}
	}
	if got := do("GET", "/", "127.0.0.1:8000", map[string]string{"Cookie": "vmgen_session=wrong"}); got != 401 {
		t.Errorf("wrong cookie: %d", got)
	}
	if got := do("GET", "/?token=wrong", "127.0.0.1:8000", nil); got != 403 {
		t.Errorf("wrong token: %d", got)
	}
}

func TestServerListensOnLoopbackOnly(t *testing.T) {
	s := New(Config{Port: 18123, Token: "t", Base: t.TempDir()})
	if s.http.Addr != "127.0.0.1:18123" {
		t.Fatalf("listens on %s", s.http.Addr)
	}
}

func TestSpacesPageIsMonitoringOnlyByDefault(t *testing.T) {
	t.Setenv("VMGEN_SETTINGS", t.TempDir()+"/settings.json")
	g := &guard{port: 8000, base: t.TempDir(), token: "tok", next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })}
	do := func(method, path string) int {
		r := httptest.NewRequest(method, path, nil)
		r.Host = "127.0.0.1:8000"
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Origin", "http://127.0.0.1:8000")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w.Code
	}
	for _, p := range []string{"/spaces/new", "/spaces/web/rm", "/spaces/web/do/pkg-add", "/spaces/web/do/ide-vscode"} {
		if got := do("POST", p); got != 403 {
			t.Errorf("POST %s: %d, want 403 (read-only by default)", p, got)
		}
	}
	for _, p := range []string{"/spaces", "/spaces/web", "/spaces/web/live", "/spaces/rows"} {
		if got := do("GET", p); got != 200 {
			t.Errorf("GET %s: %d", p, got)
		}
	}
	if got := do("POST", "/ai/keys"); got != 200 {
		t.Errorf("other pages are not affected: %d", got)
	}
	// the owner can turn it off
	if err := settings.Set("web_spaces_readonly", "0"); err != nil {
		t.Fatal(err)
	}
	if got := do("POST", "/spaces/web/rm"); got != 200 {
		t.Errorf("with web_spaces_readonly=0: %d", got)
	}
}
