// Package settings holds vmgen's few settings: ~/.config/vmgen/settings.json, overridable by VMGEN_<KEY> environment variables.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Def describes one setting.
type Def struct {
	Key, Default, Check, Help string
}

// Defs is every setting, in display order.
var Defs = []Def{
	{"default_cpus", "2", `^[1-9][0-9]?$`, "CPUs pre-filled in the create form"},
	{"default_ram", "4G", `^[0-9]+[MG]$`, "RAM pre-filled in the create form"},
	{"default_disk", "20G", `^[0-9]+[MGT]$`, "disk pre-filled in the create form"},
	{"default_idle", "", `^([1-9][0-9]*)?$`, "idle-stop minutes pre-filled in the create form (empty = off)"},
	{"services_engine", "podman", `^(podman|docker)$`, "container engine for space services (postgres, redis...) in the hub"},
	{"web_spaces_readonly", "1", `^(0|1)$`, "1 = the web page for spaces only shows things (the CLI changes them); 0 = also start, stop, remove and install from the page"},
	{"ghostboard_dir", "", `^(/[A-Za-z0-9._/@+-]+)?$`, "a built Ghostboard checkout (pnpm build done); used by 'vmgen space new --kind mcu' and 'vmgen mcu'. GHOSTBOARD_DIR overrides it"},
	{"sudo", "auto", `^[A-Za-z0-9_./-]+$`, "tool for the few host steps that need root: auto (sudo, doas, run0), none, or a program name"},
}

// File is the settings file path.
func File() string {
	if v := os.Getenv("VMGEN_SETTINGS"); v != "" {
		return v
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		h, _ := os.UserHomeDir()
		cfg = filepath.Join(h, ".config")
	}
	return filepath.Join(cfg, "vmgen", "settings.json")
}

// Lookup finds a setting definition.
func Lookup(key string) (Def, bool) {
	for _, d := range Defs {
		if d.Key == key {
			return d, true
		}
	}
	return Def{}, false
}

func readFile() map[string]any {
	m := map[string]any{}
	if b, err := os.ReadFile(File()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// Get returns a setting: the environment wins, then the file, then the default. ok is false for an unknown key.
func Get(key string) (string, bool) {
	d, ok := Lookup(key)
	if !ok {
		return "", false
	}
	if v := os.Getenv("VMGEN_" + strings.ToUpper(key)); v != "" {
		return v, true
	}
	if v, ok := readFile()[key]; ok {
		if s := fmt.Sprint(v); s != "" {
			return s, true
		}
	}
	return d.Default, true
}

// Set saves a value (empty = back to the default) after checking it.
func Set(key, value string) error {
	d, ok := Lookup(key)
	if !ok {
		return fmt.Errorf("unknown setting '%s' (see: vmgen config)", key)
	}
	if value != "" && !regexp.MustCompile(d.Check).MatchString(value) {
		return fmt.Errorf("bad value for %s: %s (%s)", key, value, d.Help)
	}
	m := readFile()
	if value == "" {
		delete(m, key)
	} else {
		m[key] = value
	}
	if err := os.MkdirAll(filepath.Dir(File()), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	tmp := File() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, File())
}

// SpacesReadOnly reports whether the web page for spaces is monitoring-only (the default).
func SpacesReadOnly() bool {
	v, _ := Get("web_spaces_readonly")
	return v != "0"
}
