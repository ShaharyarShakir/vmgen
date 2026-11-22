package hub

import (
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestBaseKey(t *testing.T) {
	in := BaseInput{Distro: "ubuntu:24.04", Suite: "noble", Family: "deb", User: "dev", UID: 1000, GID: 100, Packages: "git curl zsh"}
	k := BaseKey(in)
	if len(k) != 16 || k != BaseKey(in) {
		t.Fatal(k)
	}
	same := in
	same.Packages = "zsh  curl git" // order and spacing do not matter
	if BaseKey(same) != k {
		t.Error("package order changed the key")
	}
	for name, mod := range map[string]func(*BaseInput){
		"distro":   func(i *BaseInput) { i.Distro = "debian:12" },
		"user":     func(i *BaseInput) { i.User = "x" },
		"uid":      func(i *BaseInput) { i.UID = 1001 },
		"packages": func(i *BaseInput) { i.Packages += " htop" },
		"dotfiles": func(i *BaseInput) { i.DotfilesScript = "echo hi" },
	} {
		c := in
		mod(&c)
		if BaseKey(c) == k {
			t.Errorf("changing %s did not change the key", name)
		}
	}
}

func TestDelta(t *testing.T) {
	if got := Delta("git curl zsh golang golang", "git curl zsh"); got != "golang" {
		t.Fatal(got)
	}
	if Delta("git zsh", "git curl zsh") != "" {
		t.Fatal("nothing should be left")
	}
}

func TestParseMarks(t *testing.T) {
	m := parseMarks("noise\nVMGEN:BASE=BUILT\n  VMGEN:FS=xfs \nVMGEN:bad\n")
	if m["BASE"] != "BUILT" || m["FS"] != "xfs" || len(m) != 2 {
		t.Fatal(m)
	}
}

func bashSyntax(t *testing.T, name, script string) {
	t.Helper()
	c := exec.Command("bash", "-n")
	c.Stdin = strings.NewReader(script)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s has a shell syntax error: %v\n%s\n%s", name, err, out, script)
	}
}

func TestScriptsAreValidShell(t *testing.T) {
	inner := innerSetup(100, "dev", "apt-get update -qq && apt-get install -y git zsh", 1000, "sudo", "")
	base := baseScript("abc123", "mkdir -p \"$M\"; debootstrap noble \"$M\"", inner, "echo dots", "dev", true)
	bashSyntax(t, "base", base)
	for _, want := range []string{"flock 9", "VMGEN:BASE=REUSED", ".vmgen-base-ok", `: > "$M/etc/machine-id"`, "code-server.dev/install.sh", "bases/abc123"} {
		if !strings.Contains(base, want) {
			t.Errorf("base script lacks %q", want)
		}
	}
	clone := cloneScript(CloneInput{Name: "sp-a", Key: "abc123", User: "dev", UID: 1000, GID: 100, GitConfigB64: "Zm9v",
		MkdirBinds: "mkdir -p \"$M/workspace\"\n", NspawnConf: "[Exec]\nBoot=yes\n", DropinScript: "true", DeltaInstallCmd: "apt-get install -y golang", Distro: "ubuntu:24.04", Packages: "git golang"})
	bashSyntax(t, "clone", clone)
	for _, want := range []string{"cp -a --reflink=auto", "VMGEN:FS=", "/etc/systemd/nspawn/sp-a.nspawn", "apt-get install -y golang", `echo sp-a > "$M/etc/hostname"`} {
		if !strings.Contains(clone, want) {
			t.Errorf("clone script lacks %q", want)
		}
	}
	// without extras there is no package step and no git config
	plain := cloneScript(CloneInput{Name: "sp-b", Key: "abc123", User: "dev", UID: 1, GID: 1})
	bashSyntax(t, "plain clone", plain)
	if strings.Contains(plain, "VMGEN_PKG_EOF") || strings.Contains(plain, ".gitconfig") {
		t.Error("unneeded steps in the clone script")
	}
}

// The legacy setup script must stay exactly what it was: the user, sudo and the shared environment.
func TestInnerSetupKeepsLegacyContent(t *testing.T) {
	s := innerSetup(100, "dev", "PKGS", 1000, "sudo", "Zm9v")
	for _, want := range []string{"groupadd -g 100 dev", "PKGS", "useradd -m -u 1000 -g 100 -s /bin/zsh -G sudo dev", "base64 -d > /home/dev/.gitconfig", "NOPASSWD:ALL", "99-vmgen-env.sh", "MISE_DATA_DIR"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	bashSyntax(t, "inner", s)
}

func fakeHub(t *testing.T, outs ...string) (*[]string, func()) {
	t.Helper()
	var mu sync.Mutex
	var scripts []string
	i := 0
	old := hubSSHFunc
	hubSSHFunc = func(base, hub string, tty bool, remote ...string) (*exec.Cmd, error) {
		mu.Lock()
		defer mu.Unlock()
		cmd := strings.Join(remote, " ")
		scripts = append(scripts, cmd)
		if strings.HasPrefix(cmd, "sudo rm -rf") {
			return exec.Command("true"), nil
		}
		o := "true"
		if i < len(outs) {
			o = outs[i]
		}
		i++
		return exec.Command("sh", "-c", "cat >/dev/null; "+o), nil
	}
	return &scripts, func() { hubSSHFunc = old }
}

func fastParamsFor() fastParams {
	return fastParams{suite: &DistroSuite{Distro: "ubuntu:24.04", Family: "deb", Group: "sudo", Suite: "noble"}, mFamily: "deb", mBuild: "true", mPk: "apt-get install -y", user: "dev", uid: 1000, gid: 100, pkgs: "git zsh golang", basePkgs: "git"}
}

func TestCreateFastReusesBase(t *testing.T) {
	calls, restore := fakeHub(t, "echo VMGEN:BASE=REUSED", "echo VMGEN:FS=btrfs")
	defer restore()
	var marks []string
	done, baked := createFast("/b", "hub", "sp-x", fastParamsFor(), func(s string) { marks = append(marks, s) })
	if !done || !baked || len(*calls) != 2 {
		t.Fatalf("done=%v baked=%v calls=%v", done, baked, *calls)
	}
	if len(marks) != 2 || !strings.Contains(marks[1], "btrfs, instant") {
		t.Fatalf("%v", marks)
	}
}

func TestCreateFastFallsBackWhenBaseFails(t *testing.T) {
	_, restore := fakeHub(t, "exit 1")
	defer restore()
	done, _ := createFast("/b", "hub", "sp-x", fastParamsFor(), func(string) {})
	if done {
		t.Fatal("a failed base must fall back to the full build")
	}
}

func TestCreateFastCleansUpOnlyWhatItCreated(t *testing.T) {
	// The script made the machine (CLONE=OWNED) and then the connection failed: clean up.
	calls, restore := fakeHub(t, "echo VMGEN:BASE=BUILT", "echo VMGEN:CLONE=OWNED; exit 1")
	done, _ := createFast("/b", "hub", "sp-x", fastParamsFor(), func(string) {})
	restore()
	if done {
		t.Fatal("a failed copy must fall back")
	}
	if last := (*calls)[len(*calls)-1]; !strings.Contains(last, "rm -rf /var/lib/machines/sp-x") {
		t.Fatalf("no cleanup after a failed copy: %v", *calls)
	}

	// The script failed before it made anything (e.g. the machine already existed): never delete.
	calls, restore = fakeHub(t, "echo VMGEN:BASE=REUSED", "exit 1")
	defer restore()
	createFast("/b", "hub", "sp-x", fastParamsFor(), func(string) {})
	for _, c := range *calls {
		if strings.Contains(c, "rm -rf") {
			t.Fatalf("deleted a machine this run did not create: %v", *calls)
		}
	}
}

func TestCloneScriptCopiesBesideAndRenames(t *testing.T) {
	s := cloneScript(CloneInput{Name: "sp-a", Key: "k", User: "dev", UID: 1, GID: 1})
	i := strings.Index(s, "cp -a")
	if i < 0 || !strings.Contains(s[:i], "trap 'rm -rf \"$T\"' EXIT") || strings.Contains(strings.SplitN(s[i:], "\n", 2)[0], `"$M"`) {
		t.Error("the copy must go to a temp dir with a cleanup trap, not straight to the machine")
	}
	if !strings.Contains(s, `mv -T "$T" "$M"`) || !strings.Contains(s, "VMGEN:CLONE=OWNED") || !strings.Contains(s, "trap - EXIT") {
		t.Error("missing rename, ownership mark or trap reset")
	}
}

func TestBaseScriptFailsWhenDotfilesFail(t *testing.T) {
	b := baseScript("k", "true", "true", "echo dots", "dev", true)
	if !strings.Contains(b, "dotfiles failed in the base, not keeping it") {
		t.Error("a base with broken dotfiles must not be kept and reused")
	}
	bashSyntax(t, "base", b)
}

func TestHostileValuesStayInsideQuotes(t *testing.T) {
	evil := "x';touch /tmp/vmgen-pwned;'"
	s := cloneScript(CloneInput{Name: "sp-a", Key: "k", User: evil, UID: 1, GID: 1, Distro: evil, Packages: evil})
	bashSyntax(t, "hostile clone", s)
	// run only the printf line and check the values come back byte for byte
	var line string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "printf 'distro=") {
			line = strings.Replace(l, "> /var/lib/machines/.vmgen/sp-a.env", "", 1)
		}
	}
	out, err := exec.Command("bash", "-c", line).Output()
	if err != nil || string(out) != "distro="+evil+"\nuser="+evil+"\npackages="+evil+"\n" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestResolveDistroRejectsHostileReleases(t *testing.T) {
	for _, spec := range []string{"ubuntu:x';id;'", "ubuntu:a b", "ubuntu:$(id)", "debian:a;b", "fedora:4;2", "ubuntu:noble\nx"} {
		if _, err := ResolveDistro(spec); err == nil {
			t.Errorf("%q was accepted", spec)
		}
	}
	if ds, err := ResolveDistro("ubuntu:noble"); err != nil || ds.Suite != "noble" {
		t.Error("a codename must still work")
	}
}

func TestPathHelpers(t *testing.T) {
	for _, p := range []string{"", "a\nb", "a\x00b", "a\rb", "a\x1bb"} {
		if checkPath(p) {
			t.Errorf("%q accepted", p)
		}
	}
	if !checkPath("/home/u/my docs/it's") {
		t.Error("spaces and quotes are fine")
	}
	if nspawnPath("/a:b") != `/a\:b` {
		t.Error(nspawnPath("/a:b"))
	}
}

// Every place that sets up a machine's environment must carry the same shared-cache variables.
func TestProfileEnvHasSharedCacheVars(t *testing.T) {
	for _, w := range []string{`export CRUX_CACHE_DIR="/var/cache/vmgen/crux/cache"`, `export CRUX_REGISTRIES_DIR="/var/cache/vmgen/crux/registries"`, `export PNPM_HOME=`, `export GOMODCACHE=`} {
		if !strings.Contains(profileEnv, w) {
			t.Errorf("profileEnv lacks %q", w)
		}
	}
	if strings.Contains(profileEnv, "__CACHE_ENV__") {
		t.Error("placeholder left in")
	}
	bashSyntax(t, "inner", innerSetup(100, "dev", "", 1000, "sudo", ""))
	if BaseVersion == "1" {
		t.Error("BaseVersion must change when the profile changes, or old bases lack the variables")
	}
}

func TestPkgInstallCmdUsesSharedCacheAndSkipsUpdate(t *testing.T) {
	deb := PkgInstallCmd("deb", "DEBIAN_FRONTEND=noninteractive apt-get install -y -qq", "golang git")
	bashSyntax(t, "deb", deb)
	if !strings.Contains(deb, "Dir::Cache::archives=/var/cache/vmgen/apt") {
		t.Error("apt does not use the shared cache")
	}
	first := strings.Index(deb, "apt-get install")
	upd := strings.Index(deb, "apt-get update")
	if first < 0 || upd < 0 || upd < first {
		t.Errorf("install must be tried before apt-get update: %s", deb)
	}
	rpm := PkgInstallCmd("rpm", "dnf install -y -q", "golang")
	bashSyntax(t, "rpm", rpm)
	if !strings.Contains(rpm, "--setopt=cachedir=/var/cache/vmgen/dnf") || !strings.Contains(rpm, "keepcache=1") {
		t.Error(rpm)
	}
	if PkgInstallCmd("deb", "x", "") != "" || PkgInstallCmd("arch", "pacman -S", "git") != "pacman -S git" {
		t.Error("empty list or arch")
	}
}

func TestNspawnCallsGetTheSharedCache(t *testing.T) {
	base := baseScript("k", "true", "true", "", "dev", true)
	clone := cloneScript(CloneInput{Name: "sp-a", Key: "k", User: "dev", UID: 1, GID: 1, DeltaInstallCmd: "true"})
	for name, s := range map[string]string{"base": base, "clone": clone} {
		bashSyntax(t, name, s)
		if !strings.Contains(s, "BIND=--bind=/var/cache/vmgen") || !strings.Contains(s, `-D "$M" $BIND --pipe`) {
			t.Errorf("%s: nspawn does not get the cache", name)
		}
	}
}

func TestCreateFastBaseOnlyStopsBeforeTheClone(t *testing.T) {
	calls, restore := fakeHub(t, "echo VMGEN:BASE=BUILT")
	defer restore()
	p := fastParamsFor()
	p.baseOnly = true
	done, baked := createFast("/b", "hub", "sp-warm", p, func(string) {})
	if !done || !baked || len(*calls) != 1 {
		t.Fatalf("done=%v baked=%v calls=%d (a warm run must make the base and nothing else)", done, baked, len(*calls))
	}
	if strings.Contains((*calls)[0], "sp-warm") {
		t.Error("no machine may be named in a base-only run")
	}
}

func TestBaseWithoutEditorHasNoCodeServer(t *testing.T) {
	with := baseScript("k", "true", "true", "", "dev", true)
	without := baseScript("k", "true", "true", "", "dev", false)
	bashSyntax(t, "with", with)
	bashSyntax(t, "without", without)
	if !strings.Contains(with, "code-server.dev/install.sh") {
		t.Error("an editor base must install code-server")
	}
	if strings.Contains(without, "code-server") {
		t.Error("code-server is in a base that did not ask for it")
	}
	in := BaseInput{Distro: "ubuntu:24.04", Suite: "noble", Family: "deb", User: "dev", UID: 1, GID: 1, Packages: "git"}
	e := in
	e.Editor = true
	if BaseKey(in) == BaseKey(e) {
		t.Error("a base with and without the editor must not share a key")
	}
}
