package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func spaceTestEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("VMGEN_HOME", filepath.Join(home, ".vms"))
	proj := filepath.Join(home, "proj")
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module x\n"), 0o644)
	return proj
}

func TestSpaceNewRejectsUnknownLSP(t *testing.T) {
	proj := spaceTestEnv(t)
	err := cmdSpaceCreate([]string{proj, "--lsp", "nope", "-y"})
	if err == nil || !strings.Contains(err.Error(), "unknown language server") {
		t.Fatalf("%v", err)
	}
}

func TestSpaceNewFlagsParse(t *testing.T) {
	proj := spaceTestEnv(t)
	// every new flag is understood; with no hub the command then stops at choosing one
	err := cmdSpaceCreate([]string{proj, "-y", "--timing", "--no-base", "--open", "--svc", "postgres", "--lsp", "auto"})
	if err == nil || strings.Contains(err.Error(), "unknown option") || strings.Contains(err.Error(), "language server") {
		t.Fatalf("%v", err)
	}
	if err := cmdSpaceCreate([]string{"--lsp"}); err == nil {
		t.Fatal("--lsp without a value accepted")
	}
}

func TestSpaceEditorScriptSkipsDownloadWhenBaked(t *testing.T) {
	s := spaceEditorScript("dev", "8080", "", "golang", true)
	if !strings.Contains(s, "[ -x /home/dev/.local/bin/code-server ] || runuser -l dev -c 'curl -fsSL https://code-server.dev/install.sh") {
		t.Fatal("the code-server download is not guarded")
	}
	if strings.Contains(s, "__") {
		t.Fatal("unreplaced placeholder")
	}
}

func TestSpaceEditorScriptCarriesCacheEnv(t *testing.T) {
	s := spaceEditorScript("dev", "8800", "", "", true)
	for _, w := range []string{"Environment=CRUX_CACHE_DIR=/var/cache/vmgen/crux/cache", `export CRUX_REGISTRIES_DIR="/var/cache/vmgen/crux/registries"`, "Environment=PNPM_HOME=", `export ZIG_GLOBAL_CACHE_DIR=`} {
		if !strings.Contains(s, w) {
			t.Errorf("editor script lacks %q", w)
		}
	}
	if strings.Contains(s, "__CACHE") {
		t.Error("placeholder left in")
	}
}

func TestSpaceScriptWithoutEditorHasNoCodeServer(t *testing.T) {
	s := spaceEditorScript("dev", "8800", "golang.go", "golang", false)
	if strings.Contains(s, "code-server") || strings.Contains(s, "__EDITOR") {
		t.Fatal("a space without the editor got code-server parts")
	}
	for _, w := range []string{"/etc/profile.d/vmgen-space.sh", "/etc/vmgen/shims", "StrictHostKeyChecking accept-new"} {
		if !strings.Contains(s, w) {
			t.Errorf("the common setup lost %q", w)
		}
	}
	on := spaceEditorScript("dev", "8800", "golang.go", "golang", true)
	for _, w := range []string{"code-server.service", "--install-extension golang.go", "127.0.0.1:8800"} {
		if !strings.Contains(on, w) {
			t.Errorf("editor script lacks %q", w)
		}
	}
	if out, err := exec.Command("bash", "-n", "-c", s).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := exec.Command("bash", "-n", "-c", on).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestExtensionInstallsSkipsBadIds(t *testing.T) {
	got := extensionInstalls("dev", "golang.go --evil.x a;b ms-python.python")
	if strings.Contains(got, "evil") || strings.Contains(got, "a;b") || strings.Count(got, "--install-extension") != 2 {
		t.Fatalf("%s", got)
	}
}
