package envs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These check the generated text and argument lists. They do not build an image or boot anything.

func TestContainerfileFromSpecs(t *testing.T) {
	base := t.TempDir()
	os.Mkdir(LayersDir(base), 0o755)
	os.WriteFile(filepath.Join(LayersDir(base), "mine.layer"), []byte("RUN echo mine\n"), 0o644)
	f, err := Containerfile(base, []string{"ethereum", "node", "apt:jq", "image:docker.io/library/golang:1.25=/usr/local/go", "mine"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RUN mise use -g foundry\n", "install-recommends jq\n",
		"COPY --from=docker.io/library/golang:1.25 /usr/local/go /usr/local/go\n", "RUN echo mine\n"} {
		if !strings.Contains(f, want) {
			t.Errorf("missing %q", want)
		}
	}
	if n := strings.Count(f, "mise use -g node@22"); n != 1 {
		t.Errorf("node added %d times", n)
	}
}

func TestContainerfileRefusesShellInSpecs(t *testing.T) {
	for _, bad := range []string{"apt:jq;rm", "apt:-y", "mise:a b", "mise:x$(id)", "mise:--help", "image:a=b", "image:a=/x y", "../x", "nope", "pip:x", "apt:jq\nRUN id"} {
		if _, err := Containerfile(t.TempDir(), []string{bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestPortsAreForwardedOnLoopbackOnly(t *testing.T) {
	e := &Env{Name: "a", Ports: []int{8545}, Memory: 512, CPUs: 1}
	args := qemuArgs("/b", e, "/k", "/s", "", 24, 80)
	if !slices.Contains(args, "user,id=n,hostfwd=tcp:127.0.0.1:8545-:8545") {
		t.Fatal(args)
	}
}

func TestStalePidIsNotRunning(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "a"}
	os.MkdirAll(e.dir(base), 0o755)
	os.WriteFile(filepath.Join(e.dir(base), "pid"), []byte("1"), 0o600)
	if e.Running(base) != 0 {
		t.Fatal("an unrelated process counts as running")
	}
}
