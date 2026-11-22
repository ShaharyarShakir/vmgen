package cacheui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vmgen/internal/jobs"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

func TestPage(t *testing.T) {
	base := t.TempDir()
	os.MkdirAll(filepath.Join(base, ".images"), 0o755)
	os.WriteFile(filepath.Join(base, ".images", "a.iso"), make([]byte, 2048), 0o644)
	os.WriteFile(filepath.Join(base, ".images", "keep.qcow2"), make([]byte, 10), 0o644)
	old := time.Now().Add(-48 * time.Hour)
	for _, n := range []string{"a.iso", "keep.qcow2"} {
		os.Chtimes(filepath.Join(base, ".images", n), old, old)
	}
	os.WriteFile(filepath.Join(base, "vm.meta"), []byte("tag='keep'\n"), 0o644)
	a := &app.App{Base: base, Jobs: jobs.NewManager("x"), View: view.New("t")}
	mux := http.NewServeMux()
	Module{}.Mount(mux, a)

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/storage", nil))
	if b := w.Body.String(); !strings.Contains(b, "a.iso") || !strings.Contains(b, "needed by vm") {
		t.Fatal(b)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/storage/prune/bogus", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/storage/prune/images", nil))
	if _, err := os.Stat(filepath.Join(base, ".images", "a.iso")); err == nil {
		t.Fatal("unused image kept")
	}
	if _, err := os.Stat(filepath.Join(base, ".images", "keep.qcow2")); err != nil {
		t.Fatal("needed image removed")
	}
}
