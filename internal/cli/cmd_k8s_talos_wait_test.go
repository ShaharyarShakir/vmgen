package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWaitAPI(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer srv.Close()
	if err := waitAPI(strings.TrimPrefix(srv.URL, "https://"), 2*time.Second, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// nothing listening: gives up with the last error
	err := waitAPI("127.0.0.1:1", 150*time.Millisecond, 30*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Fatal(err)
	}
}
