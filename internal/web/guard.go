package web

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"vmgen/internal/ai"
	"vmgen/internal/settings"
)

// guard is the security layer in front of every page. The server only listens on loopback, and on top of that:
//   - the Host header must be this server (blocks DNS rebinding),
//   - every request needs the session token (a cookie set from the ?token= URL, or an Authorization: Bearer header),
//   - every POST must come from this same origin (blocks other sites making your browser change things),
//   - responses carry headers that stop framing, sniffing and outside scripts.
type guard struct {
	port  int
	base  string // the VM home, where gateway keys live
	token string
	next  http.Handler
}

const cookieName = "vmgen_session"

// UIHost is the name the browser uses for the UI. Cookies are not separated by port, so a session cookie set
// for 127.0.0.1 would also be sent to every program listening there, including servers inside spaces that are
// forwarded to this computer. Browsers resolve *.localhost to loopback and keep its cookies to itself.
const UIHost = "vmgen.localhost"

// URL is the address of the UI on a port.
func URL(port int) string { return fmt.Sprintf("http://%s:%d/", UIHost, port) }

func (g *guard) onUIHost(r *http.Request) bool {
	return strings.ToLower(r.Host) == fmt.Sprintf("%s:%d", UIHost, g.port)
}

// isGateway says whether the request is for the AI gateway. The path must already be in its clean form:
// "/api/v1/ai/../machines" would look like a gateway path here but the mux would send it to the UI.
func isGateway(r *http.Request) bool {
	p := r.URL.Path
	return strings.HasPrefix(p, "/api/v1/ai/") && path.Clean(p) == strings.TrimSuffix(p, "/") && !strings.Contains(p, "//")
}

func (g *guard) same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (g *guard) hostOK(r *http.Request) bool {
	h := strings.ToLower(r.Host)
	if g.onUIHost(r) || h == fmt.Sprintf("127.0.0.1:%d", g.port) || h == fmt.Sprintf("localhost:%d", g.port) {
		return true
	}
	// The AI gateway is also reached from guest VMs (10.0.2.2, QEMU's address for the host) and containers.
	// Only those two exact names are accepted, and the caller still needs a gateway key.
	if isGateway(r) {
		if h == fmt.Sprintf("10.0.2.2:%d", g.port) || h == fmt.Sprintf("host.containers.internal:%d", g.port) || h == fmt.Sprintf("host.docker.internal:%d", g.port) {
			return true
		}
	}
	return false
}

func (g *guard) authed(r *http.Request) bool {
	if c, err := r.Cookie(cookieName); err == nil && g.onUIHost(r) && g.same(c.Value, g.token) {
		return true
	}
	a := r.Header.Get("Authorization")
	if strings.HasPrefix(a, "Bearer ") && g.same(a[7:], g.token) {
		return true
	}
	// Gateway paths (and only those) also accept a gateway key, made on the AI page for one tool, VM or container.
	if isGateway(r) {
		k := ""
		if strings.HasPrefix(a, "Bearer ") {
			k = strings.TrimSpace(a[7:])
		}
		if x := strings.TrimSpace(r.Header.Get("x-api-key")); x != "" {
			k = x
		}
		return ai.ValidKey(g.base, k)
	}
	return false
}

func (g *guard) originOK(r *http.Request) bool {
	// Gateway calls from tools, VMs and containers carry no browser headers; a page in a browser always does.
	if isGateway(r) && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == "" {
		return true
	}

	expectedLocal := fmt.Sprintf("http://127.0.0.1:%d", g.port)
	expectedHost := fmt.Sprintf("http://localhost:%d", g.port)

	expectedUI := fmt.Sprintf("http://%s:%d", UIHost, g.port)

	// 1. Check Origin header first if present.
	if o := r.Header.Get("Origin"); o != "" {
		return o == expectedUI || o == expectedLocal || o == expectedHost // "null" (sandboxed pages, some redirects) is refused too
	}

	// 2. Check Referer header if present.
	if ref := r.Header.Get("Referer"); ref != "" {
		if strings.HasPrefix(ref, expectedUI+"/") || ref == expectedUI || strings.HasPrefix(ref, expectedLocal+"/") || strings.HasPrefix(ref, expectedHost+"/") ||
			ref == expectedLocal || ref == expectedHost {
			return true
		}
	}

	// 3. Fetch Metadata, for browsers that send it without Origin or Referer.
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs == "same-origin" || sfs == "none" {
		return true
	}

	// A browser that sends none of these cannot be told apart from another site, so the request is refused.
	return false
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-src http://127.0.0.1:* http://localhost:*; connect-src 'self' ws://127.0.0.1:* ws://localhost:*; frame-ancestors 'none'")
	if !g.hostOK(r) {
		http.Error(w, "bad host", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && r.Method == http.MethodGet && r.URL.Query().Has("token") { // first visit: trade the URL token for a cookie
		if !g.same(r.URL.Query().Get("token"), g.token) {
			http.Error(w, "bad token", http.StatusForbidden)
			return
		}
		if !g.onUIHost(r) { // the cookie is only ever set for the UI's own name
			http.Redirect(w, r, URL(g.port)+"?token="+url.QueryEscape(g.token), http.StatusSeeOther)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: g.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 31536000})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if _, err := r.Cookie(cookieName); err == nil && !g.onUIHost(r) { // set by an older vmgen: drop it
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
	}
	if !g.authed(r) {
		http.Error(w, "Not signed in. Open the URL printed by 'vmgen serve' or 'vmgen service url' (it carries the token).", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !g.originOK(r) {
		http.Error(w, "bad origin", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/spaces") && settings.SpacesReadOnly() {
		http.Error(w, "The spaces page is monitoring-only. Use the CLI (vmgen space ...), or allow changes here: vmgen config web_spaces_readonly 0", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if isGateway(r) {
			r.Body = http.MaxBytesReader(w, r.Body, 32*1024*1024)
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, 250000)
		}
	}
	g.next.ServeHTTP(w, r)
}
