package toolchain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheEnvCoversCruxAndCreatesFolders(t *testing.T) {
	base := t.TempDir()
	if err := EnsureCaches(base); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"crux/cache", "crux/registries", "pnpm", "uv", "zig", "cargo/registry", "go/pkg/mod"} {
		if st, err := os.Stat(filepath.Join(CacheDir(base), d)); err != nil || !st.IsDir() {
			t.Errorf("%s not created", d)
		}
	}
	for _, e := range CacheEnv {
		if !strings.HasPrefix(e.Path, CacheMount+"/"+e.Dir[:1]) && e.Key != "CARGO_HOME" {
			t.Errorf("%s: path %s does not live under its folder %s", e.Key, e.Path, e.Dir)
		}
	}
}
