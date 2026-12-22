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
// there) and returns the variables the machine needs to use them.
func installTools(base, name string, specs []string, out io.Writer) (map[string]string, error) {
	if len(specs) == 0 {
		return map[string]string{}, nil
	}
	cfg := toolConfig(base, name)
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(cfg, []byte(renderToolConfig(specs)), 0o644); err != nil {
		return nil, err
	}
	if err := toolchain.EnsureCaches(base); err != nil {
		return nil, err
	}
	// an empty folder, so no mise.toml of whatever folder vmgen was started in takes part
	empty, err := os.MkdirTemp("", "vmgen-mise-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(empty)
	run := func(stdout io.Writer, args ...string) error {
		c, err := toolchain.MiseCmd(base, args...)
		if err != nil {
			return err
		}
		c.Dir = empty
		c.Env = append(c.Env, "MISE_GLOBAL_CONFIG_FILE="+cfg, "MISE_TRUSTED_CONFIG_PATHS="+cfg)
		c.Stdout, c.Stderr = stdout, out
		return c.Run()
	}
	fmt.Fprintf(out, "tools: %s\n", strings.Join(specs, " "))
	if err := run(out, "install"); err != nil {
		return nil, fmt.Errorf("mise install failed: %w", err)
	}
	var js strings.Builder
	if err := run(&js, "env", "--json"); err != nil {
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
	// downloads go to the shared cache; cargo's own folder must be writable, so it is there too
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
	vars["PATH"] = toolchain.CacheMount + "/cargo/bin:" + toolchain.CacheMount + "/pnpm:" + path + ":" + home + "/.local/bin"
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
	prof.WriteString("# written by vmgen\n")
	for _, k := range keys {
		fmt.Fprintf(&env, "%s=\"%s\"\n", k, vars[k])
		fmt.Fprintf(&prof, "export %s=\"%s\"\n", k, vars[k])
	}
	if rustup {
		prof.WriteString(rustupLinks)
	}
	prof.WriteString(sharedHomeCaches)
	return env.String(), prof.String(), nil
}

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

// sharedHomeCaches points tools that only know a folder in $HOME at the shared cache, so their big downloads
// happen once for all environments (Solana's platform-tools are about 1 GB).
const sharedHomeCaches = `for d in solana; do
  if [ ! -e "$HOME/.cache/$d" ] && [ -w ` + "/var/cache/vmgen" + ` ]; then
    mkdir -p "$HOME/.cache" "/var/cache/vmgen/$d" && ln -s "/var/cache/vmgen/$d" "$HOME/.cache/$d"
  fi
done
`
