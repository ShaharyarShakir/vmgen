package envs

// The only way out of a try machine: an HTTP proxy that lets listed sites through. QEMU cuts off the machine's
// network (restrict=on) and runs "vmgen _web NAME" here for each connection to webGuest, with the connection on
// stdin and stdout.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const webGuest = "10.0.2.100:3128"

// TrySites is what a try machine reaches without asking: Debian and the usual package registries.
// "*.x" is every name below x.
var TrySites = []string{
	"deb.debian.org", "security.debian.org",
	"github.com", "codeload.github.com", "*.githubusercontent.com",
	"registry.npmjs.org", "pypi.org", "files.pythonhosted.org",
	"crates.io", "index.crates.io", "static.crates.io", "static.rust-lang.org",
	"proxy.golang.org", "sum.golang.org",
	"rubygems.org", "index.rubygems.org",
	"repo.packagist.org",
	"repo.hex.pm", "builds.hex.pm",
	"api.nuget.org",
}

var siteRE = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// CheckSite says whether s names a site that can be allowed.
func CheckSite(s string) error {
	if len(s) > 253 || !siteRE.MatchString(s) {
		return fmt.Errorf("not a site name: %q (example.com, or *.example.com; no address, port or path)", s)
	}
	return nil
}

func siteAllowed(host string, sites []string) bool {
	if CheckSite(host) != nil || strings.HasPrefix(host, "*") {
		return false
	}
	return slices.ContainsFunc(sites, func(s string) bool {
		if below, ok := strings.CutPrefix(s, "*"); ok {
			return strings.HasSuffix(host, below)
		}
		return host == s
	})
}

var sharedNAT = net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)} // also Tailscale

// publicOnly refuses to connect to this computer or its networks, whatever a site's name resolves to.
func publicOnly(_, address string, _ syscall.RawConn) error {
	h, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(h)
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedNAT.Contains(ip) {
		return fmt.Errorf("%s is not a public address", h)
	}
	return nil
}

type webProxy struct {
	allowed func(host string) bool
	refused func(host string)
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
}

// serve answers one connection from inside: CONNECT for https, and plain http requests (Debian's mirrors).
func (p *webProxy) serve(r io.Reader, w io.Writer) error {
	br := bufio.NewReader(r)
	t := &http.Transport{DialContext: p.dial, DisableCompression: true}
	defer t.CloseIdleConnections()
	deny := func(status, why string) error {
		_, err := fmt.Fprintf(w, "HTTP/1.1 %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", status, len(why), why)
		return err
	}
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		connect := req.Method == http.MethodConnect
		host, port, err := net.SplitHostPort(req.Host)
		if err != nil {
			host, port = req.Host, "80"
		}
		host = strings.ToLower(host)
		want := "80"
		if connect {
			want = "443"
		}
		if port != want || !connect && req.URL.Scheme != "http" || !p.allowed(host) {
			p.refused(host)
			return deny("403 Forbidden", "vmgen: this site is not allowed (vmgen allow NAME --site HOST)\n")
		}
		if connect {
			up, err := p.dial(req.Context(), "tcp", net.JoinHostPort(host, port))
			if err != nil {
				return deny("502 Bad Gateway", err.Error()+"\n")
			}
			defer up.Close()
			if _, err := io.WriteString(w, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
				return err
			}
			go func() {
				_, _ = io.Copy(up, br)
				if c, ok := up.(interface{ CloseWrite() error }); ok {
					_ = c.CloseWrite()
				}
				_ = up.SetReadDeadline(time.Now().Add(30 * time.Second))
			}()
			_, err = io.Copy(w, up)
			return err
		}
		// the request goes to the name that was checked, not to whatever the first line said
		req.URL.Host, req.RequestURI = req.Host, ""
		req.Header.Del("Proxy-Connection")
		req.Header.Del("Proxy-Authorization")
		res, err := t.RoundTrip(req)
		if err != nil {
			return deny("502 Bad Gateway", err.Error()+"\n")
		}
		err = res.Write(w)
		res.Body.Close()
		if err != nil || res.Close || req.Close {
			return err
		}
	}
}

// webSlots limits how many connections one machine has at a time: each is a process here.
const webSlots = 64

func (e *Env) refusedFile(base string) string { return filepath.Join(e.dir(base), "refused") }

// Refused is the sites a try machine asked for and did not get.
func (e *Env) Refused(base string) []string {
	b, _ := os.ReadFile(e.refusedFile(base))
	return strings.Fields(string(b))
}

func (e *Env) noteRefused(base, host string) {
	if CheckSite(host) != nil {
		return // an address or nonsense: nothing that could be allowed
	}
	have := e.Refused(base)
	if len(have) >= 100 || slices.Contains(have, host) {
		return
	}
	f, err := os.OpenFile(e.refusedFile(base), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, host)
}

// Web serves one connection of a try machine (vmgen _web NAME, run by QEMU).
func Web(base string, e *Env, r io.Reader, w io.Writer) error {
	var slot *os.File
	for i := 0; i < webSlots && slot == nil; i++ {
		if f, free := lockFile(filepath.Join(e.runDir(), fmt.Sprintf("web%d.lock", i))); free {
			slot = f
		}
	}
	if slot == nil {
		_, err := io.WriteString(w, "HTTP/1.1 503 Too Many Connections\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return err
	}
	defer slot.Close()
	p := &webProxy{
		// read each time, so "vmgen allow NAME --site" works at once
		allowed: func(host string) bool {
			now, err := Load(base, e.Name)
			return err == nil && siteAllowed(host, append(slices.Clone(TrySites), now.Sites...))
		},
		refused: func(host string) { e.noteRefused(base, host) },
		dial:    (&net.Dialer{Timeout: 15 * time.Second, Control: publicOnly}).DialContext,
	}
	return p.serve(r, w)
}
