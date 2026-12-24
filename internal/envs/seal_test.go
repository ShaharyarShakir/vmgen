package envs

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These use fakes and text. That passt, virtiofsd and ssh do what they are told is checked by `vmgen doctor`.

func TestPasstArgsLeaveNoWayToLocalhost(t *testing.T) {
	a := strings.Join(passtArgs("/run/x/net.sock", 40022, []int{3000}, false), " ")
	for _, w := range []string{"--no-map-gw", "--map-host-loopback none", "--map-guest-addr none", "--ipv4-only",
		"127.0.0.1/40022:22", "127.0.0.1/3000", "--udp-ports none"} {
		if !strings.Contains(a, w) {
			t.Errorf("missing %s in %s", w, a)
		}
	}
}

func TestNetworkInNamespace(t *testing.T) {
	in := strings.Join(passtArgs("/run/x/net.sock", 40022, []int{3000}, true), " ")
	for _, w := range []string{"--foreground", "--tcp-ports 40022:22", "--tcp-ports 3000", "--map-guest-addr none"} {
		if !strings.Contains(in, w) {
			t.Errorf("missing %s in %s", w, in)
		}
	}
	if strings.Contains(in, "127.0.0.1/") {
		t.Errorf("inside the namespace passt must not bind loopback only: %s", in)
	}
	out := strings.Join(pastaArgs(40022, []int{3000}), " ")
	for _, w := range []string{"--tcp-ports 127.0.0.1/40022", "--tcp-ports 127.0.0.1/3000", "--tcp-ns none", "--udp-ns none", "--no-map-gw"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %s in %s", w, out)
		}
	}
}

func TestNetRules(t *testing.T) {
	r := netRules([]string{"192.168.1.10", "172.17.0.1"}, "192.168.1.1", []int{40022, 3000})
	for _, w := range []string{"ip daddr { 192.168.1.10, 172.17.0.1 } drop", "ip daddr 192.168.1.1 udp dport 53 accept", "ip daddr 192.168.1.1 tcp dport 53 accept", "tcp dport { 40022, 3000 } accept", "ct state established,related accept"} {
		if !strings.Contains(r, w) {
			t.Errorf("missing %s in %s", w, r)
		}
	}
	if strings.Index(r, "accept") > strings.Index(r, "drop") {
		t.Errorf("the name server must be allowed before the drop: %s", r)
	}
	if r := netRules(nil, "", nil); strings.Contains(r, "drop") || strings.Contains(r, "accept\n  ip") {
		t.Errorf("no addresses and no name server: nothing to write: %s", r)
	}
}

func TestNameServerOnLoopback(t *testing.T) {
	if addr, pasta, passt := nameServerInside("192.168.1.1"); addr != "192.168.1.1" || pasta != nil || passt != nil {
		t.Error("a name server elsewhere is asked directly:", addr, pasta, passt)
	}
	if addr, pasta, _ := nameServerInside(""); addr != "" || pasta != nil {
		t.Error("no name server:", addr, pasta)
	}
	addr, pasta, passt := nameServerInside("127.0.0.53")
	if addr != nsNameServer || strings.Join(pasta, " ") != "--dns-forward "+nsNameServer+" --dns-host 127.0.0.53" ||
		strings.Join(passt, " ") != "--dns-host "+nsNameServer {
		t.Error(addr, pasta, passt)
	}
}

func TestNamespaceHint(t *testing.T) {
	const said, apparmor = "Failed to sandbox process, exiting", "kernel.apparmor_restrict_unprivileged_userns=1"
	if h := namespaceHint(said, "") + namespaceHint("Failed to bind UNIX domain socket: Permission denied", apparmor); h != "" {
		t.Error("another reason:", h)
	}
	if h := namespaceHint(said, apparmor); !strings.Contains(h, "sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0\n") {
		t.Error(h)
	}
	if h := namespaceHint(said, "user.max_user_namespaces=0"); !strings.Contains(h, "user.max_user_namespaces=0") || strings.Contains(h, "sudo") {
		t.Error(h)
	}
}

func TestFileSandbox(t *testing.T) {
	for _, c := range []struct{ name, value, mode string }{
		{"", "", "namespace"},
		{"kernel/apparmor_restrict_unprivileged_userns", "1", "none"},
		{"kernel/apparmor_restrict_unprivileged_userns", "0", "namespace"},
		{"kernel/unprivileged_userns_clone", "0", "none"},
		{"user/max_user_namespaces", "0", "none"},
		{"user/max_user_namespaces", "30000", "namespace"},
	} {
		mode, why := fileSandboxFrom(func(p string) string {
			if p == c.name {
				return c.value
			}
			return ""
		})
		if mode != c.mode || (why == "") != (mode == "namespace") {
			t.Errorf("%s=%s: %s %q", c.name, c.value, mode, why)
		}
	}
}

func TestSealGuestFilesMovesAnOldMachine(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "web"}
	if err := os.MkdirAll(e.guestDir(base), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `CARGO_HOME="/var/cache/vmgen/cargo"` + "\n" + `PNPM_HOME="/var/cache/vmgen/pnpm"` + "\n" +
		`PATH="/var/cache/vmgen/cargo/bin:/var/cache/vmgen/pnpm:/opt/vmgen-tools/x/bin:/usr/bin"` + "\n"
	for _, n := range []string{"environment", "profile.sh"} {
		os.WriteFile(filepath.Join(e.guestDir(base), n), []byte(old), 0o644)
	}
	var first string
	for range 2 { // the second time changes nothing
		if err := e.sealGuestFiles(base); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(e.guestDir(base), "environment"))
		p, _ := os.ReadFile(filepath.Join(e.guestDir(base), "profile.sh"))
		if strings.Contains(string(b), "/var/cache/vmgen") || !strings.Contains(string(b), `/.cargo/bin:/home/`) {
			t.Fatalf("environment:\n%s", b)
		}
		if strings.Count(string(p), homeLinks) != 1 || strings.Count(string(p), waitShares) != 1 {
			t.Fatalf("profile:\n%s", p)
		}
		if first != "" && first != string(p) {
			t.Fatal("changed again")
		}
		first = string(p)
	}
}

// homeLinks runs for real here, with a folder in place of the shared cache.
func TestHomeLinks(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	home, cache := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(homeLinks, "/var/cache/vmgen", cache)
	run := func() {
		c := exec.Command(bash, "-euc", script)
		c.Env = append(os.Environ(), "HOME="+home)
		if b, err := c.CombinedOutput(); err != nil || len(b) > 0 {
			t.Fatalf("%v %s", err, b)
		}
	}
	os.MkdirAll(filepath.Join(home, ".cargo/git"), 0o755) // a folder of yours stays
	run()
	run()
	if l, _ := os.Readlink(filepath.Join(home, ".cargo/registry")); l != cache+"/cargo/registry" {
		t.Fatal("registry is not shared:", l)
	}
	if l, _ := os.Readlink(filepath.Join(home, ".local/share/pnpm/store")); l != cache+"/pnpm/store" {
		t.Fatal("pnpm store is not shared:", l)
	}
	if _, err := os.Readlink(filepath.Join(home, ".cargo/git")); err == nil {
		t.Fatal("replaced a folder that was there")
	}
	if _, err := os.Lstat(filepath.Join(cache, "cargo/registry/registry")); err == nil {
		t.Fatal("a link inside the shared folder")
	}
}

func TestAllow(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	base := t.TempDir()
	e := saved(t, base, &Env{Name: "web", Ports: []int{3000}})
	if err := Allow(base, e, []int{6379, 5432, 5432}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := Allow(base, e, nil, []int{6379}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, _ := Load(base, "web"); got == nil || !slices.Equal(got.Allow, []int{5432}) {
		t.Fatalf("saved %+v", got)
	}
	for _, bad := range [][2][]int{{{22}, nil}, {{70000}, nil}, {{3000}, nil}, {nil, {8080}}} {
		if Allow(base, e, bad[0], bad[1], io.Discard) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestOpener(t *testing.T) {
	var did []string
	busy, said := true, 0
	o := &opener{say: func(error) { said++ }, do: func(op string, p int) error {
		if p == 6379 && busy {
			return errors.New("in use inside")
		}
		did = append(did, op)
		return nil
	}}
	o.update([]int{5432, 6379})
	o.update([]int{5432, 6379})
	if !slices.Equal(o.open, []int{5432}) || said != 1 {
		t.Fatal(o.open, said)
	}
	busy = false
	if !o.update([]int{6379}) || !slices.Equal(o.open, []int{6379}) || strings.Join(did, " ") != "forward cancel forward" {
		t.Fatal(o.open, did)
	}
}

func TestNameServers(t *testing.T) {
	if s := nameServer("search x\nnameserver fd7a::53\nnameserver 192.168.1.1\nnameserver 8.8.8.8"); s != "192.168.1.1" {
		t.Fatal(s)
	}
	if s := nameServer("nameserver $(reboot)"); s != "" {
		t.Fatal(s)
	}
	for _, c := range [][3]string{
		{"192.168.1.1", "192.168.1.1", "10.0.2.3"}, {"127.0.0.53", "127.0.0.53", "10.0.2.3"},
		{"192.168.1.1", "10.8.0.1", "10.8.0.1"}, {"", "10.8.0.1", "10.8.0.1"},
		{"192.168.1.1", "", ""}, {"192.168.1.1", "127.0.0.53", ""},
	} {
		if got := guestNameServer(c[0], c[1]); got != c[2] {
			t.Errorf("%v: %q", c, got)
		}
	}
}

func TestLayeredServerKeepsSharedCacheReadOnly(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "x"}
	c, err := e.layeredServer(base, []string{"--socket-path=/r/cache.sock", "--shared-dir=" + filepath.Join(base, ".cache"), "--sandbox", "namespace"})
	if err != nil {
		t.Fatal(err)
	}
	a := strings.Join(c.Args, " ")
	upper, _, merged := e.cacheLayer(base)
	for _, w := range []string{"--user", "--map-root-user", "--mount", "lowerdir=$1,upperdir=$2,workdir=$3",
		filepath.Join(base, ".cache") + " " + upper, "--shared-dir=" + merged, "--sandbox namespace"} {
		if !strings.Contains(a, w) {
			t.Errorf("missing %q in %s", w, a)
		}
	}
	if strings.Contains(a, "--shared-dir="+filepath.Join(base, ".cache")) {
		t.Errorf("the server must serve the layered folder, not the shared one: %s", a)
	}
}
