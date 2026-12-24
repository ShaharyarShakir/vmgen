package envs

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These tests check text and arguments only. They do not boot a machine, run mise or reach Debian's
// mirrors; `vmgen doctor` does that on a real host.

// Does not prove that QEMU accepts the device, or that anything draws: that needs the real host.
func TestGPUPreset(t *testing.T) {
	all, err := expand([]string{"gpu"})
	if err != nil {
		t.Fatal(err)
	}
	if !all.GPU || !slices.Contains(all.Packages, "waypipe") {
		t.Fatalf("gpu preset: %+v", all)
	}
	e := &Env{Name: "a", Sets: []string{"gui"}, Memory: 2048, CPUs: 2}
	if e.GPU() {
		t.Fatal("gui alone has no GPU")
	}
	if err := (Change{With: []string{"gpu"}}).apply(e); err != nil || !e.GPU() {
		t.Fatal(err)
	}
	if err := (Change{Without: []string{"gpu"}}).apply(e); err != nil || e.GPU() {
		t.Fatal("still has a GPU", err)
	}
	args := strings.Join(gpuArgs([]string{"-display", "none"}, "/x/initrd"), " ")
	for _, want := range []string{"-display egl-headless", "-initrd /x/initrd", "venus=true"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %s", want, args)
		}
	}
}

func TestExpandSetsAndSpecs(t *testing.T) {
	all, err := expand([]string{"node,c", "zig@0.13", "node", "github:owner/repo"})
	tools, pkgs := all.Tools, all.Packages
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"node@22", "pnpm@latest", "zig@0.13", "github:owner/repo@latest"}
	if !slices.Equal(tools, want) {
		t.Fatalf("tools %v", tools)
	}
	if !slices.Contains(pkgs, "clang") {
		t.Fatalf("pkgs %v", pkgs)
	}
	for _, bad := range []string{"-rf", "a;b", "$(x)"} {
		if _, err := expand([]string{bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestToolConfigQuotesNames(t *testing.T) {
	got := renderToolConfig([]string{"node@22", "github:anza-xyz/agave@latest"})
	for _, w := range []string{`"node" = "22"`, `"github:anza-xyz/agave" = "latest"`} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %s in\n%s", w, got)
		}
	}
}

func TestGuestVarsRewriteTheStore(t *testing.T) {
	store := t.TempDir()
	vars := map[string]string{
		"PATH":             store + "/installs/node/22.1.0/bin:/usr/bin:" + store + "/cargo/bin",
		"GOROOT":           store + "/installs/go/1.25",
		"RUSTUP_TOOLCHAIN": "1.90.0",
		"MISE_SHELL":       "bash",
		"HOME":             "/home/x",
	}
	got := guestVars(store, vars)
	if got["PATH"] != ToolsMount+"/installs/node/22.1.0/bin:"+ToolsMount+"/cargo/bin" {
		t.Fatalf("PATH %q", got["PATH"])
	}
	if got["GOROOT"] != ToolsMount+"/installs/go/1.25" || got["RUSTUP_TOOLCHAIN"] != "1.90.0" {
		t.Fatalf("got %v", got)
	}
	if _, ok := got["HOME"]; ok {
		t.Fatal("kept a variable that does not point into the store")
	}
	if _, ok := got["MISE_SHELL"]; ok {
		t.Fatal("kept a mise variable")
	}
}

func TestGuestFilesPutCachesLast(t *testing.T) {
	env, prof, err := guestFiles(map[string]string{"PATH": ToolsMount + "/x/bin", "CARGO_HOME": ToolsMount + "/cargo",
		"RUSTUP_HOME": ToolsMount + "/rustup"}, "/home/me")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env, `CARGO_HOME="/home/me/.cargo"`) {
		t.Fatalf("cargo home must be the machine's own:\n%s", env)
	}
	if !strings.Contains(prof, `export PATH="/home/me/.cargo/bin:/home/me/.local/share/pnpm:`+ToolsMount+`/x/bin:/usr/local/sbin`) {
		t.Fatalf("profile:\n%s", prof)
	}
	if !strings.Contains(env, `:/bin:/home/me/.local/bin"`) {
		t.Fatalf("~/.local/bin must be on PATH for pip --user programs:\n%s", env)
	}
	if !strings.Contains(env, `RUSTUP_HOME="/home/me/.rustup"`) || !strings.Contains(prof, "ln -s") {
		t.Fatalf("rustup must get a writable home linking the store:\n%s", prof)
	}
	if !strings.Contains(env, `UV_LINK_MODE="copy"`) {
		t.Fatalf("uv must copy from the cache:\n%s", env)
	}
	env, _, _ = guestFiles(map[string]string{"DENO_INSTALL_ROOT": ToolsMount + "/installs/deno/2/.deno"}, "/home/me")
	if !strings.Contains(env, `DENO_INSTALL_ROOT="/home/me/.local"`) {
		t.Fatalf("deno install -g needs a writable folder:\n%s", env)
	}
	if strings.Contains(env, "GEM_HOME") {
		t.Fatalf("GEM_HOME is only for a Ruby from the store:\n%s", env)
	}
	env, prof, _ = guestFiles(map[string]string{"PATH": ToolsMount + "/installs/ruby/3.4.1/bin"}, "/home/me")
	if !strings.Contains(prof, "/.local/bin/mise") || !strings.Contains(prof, "--env-shebang") {
		t.Fatal("Ruby's gem hook calls mise, and gem programs must find ruby in PATH")
	}
	if !strings.Contains(env, `GEM_HOME="/home/me/.gem"`) || !strings.Contains(env, ":/home/me/.gem/bin:"+ToolsMount+"/installs/ruby/3.4.1/bin:") {
		t.Fatalf("gems need a writable folder, with its programs on PATH:\n%s", env)
	}
	if _, _, err := guestFiles(map[string]string{"X": "a$(b)"}, "/home/me"); err == nil {
		t.Fatal("accepted a value with $")
	}
}

func TestOptionsCheck(t *testing.T) {
	ok := Options{Name: "web", Memory: 2048, CPUs: 2, Idle: 30, Ports: []int{3000}, Packages: []string{"libpq-dev"}}
	if err := ok.check(); err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{
		{Name: "Web", Memory: 2048, CPUs: 2},
		{Name: "-x", Memory: 2048, CPUs: 2},
		{Name: "web", Memory: 100, CPUs: 2},
		{Name: "web", Memory: 2048, CPUs: 2, Ports: []int{22}},
		{Name: "web", Memory: 2048, CPUs: 2, Packages: []string{"-y"}},
		{Name: "web", Memory: 2048, CPUs: 2, Packages: []string{"a;b"}},
	} {
		if err := o.check(); err == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
}

func TestProjectFolderRefusesHomeAndOddPaths(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, f := range []string{"/", home, "/no/such/folder"} {
		if _, err := projectFolder(f); err == nil {
			t.Fatalf("accepted %s", f)
		}
	}
	odd := filepath.Join(t.TempDir(), "a$b")
	if err := os.Mkdir(odd, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := projectFolder(odd); err == nil {
		t.Fatal("accepted a path with $")
	}
	if _, err := projectFolder(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestQemuArgs(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "web", Folder: "/p", Memory: 1024, CPUs: 2, Ports: []int{3000}}
	args := strings.Join(e.qemuArgs(base, "/k", "/run/x", 40022, "vmgen"), " ")
	for _, w := range []string{
		"-name vmgen-web-ssh-40022", "-netdev stream,id=n,server=off,addr.type=unix,addr.path=/run/x/net.sock", "free-page-reporting=on",
		"tag=vmgen", "tag=tools", "tag=cache", "tag=project", "memory-backend-memfd,id=mem,share=on,size=1024M",
		"root=/dev/vda1", "systemd.firstboot=off",
	} {
		if !strings.Contains(args, w) {
			t.Fatalf("missing %s in %s", w, args)
		}
	}
	if strings.Contains(args, "0.0.0.0") {
		t.Fatal("a port is open beyond 127.0.0.1")
	}
}

func TestBaseKeyFollowsUserAndImage(t *testing.T) {
	u := guestUser{"me", 1000, 100}
	a := baseKey("img1", u)
	if a == baseKey("img2", u) || a == baseKey("img1", guestUser{"me", 1001, 100}) || a != baseKey("img1", u) {
		t.Fatal("base key does not follow its inputs")
	}
}

func TestScriptsUseEnvBash(t *testing.T) {
	for _, s := range []string{bootScript, packagesScript, idleScript} {
		if !strings.HasPrefix(s, "#!/usr/bin/env bash\n") {
			t.Fatalf("script starts with %q", strings.SplitN(s, "\n", 2)[0])
		}
	}
}

func TestListAndLoad(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "web", Folder: "/p", Memory: 1024, CPUs: 1}
	if err := os.MkdirAll(e.dir(base), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := e.save(base); err != nil {
		t.Fatal(err)
	}
	if l := List(base); len(l) != 1 || l[0].Name != "web" {
		t.Fatalf("list %v", l)
	}
	if _, err := Load(base, "../x"); err == nil {
		t.Fatal("loaded a path")
	}
	if e.PID(base) != 0 {
		t.Fatal("a stopped environment has a pid")
	}
}

func TestChangeAddsReplacesAndRemoves(t *testing.T) {
	e := &Env{Name: "web", Sets: []string{"node"}, Tools: []string{"node@22", "pnpm@latest"}, Memory: 2048, CPUs: 2}
	mem := 4096
	c := Change{With: []string{"node@24,rust"}, Apt: []string{"jq"}, Memory: &mem}
	if err := c.apply(e); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.Tools, []string{"pnpm@latest", "node@24", "rust@stable"}) || e.Memory != 4096 || !slices.Equal(e.Packages, []string{"jq"}) {
		t.Fatalf("got %+v", e)
	}
	if err := (Change{Without: []string{"rust"}}).apply(e); err != nil || slices.Contains(e.Tools, "rust@stable") {
		t.Fatalf("without rust: %v %v", err, e.Tools)
	}
	if err := (Change{Without: []string{"zig"}}).apply(e); err == nil {
		t.Fatal("removing a tool it does not have should say so")
	}
	bad := 100
	if err := (Change{Memory: &bad}).apply(e); err == nil {
		t.Fatal("accepted 100 MiB")
	}
}

func TestNameFor(t *testing.T) {
	for in, want := range map[string]string{
		"/p/myapp": "myapp", "/p/My_App.v2": "my-app-v2", "/p/2048-game": "game",
		"/p/--x--": "x", "/p/123": "", "/p/ünï": "n", "/p/" + strings.Repeat("a", 40): strings.Repeat("a", 31),
		"/p/abc" + strings.Repeat("-", 30) + "d": "abc-d", "/p/" + strings.Repeat("ab", 15) + "-xyz": strings.Repeat("ab", 15),
	} {
		if got := NameFor(in); got != want {
			t.Errorf("NameFor(%q) = %q, want %q", in, got, want)
		}
	}
}

// Checks reading Zed's version and the link command. Does not prove Zed accepts the server
// (that was run by hand against the nixpkgs Zed 1.3.6).
func TestZedVersionAndLink(t *testing.T) {
	for in, want := range map[string]string{
		"Zed 1.3.6 – /nix/store/x/libexec/zed-editor": "stable 1.3.6",
		"Zed Preview 1.4.0 – /opt/zed":                "preview 1.4.0",
		"Zed Nightly 1.5.0":                           "",
		"zed 1.3.6":                                   "",
		"Zed 1.3.6; rm -rf /":                         "stable 1.3.6",
	} {
		c, v, ok := ZedVersion(in)
		got := ""
		if ok {
			got = c + " " + v
		}
		if got != want {
			t.Errorf("ZedVersion(%q) = %q, want %q", in, got, want)
		}
	}
	s := zedLinkScript("stable", "1.3.6")
	for _, want := range []string{
		"ln -sfn '/var/cache/vmgen/zed/stable-1.3.6/zed-remote-server' ~/.zed_server/'zed-remote-server-stable-1.3.6' ",
		"~/.zed_server/'zed-remote-server-stable-1.3.6+stable' ",
	} {
		if !strings.Contains(s+" ", want) {
			t.Errorf("link script %q lacks %q", s, want)
		}
	}
}

// Checks reading qemu-img's snapshot list and snapshot names. Does not prove QEMU takes or restores them
// (run by hand on the host).
func TestSnapshotsParseAndNames(t *testing.T) {
	js := `{"virtual-size": 1, "snapshots": [{"id": "1", "name": "before-upgrade", "vm-state-size": 0,
		"date-sec": 1765500000, "date-nsec": 0, "vm-clock-sec": 0, "vm-clock-nsec": 0}]}`
	list, err := parseSnapshots([]byte(js))
	if err != nil || len(list) != 1 || list[0].Name != "before-upgrade" || list[0].Date.Unix() != 1765500000 {
		t.Fatalf("got %+v %v", list, err)
	}
	if l, err := parseSnapshots([]byte(`{"virtual-size": 1}`)); err != nil || len(l) != 0 {
		t.Fatalf("no snapshots: %+v %v", l, err)
	}
	for s, ok := range map[string]bool{"v1.2_ok-3": true, "2026-12-12-101500": true, "": false, "-x": false,
		"a b": false, "a;rm": false, strings.Repeat("a", 41): false} {
		if ValidSnapName(s) != ok {
			t.Errorf("ValidSnapName(%q) != %v", s, ok)
		}
	}
}

func TestExplainState(t *testing.T) {
	if got := Explain("io-error"); !strings.Contains(got, "disk was full") || !strings.Contains(got, "vmgen start NAME") {
		t.Errorf("io-error: %q", got)
	}
	if Explain("running") != "running" || Explain("paused") != "paused" {
		t.Error("plain states changed")
	}
}

// Checks the Git root rule. Needs git on PATH; skipped without it.
func TestProjectRoot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	repo, plain := filepath.Join(tmp, "repo"), filepath.Join(tmp, "plain")
	os.MkdirAll(filepath.Join(repo, "a", "b"), 0o755)
	os.MkdirAll(plain, 0o755)
	if err := exec.Command("git", "init", "-q", repo).Run(); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		filepath.Join(repo, "a", "b"): repo, repo: repo, plain: plain,
	} {
		if got := ProjectRoot(in); got != want {
			t.Errorf("ProjectRoot(%s) = %s, want %s", in, got, want)
		}
	}
	// a repository at the home folder (dotfiles) is not used
	t.Setenv("HOME", repo)
	if got := ProjectRoot(filepath.Join(repo, "a")); got != filepath.Join(repo, "a") {
		t.Errorf("home repository used: %s", got)
	}
}
