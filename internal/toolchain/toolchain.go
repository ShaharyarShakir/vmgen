// Package toolchain manages shared precompiled toolchains and package caches for VMs and Spaces.
// It uses mise under the hood to install and maintain multi-language toolchains (Node, Go, Rust,
// Python, Zig, C/C++, Java, and arbitrary mise plugins) in a central host store ($BASE/.tools)
// and content-addressable package caches ($BASE/.cache) mounted into guest environments.
package toolchain

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"vmgen/internal/hostdeps"
	"vmgen/internal/nixenv"
)

// Presets maps common aliases to primary tool names and default versions.
var Presets = map[string][]string{
	"c":         {"clang", "cmake"},
	"cpp":       {"clang", "cmake"},
	"c++":       {"clang", "cmake"},
	"c/cpp":     {"clang", "cmake"},
	"clang":     {"clang", "cmake"},
	"zig":       {"zig@latest"},
	"node":      {"node@22"},
	"nodejs":    {"node@22"},
	"bun":       {"bun@latest"},
	"pnpm":      {"pnpm@latest"},
	"go":        {"go@latest"},
	"golang":    {"go@latest"},
	"rust":      {"rust@latest"},
	"c#":        {"dotnet@latest"},
	"dotnet":    {"dotnet@latest"},
	"csharp":    {"dotnet@latest"},
	"python":    {"uv@latest"},
	"py":        {"uv@latest"},
	"uv":        {"uv@latest"},
	"java":      {"java@21"},
	"fullstack": {"node@22", "pnpm@latest", "bun@latest", "go@latest", "uv@latest"},
	"web":       {"node@22", "pnpm@latest", "bun@latest"},
	"systems":   {"rust@latest", "clang", "cmake", "zig@latest"},
	"backend":   {"go@latest", "uv@latest"},
	"ai":        {"uv@latest"},
}

// ToolInfo represents an installed toolchain.
type ToolInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Active  bool   `json:"active"`
	Source  string `json:"source"`
	Path    string `json:"path"`
}

// ToolsDir returns the central store path for toolchains ($BASE/.tools).
func ToolsDir(base string) string {
	return filepath.Join(base, ".tools")
}

// CacheDir returns the shared content-addressable package cache root ($BASE/.cache).
func CacheDir(base string) string {
	return filepath.Join(base, ".cache")
}

// ShimsDir returns the directory containing guest-executable tool shims.
func ShimsDir(base string) string {
	return filepath.Join(ToolsDir(base), "shims")
}

// EnsureMise finds mise on PATH or bootstraps a standalone static binary into vmgen's tools dir.
func EnsureMise() (string, error) {
	nixenv.Ensure()
	if p, err := exec.LookPath("mise"); err == nil {
		return p, nil
	}

	// Check vmgen local tools directory
	localMise := filepath.Join(hostdeps.ToolsDir(), "bin", "mise")
	if st, err := os.Stat(localMise); err == nil && !st.IsDir() {
		return localMise, nil
	}

	// Bootstrap standalone static binary
	if err := os.MkdirAll(filepath.Dir(localMise), 0o755); err != nil {
		return "", fmt.Errorf("create tools dir: %w", err)
	}

	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		return "", fmt.Errorf("unsupported arch for mise: %s", arch)
	}
	url := fmt.Sprintf("https://mise.jdx.dev/mise-latest-linux-%s", arch)
	if arch == "amd64" {
		url = "https://mise.jdx.dev/mise-latest-linux-x64"
	}

	resp, err := http.Get(url)
	if err != nil {
		return "", fmt.Errorf("download mise from %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download mise failed with HTTP %d", resp.StatusCode)
	}

	tmpFile := localMise + ".tmp"
	f, err := os.OpenFile(tmpFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", fmt.Errorf("create temp mise: %w", err)
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		_ = os.Remove(tmpFile)
		return "", fmt.Errorf("write mise binary: %w", err)
	}
	f.Close()

	if err := os.Rename(tmpFile, localMise); err != nil {
		return "", fmt.Errorf("install mise binary: %w", err)
	}

	return localMise, nil
}

// MiseCmd creates an exec.Cmd preconfigured for the isolated $BASE/.tools environment.
func MiseCmd(base string, args ...string) (*exec.Cmd, error) {
	miseBin, err := EnsureMise()
	if err != nil {
		return nil, err
	}

	toolsDir := ToolsDir(base)
	cacheDir := filepath.Join(CacheDir(base), "mise")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}

	distServer := os.Getenv("RUSTUP_DIST_SERVER")
	if distServer == "" {
		distServer = "https://mirrors.ustc.edu.cn/rust-static"
	}
	updateRoot := os.Getenv("RUSTUP_UPDATE_ROOT")
	if updateRoot == "" {
		updateRoot = "https://mirrors.ustc.edu.cn/rust-static/rustup"
	}

	rustupHome := filepath.Join(toolsDir, "rustup")
	cargoHome := filepath.Join(toolsDir, "cargo")
	_ = os.MkdirAll(rustupHome, 0o755)
	_ = os.MkdirAll(cargoHome, 0o755)

	cleanEnv := make([]string, 0, len(os.Environ()))
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "PATH=") {
			parts := strings.Split(strings.TrimPrefix(e, "PATH="), ":")
			var cleanParts []string
			for _, p := range parts {
				if strings.Contains(p, ".cargo/bin") || strings.Contains(p, ".rustup") {
					continue
				}
				cleanParts = append(cleanParts, p)
			}
			cleanEnv = append(cleanEnv, "PATH="+strings.Join(cleanParts, ":"))
		} else if !strings.HasPrefix(e, "RUSTUP_HOME=") && !strings.HasPrefix(e, "CARGO_HOME=") {
			cleanEnv = append(cleanEnv, e)
		}
	}

	cmd := exec.Command(miseBin, args...)
	cmd.Env = append(cleanEnv,
		"MISE_DATA_DIR="+toolsDir,
		"MISE_CONFIG_DIR="+toolsDir,
		"MISE_CACHE_DIR="+cacheDir,
		"RUSTUP_HOME="+rustupHome,
		"CARGO_HOME="+cargoHome,
		"RUSTUP_DIST_SERVER="+distServer,
		"RUSTUP_UPDATE_ROOT="+updateRoot,
		"MISE_YES=1",
		"MISE_EXPERIMENTAL=1",
		"MISE_NODE_COMPILE=false",
		// prebuilt Python (python-build-standalone); compiling needs build headers on this computer
		"MISE_PYTHON_COMPILE=false",
	)
	return cmd, nil
}

// CacheMount is where a machine sees the shared cache folder ($BASE/.cache on the host).
const CacheMount = "/var/cache/vmgen"

// CacheEnv lists the variables that point each tool at the shared cache, so every space reuses
// downloads: Dir is the folder under the cache, Path what the variable is set to (inside a machine).
// This is the single list: the base profile, a space's profile, its code-server unit and the guest
// mount script all build their lines from it. crux reads CRUX_CACHE_DIR (sources) and
// CRUX_REGISTRIES_DIR (registry checkouts).
var CacheEnv = []struct{ Key, Dir, Path string }{
	{"PNPM_HOME", "pnpm", CacheMount + "/pnpm"},
	{"CARGO_HOME", "cargo", CacheMount + "/cargo"},
	{"GOMODCACHE", "go/pkg/mod", CacheMount + "/go/pkg/mod"},
	{"UV_CACHE_DIR", "uv", CacheMount + "/uv"},
	{"ZIG_GLOBAL_CACHE_DIR", "zig", CacheMount + "/zig"},
	{"CRUX_CACHE_DIR", "crux/cache", CacheMount + "/crux/cache"},
	{"CRUX_REGISTRIES_DIR", "crux/registries", CacheMount + "/crux/registries"},
	{"PLATFORMIO_CORE_DIR", "platformio", CacheMount + "/platformio"},
}

// CacheExports returns one `export KEY="PATH"` line per cache variable, each starting with indent.
func CacheExports(indent string) string {
	var b strings.Builder
	for _, e := range CacheEnv {
		fmt.Fprintf(&b, "%sexport %s=%q\n", indent, e.Key, e.Path)
	}
	return b.String()
}

// CacheUnitLines returns the same variables as systemd `Environment=` lines.
func CacheUnitLines() string {
	var b strings.Builder
	for _, e := range CacheEnv {
		fmt.Fprintf(&b, "Environment=%s=%s\n", e.Key, e.Path)
	}
	return b.String()
}

// EnsureCaches creates the package cache directories for Node, Cargo, Go, uv, and Zig.
func EnsureCaches(base string) error {
	caches := []string{
		filepath.Join(CacheDir(base), "cargo", "registry"),
		filepath.Join(CacheDir(base), "go", "pkg", "mod"),
	}
	for _, e := range CacheEnv {
		caches = append(caches, filepath.Join(CacheDir(base), filepath.FromSlash(e.Dir)))
	}
	for _, c := range caches {
		if err := os.MkdirAll(c, 0o777); err != nil {
			return fmt.Errorf("create cache %s: %w", c, err)
		}
	}
	return nil
}

// ResolveTools expands user tool inputs (e.g. "c", "cpp", "zig", "node", "go@1.22", "fullstack") into exact mise tool specs.
func ResolveTools(input []string) []string {
	var resolved []string
	seen := make(map[string]bool)
	add := func(item string) {
		if !seen[item] {
			seen[item] = true
			resolved = append(resolved, item)
		}
	}

	for _, item := range input {
		for _, part := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ' ' }) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			parts := strings.SplitN(part, "@", 2)
			name := strings.ToLower(parts[0])
			ver := ""
			if len(parts) == 2 {
				ver = parts[1]
			}

			if presets, ok := Presets[name]; ok {
				for _, p := range presets {
					pParts := strings.SplitN(p, "@", 2)
					pName := pParts[0]
					pVer := "latest"
					if len(pParts) == 2 {
						pVer = pParts[1]
					}
					if ver != "" {
						pVer = ver
					}
					add(fmt.Sprintf("%s@%s", pName, pVer))
				}
			} else {
				if ver != "" {
					add(fmt.Sprintf("%s@%s", name, ver))
				} else {
					add(fmt.Sprintf("%s@latest", name))
				}
			}
		}
	}
	return resolved
}

// Install downloads and installs the requested toolchains into $BASE/.tools using mise.
func Install(base string, tools []string, stdout, stderr io.Writer) error {
	resolved := ResolveTools(tools)
	if len(resolved) == 0 {
		return fmt.Errorf("no tools specified")
	}

	if err := EnsureCaches(base); err != nil {
		return err
	}

	args := append([]string{"use", "-g"}, resolved...)
	cmd, err := MiseCmd(base, args...)
	if err != nil {
		return err
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise install %s: %w", strings.Join(resolved, " "), err)
	}

	// Reshim so all binaries in $BASE/.tools/shims/ are updated
	reshimCmd, err := MiseCmd(base, "reshim")
	if err == nil {
		_ = reshimCmd.Run()
	}

	// Make shims portable/relative and ensure C/C++ helper wrapper shims
	fixShims(base)

	return nil
}

// EnsureStoreMise ensures a standalone static Linux binary of mise is available in $BASE/.tools/bin/mise.
func EnsureStoreMise(base string) (string, error) {
	toolsDir := ToolsDir(base)
	binDir := filepath.Join(toolsDir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	storeMise := filepath.Join(binDir, "mise")
	if st, err := os.Stat(storeMise); err == nil && !st.IsDir() {
		return storeMise, nil
	}

	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		return "", fmt.Errorf("unsupported arch for mise: %s", arch)
	}
	url := fmt.Sprintf("https://mise.jdx.dev/mise-latest-linux-%s", arch)
	if arch == "amd64" {
		url = "https://mise.jdx.dev/mise-latest-linux-x64"
	}

	resp, err := http.Get(url)
	if err != nil {
		return "", fmt.Errorf("download mise from %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download mise failed with HTTP %d", resp.StatusCode)
	}

	tmpFile := storeMise + ".tmp"
	f, err := os.OpenFile(tmpFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", fmt.Errorf("create temp mise: %w", err)
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		_ = os.Remove(tmpFile)
		return "", fmt.Errorf("write mise binary: %w", err)
	}
	f.Close()

	if err := os.Rename(tmpFile, storeMise); err != nil {
		return "", fmt.Errorf("install mise binary: %w", err)
	}

	return storeMise, nil
}

// fixShims makes all shims in $BASE/.tools/shims position-independent (relative symlinks to ../bin/mise)
// and ensures a standalone static mise binary is in $BASE/.tools/bin/mise for guest VMs and containers.
func fixShims(base string) {
	_, _ = EnsureStoreMise(base)
	shimsDir := ShimsDir(base)
	entries, err := os.ReadDir(shimsDir)
	if err != nil {
		return
	}

	for _, e := range entries {
		p := filepath.Join(shimsDir, e.Name())
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err == nil && target != "../bin/mise" && (strings.HasSuffix(target, "/mise") || strings.HasPrefix(target, "/")) {
				_ = os.Remove(p)
				_ = os.Symlink("../bin/mise", p)
			}
		}
	}

	ensureCppShims(base)
	fixCondaAndMiseBins(base)
	fixRustToolchain(base)
}

func fixCondaAndMiseBins(base string) {
	installsDir := filepath.Join(ToolsDir(base), "installs")
	_ = filepath.Walk(installsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return nil
			}
			if filepath.IsAbs(target) && strings.HasPrefix(target, ToolsDir(base)) {
				rel, err := filepath.Rel(filepath.Dir(path), target)
				if err == nil {
					_ = os.Remove(path)
					_ = os.Symlink(rel, path)
				}
			}
		}
		return nil
	})
}

func fixRustToolchain(base string) {
	rustDir := filepath.Join(ToolsDir(base), "installs", "rust")
	entries, err := os.ReadDir(rustDir)
	if err != nil {
		return
	}

	var candidateToolchain string
	toolchainDirs := []string{
		filepath.Join(ToolsDir(base), "rustup", "toolchains"),
	}
	if h, err := os.UserHomeDir(); err == nil {
		toolchainDirs = append(toolchainDirs, filepath.Join(h, ".rustup", "toolchains"))
	}
	for _, tcDir := range toolchainDirs {
		tcEntries, err := os.ReadDir(tcDir)
		if err == nil {
			for _, tce := range tcEntries {
				if tce.IsDir() && strings.Contains(tce.Name(), "unknown-linux-gnu") {
					candidateToolchain = filepath.Join(tcDir, tce.Name())
					break
				}
			}
		}
		if candidateToolchain != "" {
			break
		}
	}

	for _, e := range entries {
		name := e.Name()
		if name == "latest" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(rustDir, name)
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		isBrokenOrHostSymlink := false
		if fi.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil || !filepath.IsAbs(target) && !strings.HasPrefix(target, ".") {
				isBrokenOrHostSymlink = true
			} else if filepath.IsAbs(target) {
				isBrokenOrHostSymlink = true
			}
		} else if fi.IsDir() {
			if _, err := os.Stat(filepath.Join(p, "bin", "cargo")); err != nil {
				isBrokenOrHostSymlink = true
			}
		}

		if isBrokenOrHostSymlink && candidateToolchain != "" {
			_ = os.RemoveAll(p)
			copyDir(candidateToolchain, p)
		}
	}
}

func copyDir(src, dst string) {
	_ = filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return nil
		}
		t := filepath.Join(dst, rel)
		if fi.IsDir() {
			_ = os.MkdirAll(t, fi.Mode()&os.ModePerm)
			return nil
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err == nil {
				_ = os.Symlink(target, t)
			}
			return nil
		}
		sf, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer sf.Close()
		_ = os.MkdirAll(filepath.Dir(t), 0o755)
		df, err := os.OpenFile(t, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode()&os.ModePerm)
		if err != nil {
			return nil
		}
		defer df.Close()
		_, _ = io.Copy(df, sf)
		return nil
	})
}

// ensureCppShims creates convenience symlinks/wrappers for cc, c++, gcc, g++ if clang or zig is installed.
func ensureCppShims(base string) {
	shims := ShimsDir(base)
	if _, err := os.Stat(shims); err != nil {
		return
	}

	clangPath := filepath.Join(shims, "clang")
	zigPath := filepath.Join(shims, "zig")

	hasClang := false
	if _, err := os.Stat(clangPath); err == nil {
		hasClang = true
	}
	hasZig := false
	if _, err := os.Stat(zigPath); err == nil {
		hasZig = true
	}

	if hasClang {
		for target, src := range map[string]string{
			"cc":  "clang",
			"c++": "clang++",
			"gcc": "clang",
			"g++": "clang++",
		} {
			dest := filepath.Join(shims, target)
			_ = os.Remove(dest)
			_ = os.Symlink(src, dest)
		}
	} else if hasZig {
		// Provide wrapper scripts calling zig cc and zig c++
		for target, mode := range map[string]string{
			"cc":  "cc",
			"c++": "c++",
			"gcc": "cc",
			"g++": "c++",
		} {
			dest := filepath.Join(shims, target)
			script := fmt.Sprintf("#!/bin/sh\nDIR=\"$(cd \"$(dirname \"$0\")\" && pwd)\"\nexec \"$DIR/zig\" %s \"$@\"\n", mode)
			_ = os.Remove(dest)
			_ = os.WriteFile(dest, []byte(script), 0o755)
		}
	}
}

// List inspects $BASE/.tools to enumerate all installed toolchains.
func List(base string) ([]ToolInfo, error) {
	cmd, err := MiseCmd(base, "ls", "--json")
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("mise ls: %w", err)
	}

	var data map[string][]struct {
		Version string `json:"version"`
		Active  bool   `json:"active"`
		Source  struct {
			Type string `json:"type"`
			Path string `json:"path"`
		} `json:"source"`
		InstallPath string `json:"install_path"`
	}

	if err := json.Unmarshal(out, &data); err != nil {
		return nil, fmt.Errorf("parse mise json output: %w", err)
	}

	var tools []ToolInfo
	for name, versions := range data {
		for _, v := range versions {
			tools = append(tools, ToolInfo{
				Name:    name,
				Version: v.Version,
				Active:  v.Active,
				Source:  v.Source.Type,
				Path:    v.InstallPath,
			})
		}
	}
	return tools, nil
}

// Uninstall removes specific toolchains from $BASE/.tools.
func Uninstall(base string, tools []string, stdout, stderr io.Writer) error {
	args := append([]string{"uninstall"}, tools...)
	cmd, err := MiseCmd(base, args...)
	if err != nil {
		return err
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise uninstall: %w", err)
	}

	reshimCmd, err := MiseCmd(base, "reshim")
	if err == nil {
		_ = reshimCmd.Run()
	}
	fixShims(base)
	return nil
}

// Upgrade updates all installed toolchains in $BASE/.tools to latest matching versions.
func Upgrade(base string, stdout, stderr io.Writer) error {
	cmd, err := MiseCmd(base, "upgrade")
	if err != nil {
		return err
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise upgrade: %w", err)
	}

	reshimCmd, err := MiseCmd(base, "reshim")
	if err == nil {
		_ = reshimCmd.Run()
	}
	fixShims(base)
	return nil
}

// Prune cleans up old unused versions from $BASE/.tools.
func Prune(base string, stdout, stderr io.Writer) error {
	cmd, err := MiseCmd(base, "prune")
	if err != nil {
		return err
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise prune: %w", err)
	}
	return nil
}
