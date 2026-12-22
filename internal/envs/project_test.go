package envs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vmgen/internal/toolchain"
)

// These use files and text only. That mise, Podman and systemd inside do as told was checked on real machines.

func projectIn(t *testing.T, text string) (string, *Project, error) {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, ProjectFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := ReadProject(d)
	return d, p, err
}

func TestReadProject(t *testing.T) {
	_, p, err := projectIn(t, `
with: [node, zig@0.13]
apt: jq
services: [postgres]
ports: [3000]
memory: 4096
idle: 0
env: {PORT: 3000, DATABASE_URL: "postgres://postgres:dev@localhost:5432/app"}
setup:
  - npm ci
  - |
    echo one
    echo "two: $HOME"
start: npm run dev
extensions: [dbaeumer.vscode-eslint]
`)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Apt, words{"jq"}) || p.Env["PORT"] != "3000" || len(p.Setup) != 2 || *p.Idle != 0 || p.Start[0] != "npm run dev" {
		t.Fatalf("%+v", p)
	}
	for _, empty := range []string{"", "# nothing yet\n"} {
		if _, p, err := projectIn(t, empty); err != nil || p == nil {
			t.Errorf("%q: %v %v", empty, p, err)
		}
	}
	if p, err := ReadProject(t.TempDir()); p != nil || err != nil {
		t.Error("no file:", p, err)
	}
	for bad, want := range map[string]string{
		"wiht: node":                   "wiht is not a setting",
		"memory: lots":                 "line 1",
		"env: {PATH: /x}":              "cannot be set",
		"env: {A: '$(id)'}":            "does not pass on",
		"allow: [22]":                  "1024",
		"ports: [3000]\nallow: [3000]": "opposite",
		"extensions: ['x --force']":    "not a VS Code extension",
		"setup: ['']":                  "empty command",
		"with: \"\\e[31m\"\nx: 1":      "not a setting",
	} {
		_, _, err := projectIn(t, bad)
		if err == nil || !strings.Contains(err.Error(), want) || strings.ContainsRune(err.Error(), 27) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// A program inside can replace the files with links to files of this computer.
func TestProjectFilesAreNotFollowedOrWrittenThrough(t *testing.T) {
	d := t.TempDir()
	secret := filepath.Join(t.TempDir(), "id_ed25519")
	os.WriteFile(secret, []byte("PRIVATE"), 0o600)
	for _, n := range []string{ProjectFile, LockFile} {
		if err := os.Symlink(secret, filepath.Join(d, n)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadProject(d); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal("read through a link:", err)
	}
	if _, err := readLock(d); err == nil {
		t.Fatal("lock read through a link")
	}
	if err := writeProject(d, LockFile, "", &Lock{Version: 1}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(secret); string(b) != "PRIVATE" {
		t.Fatal("wrote through a link")
	}
	if _, err := readLock(d); err != nil {
		t.Fatal(err)
	}
}

func TestAsks(t *testing.T) {
	p := &Project{With: words{"node, gpu", "mic", "solana", "npm:evil", "zig@path:/x"}, Allow: []int{5432}}
	asks, err := p.Asks(nil)
	if err != nil || len(asks) != 6 {
		t.Fatalf("%v %q", err, asks)
	}
	have := &Env{Name: "web"}
	if err := p.onto(have); err != nil {
		t.Fatal(err)
	}
	if asks, _ = p.Asks(have); len(asks) != 0 {
		t.Fatalf("asked again: %q", asks)
	}
	if asks, _ = (&Project{With: words{"node", "rust", "python", "zig@0.13"}, Apt: words{"jq"}, Ports: []int{3000}}).Asks(nil); len(asks) != 0 {
		t.Fatalf("asked for nothing special: %q", asks)
	}
	// the packages alone give the same as the presets
	if asks, _ = (&Project{Apt: words{"waypipe", "pulseaudio"}}).Asks(nil); len(asks) != 2 {
		t.Fatalf("by package: %q", asks)
	}
}

func TestProjectAndMachineAreTheSame(t *testing.T) {
	for _, e := range []*Env{
		{Sets: []string{"node", "gui", "zig@0.13"}, Services: []string{"redis"}},
		{Sets: []string{"gpu", "rust"}},
		{Sets: []string{"node"}, Tools: []string{"node@22"}}, // pnpm was taken out
	} {
		tools := e.Tools
		with, _ := expand(e.Sets)
		e.Tools, e.Packages = with.Tools, union(with.Packages, []string{"jq"})
		if tools != nil {
			e.Tools = tools
		}
		e.needs()
		e.Memory, e.CPUs, e.Setup = 2048, 2, []string{"make"}
		back := &Env{}
		if err := projectOf(e).onto(back); err != nil {
			t.Fatal(err)
		}
		back.needs()
		same := func(a, b []string) bool {
			return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
		}
		if !same(e.Tools, back.Tools) || !same(e.Packages, back.Packages) || !same(e.Services, back.Services) ||
			e.GPU() != back.GPU() || !slices.Equal(e.Setup, back.Setup) {
			t.Errorf("%v\nmachine %v %v\nback    %v %v", e.Sets, e.Tools, e.Packages, back.Tools, back.Packages)
		}
	}
}

func TestLock(t *testing.T) {
	sum := "sha256:" + strings.Repeat("a", 64)
	image := Services["redis"].Image + "@" + sum
	e := &Env{Tools: []string{"node@22", "pnpm@latest"}, Services: []string{"redis"},
		Pins: map[string]string{"node@22": "22.24.0", "pnpm@latest": "12.1.0"}, Images: map[string]string{"redis": image}}
	d := t.TempDir()
	if err := writeProject(d, LockFile, lockHead, lockOf(e, map[string]string{"node@22.24.0": sum})); err != nil {
		t.Fatal(err)
	}
	l, err := readLock(d)
	if err != nil {
		t.Fatal(err)
	}
	other := &Env{Tools: []string{"node@22", "pnpm@latest", "go@latest"}, Services: []string{"redis"}}
	l.onto(other)
	if other.Pins["node@22"] != "22.24.0" || other.Pins["go@latest"] != "" || other.Images["redis"] != image {
		t.Fatalf("%+v", other)
	}
	if err := l.verify(other, map[string]string{"node@22.24.0": sum}); err != nil {
		t.Fatal(err)
	}
	if l.verify(other, map[string]string{"node@22.24.0": "sha256:" + strings.Repeat("b", 64)}) == nil {
		t.Fatal("a changed download passed")
	}
	fresh := lockOf(e, nil)
	fresh.keepSums(l)
	if fresh.Tools["node@22"].Checksums[platform] != sum {
		t.Fatal("lost a checksum")
	}
	for _, bad := range []string{
		"version: 2\n", "version: 1\ntools: {node@22: {version: 'path:/x'}}\n", "version: 1\ntools: {node@22: {version: 1.0, url: 'http://x'}}\n",
		"version: 1\nservices: {redis: 'evil/redis:1'}\n", "version: 1\n<<<<<<< HEAD\n",
	} {
		os.WriteFile(filepath.Join(d, LockFile), []byte(bad), 0o644)
		if _, err := readLock(d); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFileChanged(t *testing.T) {
	d, _, _ := projectIn(t, "with: node\n")
	e := &Env{Folder: d}
	if !e.FileChanged() {
		t.Fatal("a new file")
	}
	e.FileSum = projectSum(d)
	if e.FileChanged() {
		t.Fatal("the same file")
	}
	os.WriteFile(filepath.Join(d, LockFile), []byte("version: 1\n"), 0o644)
	if !e.FileChanged() {
		t.Fatal("a new lock")
	}
	if (&Env{Folder: t.TempDir()}).FileChanged() {
		t.Fatal("no file")
	}
}

func TestMiseReading(t *testing.T) {
	now, err := currentVersions(`{"node":[{"version":"22.24.0","active":true},{"version":"20.1.0","active":false}],
		"rust":[{"version":"stable","active":true}],"github:a/b":[{"version":"4.4.2","active":true}]}`)
	if err != nil || now["node"] != "22.24.0" || now["rust"] != "" || now["github:a/b"] != "4.4.2" {
		t.Fatal(now, err)
	}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	sums := miseLockSums("[[tools.go]]\nversion = \"1.27.5\"\n[tools.go.\"platforms.macos-arm64\"]\nchecksum = \"sha256:" + b +
		"\"\n[tools.go.\"platforms.linux-x64\"]\nchecksum = \"sha256:" + a + "\"\n[[tools.\"github:a/b\"]]\nversion = \"4.4.2\"\n" +
		"[tools.\"github:a/b\".\"platforms.linux-x64\"]\nchecksum = \"sha256:" + b + "\"\n[[tools.rust]]\nversion = \"1.100.1\"\n")
	if len(sums) != 2 || sums["go@1.27.5"] != "sha256:"+a || sums["github:a/b@4.4.2"] != "sha256:"+b {
		t.Fatal(sums)
	}
	pins := map[string]string{"node@22": "22.24.0"}
	if got := miseSpecs([]string{"node@22", "rust@stable", "uv@latest"}, pins); !slices.Equal(got, []string{"node@22.24.0", "rust@latest", "uv@latest"}) {
		t.Fatal(got)
	}
	if all, _ := expand([]string{"node", "node@24"}); !slices.Equal(all.Tools, []string{"pnpm@latest", "node@24"}) {
		t.Fatal(all.Tools)
	}
}

func TestToolsGone(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "web"}
	os.MkdirAll(e.guestDir(base), 0o755)
	os.WriteFile(filepath.Join(e.guestDir(base), "environment"), []byte(`PATH="/home/me/.cargo/bin:`+ToolsMount+`/installs/node/22.24.0/bin:/usr/bin"`+"\n"), 0o644)
	if !e.toolsGone(base) {
		t.Fatal("did not notice")
	}
	os.MkdirAll(filepath.Join(toolchain.ToolsDir(base), "installs/node/22.24.0/bin"), 0o755)
	if e.toolsGone(base) {
		t.Fatal("it is there")
	}
}

func TestServiceImagePin(t *testing.T) {
	sum := "@sha256:" + strings.Repeat("a", 64)
	i := Services["postgres"].Image
	s := servicesScript([]string{"postgres"}, map[string]string{"postgres": i + sum})
	if !strings.Contains(s, i[:strings.LastIndex(i, ":")]+sum) || strings.Contains(s, i) {
		t.Fatal(s)
	}
}

func TestStartScriptQuotes(t *testing.T) {
	s := startScript([]string{"echo 'a'; $HOME", "b"}, "/p/my app", "me")
	if !strings.Contains(s, "--unit=vmgen-start-2") || !strings.Contains(s, `'/p/my app'`) || !strings.Contains(s, "--expand-environment=no") {
		t.Fatal(s)
	}
}
