package cli

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"vmgen/internal/envs"
)

// Files only: that the numbers of a running machine are right was checked by hand on a real one.

// fields are the names in a JSON object, sorted.
func fields(t *testing.T, v any) []string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var out []string
	for k, v := range m {
		if v == nil && k != "snapshots" {
			t.Errorf("%s is null", k)
		}
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Scripts depend on these names, which the scripts page lists: add to them, never rename or remove.
func TestJSONFieldsStay(t *testing.T) {
	base := t.TempDir()
	e := &envs.Env{Name: "web", Folder: "/p"}
	ls := []string{"folder", "git", "name", "ports", "reason", "ssh", "state", "try", "with"}
	if got := fields(t, listedOf(base, e)); !slices.Equal(got, ls) {
		t.Errorf("ls: %v", got)
	}
	d, _ := detailedOf(base, e)
	info := append(slices.Clone(ls), "allow", "base", "cache_bytes", "cpus", "created", "disk_bytes", "extensions",
		"file_changed", "idle_minutes", "memory_mib", "packages", "repo", "services", "sites", "snapshots", "tools", "variables")
	slices.Sort(info)
	if got := fields(t, d); !slices.Equal(got, info) {
		t.Errorf("info: %v", got)
	}
	stats := []string{"cache_bytes", "cpu_percent", "cpu_seconds", "disk_bytes", "helpers", "memory_bytes", "name",
		"processes", "qemu", "reason", "state", "total", "uptime_seconds"}
	got := append(fields(t, envs.Usage{}), fields(t, envs.Use{})...)
	slices.Sort(got)
	if !slices.Equal(got, stats) {
		t.Errorf("stats: %v", got)
	}
	readme, _ := os.ReadFile("../../site/src/content/docs/reference/scripts.md")
	for _, f := range append(info, stats...) {
		if !strings.Contains(string(readme), "`"+f+"`") {
			t.Errorf("scripts page does not name %s", f)
		}
	}
}

func TestInfoShowsNoSecrets(t *testing.T) {
	base := t.TempDir()
	e := &envs.Env{Name: "web", Folder: "/p/a\x1b[31mb", Tools: []string{"node@22", "rust@nightly"},
		Pins: map[string]string{"node@22": "22.23.5"}, Vars: map[string]string{"B_TOKEN": "hunter2", "A": "hunter2"},
		Setup: []string{"TOKEN=hunter2 npm ci"}, Start: []string{"run --key hunter2"}, Idle: 30}
	d, _ := detailedOf(base, e)
	var text, js strings.Builder
	if err := printInfo(&text, d); err != nil {
		t.Fatal(err)
	}
	if err := printJSON(&js, d); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{text.String(), js.String()} {
		if strings.Contains(s, "hunter2") || strings.ContainsRune(s, 27) || !strings.Contains(s, "B_TOKEN") {
			t.Error(s)
		}
	}
	if !strings.Contains(text.String(), "node@22.23.5, rust@nightly (no exact version)") {
		t.Error(text.String())
	}
}

func TestInfoAndStatsArguments(t *testing.T) {
	t.Setenv("VMGEN_HOME", t.TempDir())
	for _, args := range [][]string{{"--jsn"}, {"a", "b"}, {"nosuch"}, {"-h"}} {
		if cmdInfo(args) == nil || cmdStats(args) == nil {
			t.Errorf("%q: no error", args)
		}
	}
	if cmdLs([]string{"--jsn"}) == nil {
		t.Error("ls took a wrong option")
	}
	if err := cmdStats([]string{"--json"}); err != nil {
		t.Error(err)
	}
}
