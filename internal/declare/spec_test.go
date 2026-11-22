package declare

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, toml string) (*Doc, []string) {
	t.Helper()
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "proj"), 0o755)
	p := filepath.Join(d, "vmgen.toml")
	if err := os.WriteFile(p, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return LoadDoc(p)
}

func TestGoodSpecLoads(t *testing.T) {
	doc, errs := load(t, `
[space.web]
folder = "proj"
tools = ["node", "c/cpp"]
packages = ["git", "libstdc++"]
extensions = ["golang.go"]
services = ["postgres"]
ports = ["3000"]
[container.db]
image = "docker.io/library/postgres:17"
[machine.m1]
distro = "debian:12"
user = "dev"
[mvm.tiny]
image = "alpine"
ram = "512M"
disk = "2G"
`)
	if len(errs) != 0 {
		t.Fatalf("%v", errs)
	}
	if _, ok := doc.Space["web"]; !ok || doc.Container["db"].Image == "" || doc.MVM["tiny"].RAM != "512M" {
		t.Fatalf("%+v", doc)
	}
}

// A declare file can come from a repository you cloned, so every value is checked before it is turned into a command.
func TestHostileSpecValuesAreRejected(t *testing.T) {
	cases := map[string]string{
		"space tool":       "[space.a]\nfolder='proj'\ntools=[\"node;id\"]",
		"space package":    "[space.a]\nfolder='proj'\npackages=[\"--allow-unauthenticated\"]",
		"space package 2":  "[space.a]\nfolder='proj'\npackages=[\"$(id)\"]",
		"space extension":  "[space.a]\nfolder='proj'\nextensions=[\"--x.y\"]",
		"space service":    "[space.a]\nfolder='proj'\nservices=[\"pg; rm\"]",
		"space port":       "[space.a]\nfolder='proj'\nports=[\"80;id\"]",
		"space port big":   "[space.a]\nfolder='proj'\nports=[\"99999\"]",
		"space name":       "[space.\"A b\"]\nfolder='proj'",
		"container image":  "[container.c]\nimage = \"-v/:/host busybox\"",
		"container image2": "[container.c]\nimage = \"busybox;id\"",
		"box image":        "[box.b]\nimage = \"--privileged\"",
		"box package":      "[box.b]\npackages = [\"-y\"]",
		"machine user":     "[machine.m]\nuser = \"root;id\"",
		"machine distro":   "[machine.m]\ndistro = \"debian:12'; id; '\"",
		"machine hub":      "[machine.m]\nhub = \"../x\"",
		"machine package":  "[machine.m]\npackages = [\"a b;c\"]",
		"machine name":     "[machine.\"M;x\"]\ndistro = \"debian:12\"",
		"mvm ram":          "[mvm.v]\nram = \"1G;id\"",
		"mvm disk":         "[mvm.v]\ndisk = \"two\"",
		"mvm image":        "[mvm.v]\nimage = \"-x\"",
	}
	for name, toml := range cases {
		if _, errs := load(t, toml); len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestUnknownTopLevelKeyAndBadFile(t *testing.T) {
	if _, errs := load(t, "[evil]\nx=1"); len(errs) == 0 || !strings.Contains(errs[0], "unknown top-level key") {
		t.Fatalf("%v", errs)
	}
	if _, errs := LoadDoc(filepath.Join(t.TempDir(), "nope.toml")); len(errs) == 0 {
		t.Fatal("missing file")
	}
	if _, errs := LoadDoc("x.yaml"); len(errs) == 0 {
		t.Fatal("unsupported type")
	}
}
