package envs

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"vmgen/internal/toolchain"
)

// ToolsMount is where a machine sees the shared tool store ($BASE/.tools), read-only.
const ToolsMount = "/opt/vmgen-tools"

// guestPath is what a machine has after its tools.
const guestPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// toolConfig is the mise config of one environment. It is kept in the store (not in the project folder),
// so mise can install exactly these versions and tell their paths.
func toolConfig(base, name string) string {
	return filepath.Join(toolchain.ToolsDir(base), "envs", name+".toml")
}

func splitSpec(spec string) (string, string) {
	i := strings.LastIndex(spec, "@")
	if i <= 0 {
		return spec, "latest"
	}
	return spec[:i], spec[i+1:]
}

func renderToolConfig(specs []string) string {
	var b strings.Builder
	b.WriteString("# written by vmgen; one environment's tools\n[tools]\n")
	for _, s := range specs {
		n, v := splitSpec(s)
		fmt.Fprintf(&b, "%q = %q\n", n, v)
	}
	return b.String()
}

// installTools installs the environment's tools into the shared store (nothing happens for ones already
// there) and returns the variables the machine needs to use them. Exact versions it finds go into pins.
func installTools(base, name string, specs []string, pins map[string]string, out io.Writer) (map[string]string, error) {
	if len(specs) == 0 {
		return map[string]string{}, nil
	}
	cfg := toolConfig(base, name)
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		return nil, err
	}
	write := func() error { return os.WriteFile(cfg, []byte(renderToolConfig(miseSpecs(specs, pins))), 0o644) }
	if err := write(); err != nil {
		return nil, err
	}
	if err := toolchain.EnsureCaches(base); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "tools: %s\n", strings.Join(miseSpecs(specs, pins), " "))
	if err := miseIn(base, cfg, out, out, "install"); err != nil {
		return nil, fmt.Errorf("mise install failed: %w", err)
	}
	var ls, js strings.Builder
	if err := miseIn(base, cfg, &ls, out, "ls", "--current", "--json"); err != nil {
		return nil, fmt.Errorf("mise ls failed: %w", err)
	}
	now, err := currentVersions(ls.String())
	if err != nil {
		return nil, err
	}
	for _, s := range specs {
		if v := now[toolName(s)]; v != "" && pins[s] == "" {
			pins[s] = v
		}
	}
	// the paths below must be those of the exact versions, not of "22" or "latest"
	if err := write(); err != nil {
		return nil, err
	}
	if err := miseIn(base, cfg, &js, out, "env", "--json"); err != nil {
		return nil, fmt.Errorf("mise env failed: %w", err)
	}
	vars := map[string]string{}
	if err := json.Unmarshal([]byte(js.String()), &vars); err != nil {
		return nil, fmt.Errorf("mise env: %w", err)
	}
	return guestVars(toolchain.ToolsDir(base), vars), nil
}

// guestVars keeps the variables that point into the store and rewrites them to the machine's path.
// PATH keeps only store folders; the rest of the machine's PATH is added when the profile is written.
func guestVars(store string, vars map[string]string) map[string]string {
	stores := []string{filepath.Clean(store)}
	if r, err := filepath.EvalSymlinks(store); err == nil && r != stores[0] {
		stores = append(stores, r)
	}
	rewrite := func(p string) (string, bool) {
		for _, s := range stores {
			if p == s || strings.HasPrefix(p, s+"/") {
				return ToolsMount + strings.TrimPrefix(p, s), true
			}
		}
		if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
			for _, s := range stores {
				if r == s || strings.HasPrefix(r, s+"/") {
					return ToolsMount + strings.TrimPrefix(r, s), true
				}
			}
		}
		return "", false
	}
	out := map[string]string{}
	var path []string
	for _, p := range strings.Split(vars["PATH"], ":") {
		if g, ok := rewrite(p); ok {
			path = append(path, g)
		}
	}
	out["PATH"] = strings.Join(path, ":")
	for k, v := range vars {
		if k == "PATH" || strings.HasPrefix(k, "MISE_") {
			continue
		}
		if k == "RUSTUP_TOOLCHAIN" {
			out[k] = v
			continue
		}
		var parts []string
		ok := false
		for _, p := range strings.Split(v, ":") {
			if g, hit := rewrite(p); hit {
				parts, ok = append(parts, g), true
			} else {
				parts = append(parts, p)
			}
		}
		if ok {
			out[k] = strings.Join(parts, ":")
		}
	}
	return out
}

var plainValue = func(s string) bool { return !strings.ContainsAny(s, "\n\"'`$\\") }

// guestFiles renders /etc/environment (read by every login, also `ssh host cmd`) and the profile script
// (Debian's /etc/profile resets PATH, so login shells set it again).
// home is the user's home inside; rustup gets a writable folder there (see rustupLinks).
func guestFiles(tools map[string]string, home string) (environment, profile string, err error) {
	vars := map[string]string{}
	for k, v := range tools {
		vars[k] = v
	}
	rustup := vars["RUSTUP_HOME"] != ""
	if rustup {
		vars["RUSTUP_HOME"] = home + "/.rustup"
	}
	// programs a project installs stay in its machine; homeLinks shares cargo's and pnpm's downloads
	vars["CARGO_HOME"], vars["PNPM_HOME"] = home+"/.cargo", home+"/.local/share/pnpm"
	if vars["DENO_INSTALL_ROOT"] != "" { // for "deno install -g"; mise's is in the read-only store
		vars["DENO_INSTALL_ROOT"] = home + "/.local"
	}
	// the other downloads go to the shared cache
	for _, c := range toolchain.CacheEnv {
		vars[c.Key] = c.Path
	}
	// the cache is its own mount, so uv can never hardlink from it and warns at every install
	vars["UV_LINK_MODE"] = "copy"
	path := guestPath
	if p := tools["PATH"]; p != "" {
		path = p + ":" + path
	}
	// ~/.local/bin last: `pip install --user` (pipenv, poetry, ...) puts its programs there
	if strings.Contains(path, ToolsMount+"/installs/ruby/") {
		// gem and bundle would install into the read-only store; Ruby still finds its own gems there
		vars["GEM_HOME"] = home + "/.gem"
		path = vars["GEM_HOME"] + "/bin:" + path
	}
	vars["PATH"] = vars["CARGO_HOME"] + "/bin:" + vars["PNPM_HOME"] + ":" + path + ":" + home + "/.local/bin"
	keys := make([]string, 0, len(vars))
	for k := range vars {
		if !strings.ContainsAny(k, "= \n") && plainValue(vars[k]) {
			keys = append(keys, k)
		} else {
			return "", "", fmt.Errorf("tool variable %q has characters vmgen does not pass on", k)
		}
	}
	sort.Strings(keys)
	var env, prof strings.Builder
	prof.WriteString(profileHead + waitShares)
	for _, k := range keys {
		fmt.Fprintf(&env, "%s=\"%s\"\n", k, vars[k])
		fmt.Fprintf(&prof, "export %s=\"%s\"\n", k, vars[k])
	}
	if rustup {
		prof.WriteString(rustupLinks)
	}
	if vars["GEM_HOME"] != "" {
		prof.WriteString(rubyFixes)
	}
	prof.WriteString(homeLinks)
	return env.String(), prof.String(), nil
}

// rubyFixes: mise's Ruby runs "mise reshim" after every gem it installs and fails when there is no mise. This does
// nothing instead. It is last in PATH, and a real mise installed by the user replaces it.
// The .gemrc: programs of gems otherwise look for ruby in their own folder, which is right only in the store.
const rubyFixes = `[ -e ~/.gemrc ] || echo 'gem: --env-shebang' > ~/.gemrc
if ! command -v mise >/dev/null; then
  mkdir -p ~/.local/bin
  printf '%s\n' '#!/bin/sh' '[ "$1" = reshim ] && exit 0' \
    'echo "no mise in here: add tools with vmgen set NAME --with TOOL on your computer" >&2; exit 1' > ~/.local/bin/mise
  chmod +x ~/.local/bin/mise
fi
`

// rustupLinks gives rustup a writable home whose toolchains are links into the read-only store, so tools that
// add a toolchain of their own (Solana's cargo build-sbf, `rustup toolchain link`) can, and the store stays shared.
const rustupLinks = `if [ -d ` + ToolsMount + `/rustup/toolchains ] && [ -n "$RUSTUP_HOME" ]; then
  mkdir -p "$RUSTUP_HOME/toolchains" "$RUSTUP_HOME/update-hashes"
  for t in ` + ToolsMount + `/rustup/toolchains/*; do
    [ -e "$RUSTUP_HOME/toolchains/${t##*/}" ] || ln -s "$t" "$RUSTUP_HOME/toolchains/"
  done
  [ -f "$RUSTUP_HOME/settings.toml" ] || cp ` + ToolsMount + `/rustup/settings.toml "$RUSTUP_HOME/" 2>/dev/null
fi
`
