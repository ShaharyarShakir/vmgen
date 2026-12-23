package envs

// Every machine keeps the exact versions of its tools: "node@22" is looked up once, when it is added, and
// stays that version until vmgen upgrade. The store is shared, and its "22" and "latest" move.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/toolchain"
)

// miseSpec is what mise is asked: the exact version when it is known. "rust@stable" is a name of rustup's
// that mise cannot turn into a version; its "latest" is the same release.
func miseSpec(spec string, pins map[string]string) string {
	n, v := splitSpec(spec)
	if p := pins[spec]; p != "" {
		v = p
	} else if n == "rust" && v == "stable" {
		v = "latest"
	}
	return n + "@" + v
}

func miseSpecs(specs []string, pins map[string]string) []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = miseSpec(s, pins)
	}
	return out
}

var hasDigit = regexp.MustCompile(`[0-9]`)

// exactVersion says no to names that move, such as nightly.
func exactVersion(v string) bool { return versionRE.MatchString(v) && hasDigit.MatchString(v) }

// currentVersions reads `mise ls --current --json`.
func currentVersions(js string) (map[string]string, error) {
	var all map[string][]struct {
		Version string `json:"version"`
		Active  bool   `json:"active"`
	}
	if err := json.Unmarshal([]byte(js), &all); err != nil {
		return nil, fmt.Errorf("mise ls: %w", err)
	}
	out := map[string]string{}
	for name, list := range all {
		for _, t := range list {
			if t.Active && exactVersion(t.Version) {
				out[name] = t.Version
			}
		}
	}
	return out, nil
}

// miseIn runs mise with one config and nothing else: an empty folder, so no mise.toml of whatever folder vmgen
// was started in takes part.
func miseIn(base, cfg string, stdout, stderr io.Writer, args ...string) error {
	empty, err := os.MkdirTemp("", "vmgen-mise-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(empty)
	c, err := toolchain.MiseCmd(base, args...)
	if err != nil {
		return err
	}
	c.Dir = empty
	c.Env = append(c.Env, "MISE_GLOBAL_CONFIG_FILE="+cfg, "MISE_TRUSTED_CONFIG_PATHS="+cfg)
	c.Stdout, c.Stderr = stdout, stderr
	return c.Run()
}

// newestPins looks up the newest version of everything asked for.
func newestPins(base string, specs []string, out io.Writer) (map[string]string, error) {
	pins := map[string]string{}
	for _, s := range specs {
		var b strings.Builder
		if err := miseIn(base, "/dev/null", &b, out, "latest", miseSpec(s, nil)); err != nil {
			return nil, fmt.Errorf("looking up %s: %w", s, err)
		}
		if v := strings.TrimSpace(b.String()); exactVersion(v) {
			pins[s] = v
		}
	}
	return pins, nil
}

// checksums returns the published checksum of each tool's download, by NAME@VERSION. Looking them up
// downloads some tools again, so they are kept. One without a checksum (rust, which rustup checks by itself) is
// left out.
func checksums(base string, specs []string, out io.Writer) map[string]string {
	file := filepath.Join(toolchain.ToolsDir(base), "envs", ".checksums.json")
	known := map[string]string{}
	if b, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(b, &known)
	}
	var ask []string
	for _, s := range specs {
		if _, ok := known[s]; !ok && exactVersion(s[strings.LastIndex(s, "@")+1:]) {
			ask = append(ask, s)
		}
	}
	if len(ask) == 0 {
		return known
	}
	fmt.Fprintf(out, "looking up the checksums of %s\n", strings.Join(ask, " "))
	dir, err := os.MkdirTemp("", "vmgen-lock-*")
	if err != nil {
		return known
	}
	defer os.RemoveAll(dir)
	cfg := filepath.Join(dir, "config.toml")
	var log strings.Builder
	if err = os.WriteFile(cfg, []byte(renderToolConfig(ask)), 0o600); err == nil {
		err = miseIn(base, cfg, &log, &log, "lock", "--global", "--platform", platform)
	}
	b, rerr := os.ReadFile(filepath.Join(dir, "mise.lock"))
	if err != nil || rerr != nil {
		fmt.Fprintf(out, "note: could not look up checksums now (%v)\n", firstError(err, rerr))
		return known
	}
	found := miseLockSums(string(b))
	for _, s := range ask {
		known[s] = found[s]
	}
	if b, err := json.MarshalIndent(known, "", "  "); err == nil {
		_ = writeAtomic(file, b)
	}
	return known
}

func firstError(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

var (
	lockName = regexp.MustCompile(`^\[\[tools\.(?:"([^"]+)"|([A-Za-z0-9_-]+))\]\]$`)
	lockPlat = regexp.MustCompile(`^\[tools\..*\."?platforms\.` + platform + `"?\]$`)
	lockLine = regexp.MustCompile(`^(version|checksum) = "([^"]*)"$`)
)

// miseLockSums reads the few lines vmgen needs of a mise.lock: NAME@VERSION to checksum.
func miseLockSums(text string) map[string]string {
	out := map[string]string{}
	name, version, here := "", "", false
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if m := lockName.FindStringSubmatch(l); m != nil {
			name, version, here = m[1]+m[2], "", false
			continue
		}
		if strings.HasPrefix(l, "[") {
			here = lockPlat.MatchString(l)
			continue
		}
		m := lockLine.FindStringSubmatch(l)
		switch {
		case m == nil:
		case m[1] == "version" && version == "":
			version = m[2]
		case m[1] == "checksum" && here && checksumRE.MatchString(m[2]):
			out[name+"@"+version] = m[2]
		}
	}
	return out
}

// toolsGone reports whether a folder the machine has in its PATH is no longer in the store, because
// vmgen tools rm or update took that version away.
func (e *Env) toolsGone(base string) bool {
	b, _ := os.ReadFile(filepath.Join(e.guestDir(base), "environment"))
	for _, l := range strings.Split(string(b), "\n") {
		p, ok := strings.CutPrefix(l, `PATH="`)
		if !ok {
			continue
		}
		for _, d := range strings.Split(strings.TrimSuffix(p, `"`), ":") {
			if in, ok := strings.CutPrefix(d, ToolsMount+"/"); ok {
				if _, err := os.Stat(filepath.Join(toolchain.ToolsDir(base), in)); err != nil {
					return true
				}
			}
		}
	}
	return false
}
