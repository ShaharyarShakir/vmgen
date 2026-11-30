package hub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/registry"
)

func wholeHome(h string) []registry.Share {
	return []registry.Share{{Tag: "host", HostPath: h, GuestPath: "/mnt/host", Mode: "raw"}}
}

// Fakes only: this does not prove that a real hub mounts the shares or that nspawn starts with them.
func TestProjectShares(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"code/app", "code/.secret", "work", ".ssh", ".vms", "other", "sp ace"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := func(s string) string { return filepath.Join(home, s) }
	if err := os.Symlink("/etc", p("code/escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p(".ssh"), p("keys")); err != nil {
		t.Fatal(err)
	}
	base := p(".vms")

	got, err := ProjectShares(home, base, []string{p("code"), p("work")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Tag != "host" || got[0].GuestPath != "/mnt/host/code" || got[1].Tag != "host2" {
		t.Fatalf("shares: %+v", got)
	}
	for _, bad := range []string{home, "/etc", p(".ssh"), p("keys"), p("code/.secret"), p("code/escape"), p(".vms"), p("sp ace"), p("code") + "/.."} {
		if _, err := ProjectShares(home, base, []string{bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := ProjectShares(home, base, []string{p("code"), p("code/app")}); err == nil {
		t.Error("overlapping folders were accepted")
	}

	// the same place in the hub as with a whole-home share, so existing spaces keep working
	for _, shares := range [][]registry.Share{got, wholeHome(home)} {
		if in, ok := HubPath(shares, p("code/app")); !ok || in != "/mnt/host/code/app" {
			t.Errorf("HubPath: %q %v", in, ok)
		}
	}
	for _, out := range []string{p("other"), p("codex"), p(".ssh"), home} {
		if _, ok := HubPath(got, out); ok {
			t.Errorf("%s must not be visible", out)
		}
	}

	conf, _, err := planBinds(home, CreateOpts{NoHost: true, Binds: []string{p("code/app") + ":/workspace"}}, true, got)
	if err != nil || !strings.Contains(conf, "Bind=/mnt/host/code/app:/workspace\n") || strings.Contains(conf, "Bind=/mnt/host\n") {
		t.Fatalf("conf %q err %v", conf, err)
	}
	for _, outside := range []string{p("other"), p("code/escape")} {
		if _, _, err := planBinds(home, CreateOpts{Binds: []string{outside + ":/workspace"}}, true, got); err == nil {
			t.Errorf("%s was bound", outside)
		}
	}
}
