package mcu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTree makes a folder that looks like a built Ghostboard checkout (pnpm-style relative symlinks included).
func fakeTree(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	w := func(p, c string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, p)), 0o755)
		os.WriteFile(filepath.Join(d, p), []byte(c), 0o755)
	}
	w("package.json", `{"name":"ghostboard","version":"0.0.0"}`)
	w("bin/ghostboard", "#!/usr/bin/env bash\necho gb\n")
	w("packages/cli/dist/index.js", "console.log(1)")
	w("apps/web/dist/index.html", "<html>")
	w("node_modules/.pnpm/ws/index.js", "x")
	w("packages/cli/node_modules/real/index.js", "y")
	os.Symlink("../real", filepath.Join(d, "packages/cli/node_modules/link"))
	w(".git/HEAD", "ref")
	w("blink-test/x", "x")
	return d
}

func TestCheckTree(t *testing.T) {
	d := fakeTree(t)
	if err := CheckTree(d); err != nil {
		t.Fatal(err)
	}
	if err := CheckTree(""); err == nil || !strings.Contains(err.Error(), "GHOSTBOARD_DIR") {
		t.Fatalf("%v", err)
	}
	if CheckTree("relative/path") == nil {
		t.Error("relative path accepted")
	}
	os.Remove(filepath.Join(d, "packages/cli/dist/index.js"))
	if err := CheckTree(d); err == nil || !strings.Contains(err.Error(), "pnpm install && pnpm build") {
		t.Fatalf("an unbuilt tree must say how to build it: %v", err)
	}
	if CheckTree(t.TempDir()) == nil {
		t.Error("an empty folder is not Ghostboard")
	}
}

func TestInstallCopiesOnceKeepsSymlinksAndPointsCurrent(t *testing.T) {
	src, base := fakeTree(t), t.TempDir()
	stamp, err := Install(base, src)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(ToolDir(base), stamp)
	for _, f := range []string{"bin/ghostboard", "packages/cli/dist/index.js", "node_modules/.pnpm/ws/index.js", ".vmgen-ok"} {
		if _, err := os.Stat(filepath.Join(dest, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	for _, f := range []string{".git", "blink-test"} {
		if _, err := os.Stat(filepath.Join(dest, f)); err == nil {
			t.Errorf("%s was copied", f)
		}
	}
	if l, err := os.Readlink(filepath.Join(dest, "packages/cli/node_modules/link")); err != nil || l != "../real" {
		t.Errorf("the pnpm symlink must stay relative: %q %v", l, err)
	}
	if l, _ := os.Readlink(filepath.Join(ToolDir(base), "current")); l != stamp {
		t.Errorf("current -> %q, want the relative name %q (it must resolve inside a machine)", l, stamp)
	}
	// the source is never changed
	if _, err := os.Stat(filepath.Join(src, ".vmgen-ok")); err == nil {
		t.Error("the Ghostboard checkout was modified")
	}
	// again: reused, not copied again
	os.WriteFile(filepath.Join(dest, "marker"), nil, 0o644)
	if s2, err := Install(base, src); err != nil || s2 != stamp {
		t.Fatalf("%v %s", err, s2)
	}
	if _, err := os.Stat(filepath.Join(dest, "marker")); err != nil {
		t.Error("an unchanged build was copied again")
	}
	// a new build gets a new stamp; the old one stays, "current" moves
	os.WriteFile(filepath.Join(src, "packages/cli/dist/index.js"), []byte("console.log(2)"), 0o644)
	s3, err := Install(base, src)
	if err != nil || s3 == stamp {
		t.Fatalf("%v %s", err, s3)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Error("the previous build was removed (spaces may still use it)")
	}
	if l, _ := os.Readlink(filepath.Join(ToolDir(base), "current")); l != s3 {
		t.Errorf("current -> %s", l)
	}
	if left, _ := filepath.Glob(filepath.Join(ToolDir(base), ".tmp-*")); len(left) != 0 {
		t.Errorf("leftovers %v", left)
	}
}

func TestInstallRefusesAnUnbuiltTree(t *testing.T) {
	if _, err := Install(t.TempDir(), t.TempDir()); err == nil {
		t.Fatal("installed something that is not Ghostboard")
	}
}

func TestValidators(t *testing.T) {
	for _, p := range []string{"3000", "1", "65535"} {
		if !ValidPort(p) {
			t.Errorf("%s", p)
		}
	}
	for _, p := range []string{"", "0", "65536", "30a", "3000;id", "-1", "123456"} {
		if ValidPort(p) {
			t.Errorf("%q accepted", p)
		}
	}
	for _, e := range []string{"uno", "nano_every", "esp32-s3", "a.b"} {
		if !ValidEnv(e) {
			t.Errorf("%s", e)
		}
	}
	for _, e := range []string{"", "-e", ".x", "a b", "a;b", "$(id)", "a\nb", strings.Repeat("a", 61)} {
		if ValidEnv(e) {
			t.Errorf("%q accepted", e)
		}
	}
}

func TestScriptsAreValidBashAndQuoted(t *testing.T) {
	for name, s := range map[string]string{"setup": SetupScript("dev"), "port": PortScript, "run": RunScript(""), "run-env": RunScript("uno")} {
		if out, err := exec.Command("bash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	r := RunScript("it's;rm")
	if !strings.Contains(r, `pio run -e 'it'\''s;rm'`) || !strings.Contains(r, "ghostboard run --env 'it'\\''s;rm' --watch") {
		t.Errorf("the environment name is not quoted:\n%s", r)
	}
	if !strings.Contains(RunScript(""), "pio run\n") || !strings.Contains(RunScript(""), "exec ghostboard run --watch") {
		t.Error(RunScript(""))
	}
	s := SetupScript("dev")
	for _, w := range []string{"/opt/vmgen-tools/ghostboard/current/bin/ghostboard", "PLATFORMIO_CORE_DIR=/var/cache/vmgen/platformio", "ghostboard --project /workspace serve", "WorkingDirectory=/workspace", "User=dev"} {
		if !strings.Contains(s, w) {
			t.Errorf("setup lacks %q", w)
		}
	}
}

// PortScript against fake systemctl/pgrep/ss: it must find the port of the service's own process (or its child).
func TestPortScriptFindsThePortOfTheServiceProcess(t *testing.T) {
	bin := t.TempDir()
	fake := func(n, body string) {
		os.WriteFile(filepath.Join(bin, n), []byte("#!/usr/bin/env bash\n"+body+"\n"), 0o755)
	}
	fake("systemctl", `echo ${MAINPID:-0}`)
	fake("pgrep", `echo 4242`)
	fake("ss", `printf 'LISTEN 0 511 127.0.0.1:3000 0.0.0.0:* users:(("node",pid=999,fd=20))\nLISTEN 0 511 127.0.0.1:3001 0.0.0.0:* users:(("node",pid=4242,fd=21))\n'`)
	run := func(mainpid string) string {
		c := exec.Command("bash", "-c", PortScript)
		c.Env = []string{"PATH=" + bin + ":/usr/bin:/bin:/run/current-system/sw/bin", "MAINPID=" + mainpid}
		out, _ := c.Output()
		return strings.TrimSpace(string(out))
	}
	if got := run("100"); got != "3001" {
		t.Errorf("a child of the service listens on 3001, got %q (3000 belongs to another process)", got)
	}
	if got := run("0"); got != "" {
		t.Errorf("not running: %q", got)
	}
}
