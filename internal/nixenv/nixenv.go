// Package nixenv gives vmgen the programs it needs on NixOS: the first run asks nix-shell for them and caches the resulting PATH,
// so later runs start instantly. The cache is shared with the bash version (same file name), so neither does the work twice.
package nixenv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"vmgen/internal/hostdeps"
	"vmgen/internal/registry"
)

// Packages is the nixpkgs list; its checksum names the cache file, so changing the list refreshes the cache.
const Packages = "qemu openssh virtiofsd util-linux coreutils mise"

var required = []string{"qemu-system-x86_64", "qemu-img", "virtiofsd", "sfdisk", "ssh", "mise"}

var once sync.Once

func missing() bool {
	for _, c := range required {
		if _, err := exec.LookPath(c); err != nil {
			return true
		}
	}
	return false
}

func cacheFile() string {
	dir := os.Getenv("XDG_CACHE_HOME")
	if dir == "" {
		h, _ := os.UserHomeDir()
		dir = filepath.Join(h, ".cache")
	}
	return filepath.Join(dir, "vmgen", fmt.Sprintf("path-%d", registry.Cksum([]byte(Packages))))
}

func readCache(f string) []string {
	b, err := os.ReadFile(f)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	dirs := strings.Split(strings.TrimSpace(string(b)), ":")
	for _, d := range dirs { // a garbage-collected store path invalidates the cache
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return nil
		}
	}
	return dirs
}

// CachedDirs returns the cached Nix store directories if available.
func CachedDirs() []string {
	return readCache(cacheFile())
}

// Ensure puts the needed programs on PATH (once per run). It does nothing when VMGEN_NO_NIX is set,
// or when Nix is not installed.
func Ensure() {
	once.Do(func() {
		defer os.Setenv("VMGEN_IN_NIX", "1")
		hostdeps.AddToolsToPath() // quickemu fetched by `vmgen setup --install` on non-Nix hosts
		if os.Getenv("VMGEN_NO_NIX") != "" || os.Getenv("VMGEN_IN_NIX") != "" {
			return
		}
		cache := cacheFile()
		dirs := readCache(cache)
		if dirs == nil {
			if !missing() {
				return
			}
			if _, err := exec.LookPath("nix-shell"); err != nil {
				fmt.Fprintln(os.Stderr, "vmgen: some programs are missing; run: vmgen setup --install   (installs them with your package manager)")
				return
			}
			fmt.Fprintln(os.Stderr, "vmgen: first run, fetching dependencies with nix-shell (cached afterwards)...")
			_ = os.MkdirAll(filepath.Dir(cache), 0o755)
			c := exec.Command("nix-shell", append([]string{"-p"}, append(strings.Fields(Packages), "--run", `printf %s "$PATH"`)...)...)
			c.Stderr = os.Stderr
			out, err := c.Output()
			if err != nil {
				return
			}
			var keep []string
			for _, d := range strings.Split(string(out), ":") {
				if strings.HasPrefix(d, "/nix/store/") {
					keep = append(keep, d)
				}
			}
			if len(keep) == 0 {
				return
			}
			if err := os.WriteFile(cache+".tmp", []byte(strings.Join(keep, ":")), 0o644); err == nil {
				_ = os.Rename(cache+".tmp", cache)
			}
			dirs = keep
		}
		os.Setenv("PATH", strings.Join(dirs, ":")+":"+os.Getenv("PATH"))
	})
}
