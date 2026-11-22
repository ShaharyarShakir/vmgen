package space

import (
	"strings"
	"testing"

	"vmgen/internal/registry"
)

func TestMuxArgs(t *testing.T) {
	m := &registry.Meta{Name: "hub", Port: "2610", VMUser: "dev"}
	old := ensureMasterFunc
	defer func() { ensureMasterFunc = old }()

	calls := 0
	ensureMasterFunc = func(*registry.Meta, string) bool { calls++; return true }
	muxChecked.Delete(controlPath(m.Port))
	a := strings.Join(muxArgs(m), " ")
	if !strings.Contains(a, "ControlPath="+controlPath("2610")) || !strings.Contains(a, "ControlMaster=no") {
		t.Fatalf("%s", a)
	}
	muxArgs(m)
	muxArgs(m)
	if calls != 1 {
		t.Fatalf("the master was checked %d times; it must be cached for a while", calls)
	}

	// no master available: plain connections, no options that point at a dead socket
	muxChecked.Delete(controlPath(m.Port))
	ensureMasterFunc = func(*registry.Meta, string) bool { return false }
	if muxArgs(m) != nil {
		t.Fatal("options given although there is no master")
	}

	t.Setenv("VMGEN_NO_MUX", "1")
	ensureMasterFunc = func(*registry.Meta, string) bool { t.Fatal("master started although VMGEN_NO_MUX is set"); return true }
	if muxArgs(m) != nil {
		t.Fatal("VMGEN_NO_MUX ignored")
	}
}

func TestControlPathFitsAUnixSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if p := controlPath("65535"); len(p) > 100 {
		t.Fatalf("%d bytes: %s", len(p), p)
	}
	t.Setenv("XDG_RUNTIME_DIR", "/does/not/exist")
	if p := controlPath("1"); strings.Contains(p, "/does/not/exist") {
		t.Fatal("a missing runtime dir must fall back to the temp dir")
	}
}
