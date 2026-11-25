package toolchain

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PinPath is the version file of one machine: $BASE/.tools/pins/MACHINE.toml. It lives in the shared store,
// outside every project folder, and a space sees it read-only as /opt/vmgen-tools/pins/MACHINE.toml.
func PinPath(base, machine string) string {
	return filepath.Join(ToolsDir(base), "pins", machine+".toml")
}

// ParsePins reads the [tools] lines of a pin file (name = "version").
func ParsePins(data string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok || strings.HasPrefix(strings.TrimSpace(k), "[") || strings.HasPrefix(strings.TrimSpace(k), "#") {
			continue
		}
		m[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return m
}

// RenderPins writes pins as a mise config, sorted so the file is deterministic.
func RenderPins(pins map[string]string) string {
	names := make([]string, 0, len(pins))
	for n := range pins {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("[tools]\n")
	for _, n := range names {
		fmt.Fprintf(&b, "%s = %q\n", n, pins[n])
	}
	return b.String()
}

// WritePins records the versions a machine uses (specs like node@22 or uv@latest after ResolveTools).
// Existing pins stay; a tool named again gets the new version. Only the pin file changes, never the store.
func WritePins(base, machine string, specs []string) error {
	p := PinPath(base, machine)
	pins := map[string]string{}
	if old, err := os.ReadFile(p); err == nil {
		pins = ParsePins(string(old))
	}
	for _, s := range ResolveTools(specs) {
		n, v, _ := strings.Cut(s, "@")
		if v == "" {
			v = "latest"
		}
		pins[n] = v
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(RenderPins(pins)), 0o644)
}
