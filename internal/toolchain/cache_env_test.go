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
	ex := CacheExports("  ")
	for _, w := range []string{`  export CRUX_CACHE_DIR="/var/cache/vmgen/crux/cache"`, `  export CRUX_REGISTRIES_DIR="/var/cache/vmgen/crux/registries"`, `export GOMODCACHE="/var/cache/vmgen/go/pkg/mod"`} {
		if !strings.Contains(ex, w) {
			t.Errorf("exports lack %q:\n%s", w, ex)
		}
	}
	if !strings.Contains(CacheUnitLines(), "Environment=CRUX_CACHE_DIR=/var/cache/vmgen/crux/cache\n") {
		t.Error("unit lines lack crux")
	}
	for _, e := range CacheEnv {
		if !strings.HasPrefix(e.Path, CacheMount+"/"+e.Dir[:1]) && e.Key != "CARGO_HOME" {
			t.Errorf("%s: path %s does not live under its folder %s", e.Key, e.Path, e.Dir)
		}
	}
}
