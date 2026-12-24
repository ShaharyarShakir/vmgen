package envs

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSites(t *testing.T) {
	for _, bad := range []string{"", "localhost", "10.0.0.1", "a.com:80", "a.com/x", "*", "*.com", "A.com", "a b.com", "-a.com"} {
		if CheckSite(bad) == nil {
			t.Error("accepted", bad)
		}
	}
	for _, s := range TrySites {
		if err := CheckSite(s); err != nil {
			t.Error(err)
		}
	}
	// one of each language's registry; that they are the right ones was seen on real machines only
	for _, s := range []string{"registry.npmjs.org", "rubygems.org", "repo.packagist.org", "repo.hex.pm", "api.nuget.org"} {
		if !siteAllowed(s, TrySites) {
			t.Error("not reachable:", s)
		}
	}
	list := []string{"github.com", "*.githubusercontent.com"}
	for host, want := range map[string]bool{
		"github.com": true, "raw.githubusercontent.com": true, "githubusercontent.com": false,
		"evil-github.com": false, "github.com.evil.com": false, "*.githubusercontent.com": false, "127.0.0.1": false,
	} {
		if siteAllowed(host, list) != want {
			t.Error(host, "want", want)
		}
	}
}

func TestPublicOnly(t *testing.T) {
	for _, a := range []string{"127.0.0.1:443", "10.0.0.5:443", "192.168.1.1:80", "172.16.0.1:443", "169.254.1.1:80",
		"100.100.1.1:443", "0.0.0.0:80", "[::1]:443", "[fd00::1]:443", "[::ffff:127.0.0.1]:443"} {
		if publicOnly("tcp", a, nil) == nil {
			t.Error("connects to", a)
		}
	}
	if err := publicOnly("tcp", "140.82.121.4:443", nil); err != nil {
		t.Error(err)
	}
}

func TestWebProxy(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "from "+r.Host+r.URL.Path) }))
	defer site.Close()
	var dialed, refused []string
	p := &webProxy{
		allowed: func(h string) bool { return h == "ok.example.com" },
		refused: func(h string) { refused = append(refused, h) },
		dial: func(ctx context.Context, n, a string) (net.Conn, error) {
			dialed = append(dialed, a)
			return (&net.Dialer{}).DialContext(ctx, n, site.Listener.Addr().String())
		},
	}
	ask := func(req string) string {
		var out bytes.Buffer
		if err := p.serve(strings.NewReader(req), &out); err != nil {
			t.Log(err)
		}
		return out.String()
	}
	// two requests on one connection; the second asks for another site and is not sent
	got := ask("GET http://ok.example.com/a HTTP/1.1\r\nHost: ok.example.com\r\n\r\n" +
		"GET http://no.example.com/b HTTP/1.1\r\nHost: no.example.com\r\n\r\n")
	if !strings.Contains(got, "from ok.example.com/a") || !strings.Contains(got, "403 Forbidden") {
		t.Fatal(got)
	}
	// a Host header does not move the request elsewhere
	if got := ask("GET http://ok.example.com/c HTTP/1.1\r\nHost: no.example.com\r\nConnection: close\r\n\r\n"); !strings.Contains(got, "from ok.example.com/c") {
		t.Fatal(got)
	}
	for _, no := range []string{"CONNECT no.example.com:443", "CONNECT ok.example.com:22", "GET http://ok.example.com:8080/", "GET /x"} {
		if got := ask(no + " HTTP/1.1\r\nHost: ok.example.com:1\r\n\r\n"); !strings.Contains(got, "403") {
			t.Error(no, got)
		}
	}
	if got := ask("CONNECT ok.example.com:443 HTTP/1.1\r\n\r\nGET /t HTTP/1.1\r\nHost: tunnel\r\nConnection: close\r\n\r\n"); !strings.Contains(got, "200 Connection established") || !strings.Contains(got, "from tunnel/t") {
		t.Fatal(got)
	}
	if !slices.Equal(dialed, []string{"ok.example.com:80", "ok.example.com:80", "ok.example.com:443"}) || !slices.Contains(refused, "no.example.com") {
		t.Fatal(dialed, refused)
	}
}

func TestTryGetsNothingOfYours(t *testing.T) {
	ok := func() *Env { return &Env{Name: "t", Try: true} }
	if err := ok().checkTry(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []func(*Env){
		func(e *Env) { e.Git = true }, func(e *Env) { e.Allow = []int{5432} }, func(e *Env) { e.Ports = []int{3000} },
		func(e *Env) { e.Services = []string{"redis"} }, func(e *Env) { e.Packages = []string{"waypipe"} },
		func(e *Env) { e.Packages = []string{"pulseaudio"} }, func(e *Env) { e.Sets = []string{"gpu"} },
		func(e *Env) { e.Sites = []string{"10.0.0.1"} },
	} {
		e := ok()
		c(e)
		if e.checkTry() == nil {
			t.Errorf("accepted %+v", e)
		}
	}
	e := &Env{Name: "t", Try: true, Folder: "/home/u/vmgen-try/t", Packages: []string{"waypipe", "pulseaudio"}}
	if e.GUI() || e.Mic() {
		t.Error("a try machine with windows or the microphone")
	}
	shares := e.shares("/b")
	for _, s := range shares {
		if s.tag == "project" || !s.readonly && s.dir != "/b/envs/t/cache" {
			t.Errorf("shares %+v", s)
		}
	}
	n := tryNetArgs("/opt/a, b/vmgen", "t", 2222)
	if !strings.Contains(n, "restrict=on") || !strings.Contains(n, "-cmd:'/opt/a,, b/vmgen' _web t") {
		t.Error(n)
	}
}

func TestTarLeavesSecretsAndLinksAlone(t *testing.T) {
	d, outside := t.TempDir(), filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("SECRET"), 0o600)
	for _, f := range []string{"a.txt", ".env", ".env.local", ".env.example", "node_modules/x"} {
		os.MkdirAll(filepath.Dir(filepath.Join(d, f)), 0o755)
		os.WriteFile(filepath.Join(d, f), []byte("x"), 0o644)
	}
	os.Symlink(outside, filepath.Join(d, "link"))
	var b bytes.Buffer
	skipped, err := tarFolder(&b, d)
	if err != nil || len(skipped) != 3 {
		t.Fatal(skipped, err)
	}
	if strings.Contains(b.String(), "SECRET") {
		t.Fatal("followed a link")
	}
	var names []string
	for r := tar.NewReader(&b); ; {
		h, err := r.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	if !slices.Equal(names, []string{".env.example", "a.txt", "link"}) {
		t.Fatal(names)
	}
}

func TestUntarTakesOnlyPlainProjectFiles(t *testing.T) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	add := func(name string, typ byte, link string) {
		h := &tar.Header{Name: name, Typeflag: typ, Linkname: link, Mode: 0o777}
		if typ == tar.TypeReg {
			h.Size = 1
		}
		w.WriteHeader(h)
		if typ == tar.TypeReg {
			w.Write([]byte("x"))
		}
	}
	add("./go.mod", tar.TypeReg, "")
	add("web/package.json", tar.TypeReg, "")
	add("src/App.csproj", tar.TypeReg, "")
	add("../Cargo.toml", tar.TypeReg, "")
	add("/go.mod", tar.TypeReg, "")
	add("evil.sh", tar.TypeReg, "")
	add("pyproject.toml", tar.TypeSymlink, "/etc/passwd")
	w.Close()
	d := t.TempDir()
	if err := untar(&b, d); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.Walk(d, func(p string, i os.FileInfo, err error) error {
		if !i.IsDir() {
			r, _ := filepath.Rel(d, p)
			got = append(got, r)
		}
		return nil
	})
	if !slices.Equal(got, []string{"go.mod", "src/App.csproj", "web/package.json"}) {
		t.Fatal(got)
	}
}
