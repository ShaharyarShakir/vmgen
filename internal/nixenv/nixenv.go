// Package nixenv gives vmgen the programs it needs on NixOS: the first run asks nix-shell for them and caches the resulting PATH,
// so later runs start instantly. The cache is shared with the bash version (same file name), so neither does the work twice.
// Links beside the cache are Nix garbage collector roots: a cleanup leaves the programs alone.
package nixenv

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"vmgen/internal/hostdeps"
	"vmgen/internal/registry"
)

// Packages is the nixpkgs list; its checksum names the cache file, so changing the list refreshes the cache.
const Packages = "qemu openssh virtiofsd passt nftables util-linux coreutils mise"

var required = []string{"qemu-system-x86_64", "qemu-img", "virtiofsd", "passt", "pasta", "nft", "sfdisk", "ssh", "mise"}

// basics are not looked for, but their folders stay on PATH when nix-shell gives them. The rest of what it gives
// (a C compiler, your own PATH) is left out: protecting it from cleanup would hold hundreds of megabytes for nothing.
var basics = []string{"cp", "bash", "tar", "gzip", "grep", "sed", "find", "awk"}

var storeDir = "/nix/store" // a test uses its own

var once sync.Once

var failure error

// Failure is why the last Ensure could not get the programs, nil when it could or did not have to.
func Failure() error { return failure }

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
		hostdeps.AddSystemDirs()
		hostdeps.AddToolsToPath() // mise, when vmgen downloaded it
		if os.Getenv("VMGEN_NO_NIX") != "" || os.Getenv("VMGEN_IN_NIX") != "" {
			return
		}
		dirs, err := programs(cacheFile(), missing)
		if err != nil {
			failure = err
			fmt.Fprintln(os.Stderr, "vmgen: "+err.Error())
		}
		if len(dirs) > 0 {
			os.Setenv("PATH", strings.Join(dirs, ":")+":"+os.Getenv("PATH"))
		}
	})
}

// programs returns the folders to put on PATH: the cached ones, or new ones from nix-shell when something is missing.
func programs(cache string, missing func() bool) ([]string, error) {
	cached := readCache(cache)
	dirs := needed(cached)
	if len(dirs) == 0 {
		if !missing() {
			return nil, nil
		}
		if _, err := exec.LookPath("nix-shell"); err != nil {
			return nil, nil // envs.CheckHost says what is missing and how to install it
		}
		fmt.Fprintln(os.Stderr, "vmgen: fetching QEMU and the other programs it needs with nix-shell (kept afterwards)...")
		c := exec.Command("nix-shell", append([]string{"-p"}, append(strings.Fields(Packages), "--run", `printf %s "$PATH"`)...)...)
		var said bytes.Buffer
		c.Stderr = io.MultiWriter(os.Stderr, &said)
		out, err := c.Output()
		if err != nil {
			return nil, explain(said.String())
		}
		if dirs = needed(strings.Split(string(out), ":")); len(dirs) == 0 {
			return nil, errors.New("nix-shell gave none of the programs vmgen needs")
		}
	}
	keep(cache+".roots", dirs)
	if !slices.Equal(cached, dirs) {
		_ = os.MkdirAll(filepath.Dir(cache), 0o755)
		if err := os.WriteFile(cache+".tmp", []byte(strings.Join(dirs, ":")), 0o644); err == nil {
			_ = os.Rename(cache+".tmp", cache)
		}
	}
	return dirs, nil
}

// needed picks the store folders that hold a program vmgen uses.
func needed(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if !strings.HasPrefix(d, storeDir+"/") || slices.Contains(out, d) {
			continue
		}
		if slices.ContainsFunc(slices.Concat(required, basics), func(p string) bool {
			st, err := os.Stat(filepath.Join(d, p))
			return err == nil && !st.IsDir()
		}) {
			out = append(out, d)
		}
	}
	return out
}

// keep makes the store paths of dirs garbage collector roots, as links in the folder roots. Without them everything
// still works until the next cleanup, so a failure here is not reported; the next run tries again.
func keep(roots string, dirs []string) {
	var want []string
	for _, d := range dirs {
		name, _, _ := strings.Cut(strings.TrimPrefix(d, storeDir+"/"), "/")
		if p := storeDir + "/" + name; !slices.Contains(want, p) {
			want = append(want, p)
		}
	}
	var have []string
	links, _ := os.ReadDir(roots)
	for _, l := range links {
		if p, err := os.Readlink(filepath.Join(roots, l.Name())); err == nil {
			have = append(have, p)
		}
	}
	slices.Sort(want)
	slices.Sort(have)
	if slices.Equal(want, have) {
		return
	}
	// links of older package lists would hold programs nobody uses any more
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(roots), "path-*.roots"))
	for _, d := range append(old, roots) {
		_ = os.RemoveAll(d)
	}
	if err := os.MkdirAll(roots, 0o755); err != nil {
		return
	}
	_ = exec.Command("nix-store", append([]string{"--add-root", filepath.Join(roots, "keep"), "--realise"}, want...)...).Run()
}

// explain turns what nix-shell printed into what to do about it.
func explain(said string) error {
	for _, l := range strings.Split(said, "\n") {
		if strings.Contains(l, "opening file '"+storeDir+"/") && strings.Contains(l, "No such file or directory") {
			return errors.New("Nix could not give vmgen the programs it needs: its database lists files that are gone from the disk\n" +
				"repair it, then try again: sudo nix-store --verify")
		}
	}
	return errors.New("Nix could not give vmgen the programs it needs (its message is above)\n" +
		"check the internet connection and the free disk space, then try again")
}
