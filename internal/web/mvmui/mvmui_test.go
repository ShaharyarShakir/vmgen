package mvmui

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

func setup(t *testing.T) (*http.ServeMux, string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("VMGEN_HOME", dir)
	rec := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "fake")
	os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+rec+"\n"), 0o755)
	vm := filepath.Join(dir, "mvm", "web1")
	os.MkdirAll(vm, 0o755)
	os.WriteFile(filepath.Join(vm, "meta.env"), []byte("image=alpine\ncpus=1\nram=512M\nsize=2G\nslot=0\nip=172.30.0.10\n"), 0o644)
	os.WriteFile(filepath.Join(vm, "console.log"), []byte("boot ok\nvmgen: ssh ready\n"), 0o644)
	a := &app.App{Base: dir, Jobs: jobs.NewManager(bin), View: view.New("test")}
	mux := http.NewServeMux()
	Module{}.Mount(mux, a)
	return mux, rec, dir
}

func do(mux *http.ServeMux, method, path string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func wait(t *testing.T, rec string) string {
	for i := 0; i < 50; i++ {
		if b, _ := os.ReadFile(rec); len(b) > 0 {
			return strings.TrimSpace(string(b))
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("no job ran")
	return ""
}

func TestListLogAndActions(t *testing.T) {
	mux, rec, _ := setup(t)
	if w := do(mux, "GET", "/mvm/rows", nil); !strings.Contains(w.Body.String(), "web1") || !strings.Contains(w.Body.String(), "172.30.0.10") {
		t.Fatal(w.Body.String())
	}
	if w := do(mux, "GET", "/mvm/web1/log", nil); !strings.Contains(w.Body.String(), "ssh ready") {
		t.Fatal(w.Body.String())
	}
	if w := do(mux, "POST", "/mvm/nope/start", nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	do(mux, "POST", "/mvm/web1/rm", nil)
	if got := wait(t, rec); got != "mvm rm -y web1" {
		t.Fatal(got)
	}
}

func TestCreate(t *testing.T) {
	mux, rec, _ := setup(t)
	if w := do(mux, "POST", "/mvm/new", url.Values{"name": {"web1"}}); w.Code != 422 {
		t.Fatal("duplicate accepted", w.Code)
	}
	if w := do(mux, "POST", "/mvm/new", url.Values{"name": {"x"}, "ram": {"lots"}}); w.Code != 422 {
		t.Fatal("bad ram accepted", w.Code)
	}
	if w := do(mux, "POST", "/mvm/new", url.Values{"name": {"x y"}}); w.Code != 422 {
		t.Fatal("bad name accepted")
	}
	do(mux, "POST", "/mvm/new", url.Values{"name": {"n1"}, "image": {"ubuntu:24.04"}, "cpus": {"2"}, "ram": {"1G"}})
	if got := wait(t, rec); got != "mvm create n1 --start -i ubuntu:24.04 -c 2 -r 1G" {
		t.Fatal(got)
	}
}
