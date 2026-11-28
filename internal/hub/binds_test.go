package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/registry"
)

func home(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	os.MkdirAll(filepath.Join(h, "proj"), 0o755)
	os.MkdirAll(h+"2/other", 0o755) // a sibling that shares the prefix
	t.Cleanup(func() { os.RemoveAll(h + "2") })
	return h
}

func TestPlanBindsNormal(t *testing.T) {
	h := home(t)
	conf, mk, err := planBinds(h, CreateOpts{Binds: []string{h + "/proj:/workspace"}, HubBinds: []string{"/run/vmgen/a:/run/vmgen"}}, true,
		append(wholeHome(h), registry.Share{Tag: "vmgen-tools"}, registry.Share{Tag: "vmgen-cache"}, registry.Share{Tag: "other"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"Bind=/mnt/host\n", "Bind=/mnt/host/proj:/workspace\n", "Bind=/run/vmgen/a:/run/vmgen\n", "BindReadOnly=/opt/vmgen-tools\n", "Bind=/var/cache/vmgen\n"} {
		if !strings.Contains(conf, w) {
			t.Errorf("conf lacks %q:\n%s", w, conf)
		}
	}
	if !strings.Contains(mk, `mkdir -p "$M/mnt/host"`) || !strings.Contains(mk, `mkdir -p "$M"'/workspace'`) {
		t.Errorf("mkdirs: %s", mk)
	}
	if _, _, err := planBinds(h, CreateOpts{NoHost: true}, true, wholeHome(h)); err != nil {
		t.Fatal(err)
	}
}

func TestPlanBindsRefusesEscapes(t *testing.T) {
	h := home(t)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(h, "link"))
	bad := []string{
		h + "2/other:/w", // sibling with the same prefix
		h + "/../" + filepath.Base(outside) + ":/w", // dot-dot out of home
		h + "/proj/../../etc:/w",
		"/etc:/w",
		h + "/link:/w",            // symlink out of home
		h + "/proj:/w\nBind=/:/x", // newline: a second .nspawn line
		h + "/proj:/w\x00",
		h + "/proj:relative",
		h + "/nope:/w",
		h + "/proj",
	}
	for _, b := range bad {
		if _, _, err := planBinds(h, CreateOpts{Binds: []string{b}}, false, wholeHome(h)); err == nil {
			t.Errorf("accepted %q", b)
		}
	}
	for _, hb := range []string{"/a", "a:/b", "/a:b", "/a:/b\nBind=/:/x", "/a\n:/b"} {
		if _, _, err := planBinds(h, CreateOpts{HubBinds: []string{hb}}, false, wholeHome(h)); err == nil {
			t.Errorf("hub bind accepted %q", hb)
		}
	}
	if _, _, err := planBinds("", CreateOpts{}, false, wholeHome(h)); err == nil {
		t.Error("an unknown home must be an error")
	}
}

func TestPlanBindsHostileDestinationStaysInertInShell(t *testing.T) {
	h := home(t)
	evil := `/w"$(touch /tmp/vmgen-pwned-binds)'x y`
	conf, mk, err := planBinds(h, CreateOpts{Binds: []string{h + "/proj:" + evil}}, false, wholeHome(h))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conf, "Bind=/mnt/host/proj:") || strings.Count(conf, "\n") != 1 {
		t.Fatalf("conf: %q", conf)
	}
	// run the mkdir line against a temp M: the folder must be created literally, nothing executed
	m := t.TempDir()
	out, err := exec.Command("bash", "-c", "M="+m+"\n"+mk).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, e := os.Stat("/tmp/vmgen-pwned-binds"); e == nil {
		os.Remove("/tmp/vmgen-pwned-binds")
		t.Fatal("the destination ran a command")
	}
	if _, e := os.Stat(filepath.Join(m, evil)); e != nil {
		t.Fatalf("literal folder not created: %v", e)
	}
}

func TestPlanBindsColonsAreEscaped(t *testing.T) {
	h := home(t)
	os.MkdirAll(filepath.Join(h, "a:b"), 0o755)
	conf, _, err := planBinds(h, CreateOpts{Binds: []string{h + "/a:b:/in:side"}}, false, wholeHome(h))
	// "a" + ":" splits at the first colon: source is h/a (missing), so this is refused, not mis-parsed
	if err == nil {
		t.Fatalf("ambiguous bind accepted: %s", conf)
	}
}
