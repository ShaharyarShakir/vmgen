package cli

import (
	"os"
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
	s := spaceEditorScript("dev", "8080", "", "golang")
	if !strings.Contains(s, "[ -x /home/dev/.local/bin/code-server ] || runuser -l dev -c 'curl -fsSL https://code-server.dev/install.sh") {
		t.Fatal("the code-server download is not guarded")
	}
	if strings.Contains(s, "__") {
		t.Fatal("unreplaced placeholder")
	}
}

func TestSpaceEditorScriptCarriesCacheEnv(t *testing.T) {
	s := spaceEditorScript("dev", "8800", "", "")
	for _, w := range []string{"Environment=CRUX_CACHE_DIR=/var/cache/vmgen/crux/cache", `export CRUX_REGISTRIES_DIR="/var/cache/vmgen/crux/registries"`, "Environment=PNPM_HOME=", `export ZIG_GLOBAL_CACHE_DIR=`} {
		if !strings.Contains(s, w) {
			t.Errorf("editor script lacks %q", w)
		}
	}
	if strings.Contains(s, "__CACHE") {
		t.Error("placeholder left in")
	}
}
