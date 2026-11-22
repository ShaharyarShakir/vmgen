package k8sui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vmgen/internal/jobs"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// newTest mounts the module with a fake "vmgen" that records its arguments.
func newTest(t *testing.T) (*http.ServeMux, string) {
	t.Helper()
	dir := t.TempDir()
	rec := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "fakevmgen")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+rec+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Base: dir, Jobs: jobs.NewManager(bin), View: view.New("test")}
	mux := http.NewServeMux()
	Module{}.Mount(mux, a)
	return mux, rec
}

func post(mux *http.ServeMux, path string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestCreateArgsPerKind(t *testing.T) {
	cases := []struct {
		name string
		form url.Values
		want string
	}{
		{"k3s", url.Values{"name": {"a"}, "flavor": {"k3s"}, "distro": {"debian:12"}, "servers": {"3"}, "agents": {"2"}}, "k8s create a --servers 3 --agents 2 -d debian:12"},
		{"talos", url.Values{"name": {"b"}, "flavor": {"talos"}, "distro": {"ubuntu:24.04"}, "servers": {"1"}, "agents": {"1"}, "ram": {"3G"}}, "k8s create b --talos --servers 1 --agents 1 -r 3G"},
		{"ms", url.Values{"name": {"c"}, "flavor": {"microshift"}, "distro": {"ubuntu:24.04"}, "msdistro": {"centos:9"}, "servers": {"1"}, "agents": {"1"}}, "k8s create c --microshift -d centos:9"},
	}
	for _, c := range cases {
		mux, rec := newTest(t)
		w := post(mux, "/k8s/new", c.form)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
		var got string
		for i := 0; i < 50; i++ {
			b, _ := os.ReadFile(rec)
			if got = strings.TrimSpace(string(b)); got != "" {
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
		if got != c.want {
			t.Errorf("%s: args %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCreateRefusals(t *testing.T) {
	mux, _ := newTest(t)
	for _, f := range []url.Values{
		{"name": {"x"}, "flavor": {"nope"}},
		{"name": {"x"}, "flavor": {"talos"}, "servers": {"2"}},
		{"name": {"x"}, "flavor": {"k3s"}, "servers": {"1"}, "agents": {"20"}},
	} {
		if w := post(mux, "/k8s/new", f); w.Code != 422 {
			t.Errorf("%v: %d, want 422", f, w.Code)
		}
	}
}
