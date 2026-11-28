package agent

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// layerTar builds an export by hand. It does not show what a real overlay puts in its upper layer.
func layerTar(t *testing.T, ops []Op, files map[string]string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	add := func(name, body string) {
		w.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Mode: 0o600, Typeflag: tar.TypeReg})
		w.Write([]byte(body))
	}
	head, _ := json.Marshal(map[string]any{"ops": ops})
	add("ops.json", string(head))
	for _, o := range ops {
		if o.Kind == "file" {
			add("u/"+o.Path, files[o.Path])
		}
	}
	for name, body := range files {
		if strings.HasPrefix(name, "extra:") {
			add(strings.TrimPrefix(name, "extra:"), body)
		}
	}
	w.Close()
	return b.Bytes()
}

func write(t *testing.T, dir, p, body string) {
	t.Helper()
	full := filepath.Join(dir, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(dir, p string) string { b, _ := os.ReadFile(filepath.Join(dir, p)); return string(b) }

func TestHostileLayers(t *testing.T) {
	for name, c := range map[string]struct {
		ops   []Op
		files map[string]string
	}{
		"dotdot":      {[]Op{{Kind: "file", Path: "../x"}}, nil},
		"inside":      {[]Op{{Kind: "file", Path: "a/../../x"}}, nil},
		"absolute":    {[]Op{{Kind: "delete", Path: "/etc/passwd"}}, nil},
		"git":         {[]Op{{Kind: "file", Path: ".git/hooks/pre-commit"}}, nil},
		"control":     {[]Op{{Kind: "file", Path: "a\x1b[2J"}}, nil},
		"kind":        {[]Op{{Kind: "device", Path: "a"}}, nil},
		"extra entry": {nil, map[string]string{"extra:u/../../x": "evil"}},
		"unlisted":    {nil, map[string]string{"extra:u/y": "evil"}},
	} {
		if _, err := ReadLayer(bytes.NewReader(layerTar(t, c.ops, c.files)), filepath.Join(t.TempDir(), "l")); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestChangesAndApply(t *testing.T) {
	folder, outside := t.TempDir(), t.TempDir()
	write(t, folder, "a", "one")
	write(t, folder, "same", "same")
	write(t, folder, "gone", "x")
	write(t, folder, "old/f", "f")
	write(t, folder, "old/keep", "k")
	write(t, folder, "raced", "r")
	write(t, folder, "Makefile", "all:")
	write(t, folder, ".git/config", "mine")
	write(t, outside, "secret", "s")
	os.Symlink(outside, filepath.Join(folder, "out"))
	start, err := Snapshot(folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := start[".git/config"]; ok {
		t.Error(".git in the manifest")
	}
	ops := []Op{
		{Kind: "file", Path: "a", Mode: 0o644},
		{Kind: "file", Path: "same", Mode: 0o644},
		{Kind: "delete", Path: "gone"},
		{Kind: "opaque", Path: "old"},
		{Kind: "file", Path: "old/keep", Mode: 0o644},
		{Kind: "file", Path: "raced", Mode: 0o644},
		{Kind: "file", Path: "Makefile", Mode: 0o644},
		{Kind: "file", Path: "tool.sh", Mode: 0o4755},
		{Kind: "link", Path: "l", Link: "/etc/passwd"},
		{Kind: "file", Path: "out/secret", Mode: 0o644}, // through a link that leaves the folder
		{Kind: "file", Path: "new/deep/n", Mode: 0o644},
	}
	files := map[string]string{"a": "two", "same": "same", "old/keep": "k", "raced": "agent", "Makefile": "evil:", "tool.sh": "#!/bin/sh", "out/secret": "pwned", "new/deep/n": "n"}
	l, err := ReadLayer(bytes.NewReader(layerTar(t, ops, files)), filepath.Join(t.TempDir(), "l"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, folder, "raced", "I edited this meanwhile")
	changes, err := Changes(folder, start, l)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Change{}
	for _, c := range changes {
		by[c.Path] = c
	}
	if _, ok := by["same"]; ok {
		t.Error("an unchanged file is listed")
	}
	if by["gone"].Kind != "delete" || by["old/f"].Kind != "delete" || by["a"].Kind != "change" || by["new/deep/n"].Kind != "add" {
		t.Fatalf("%+v", changes)
	}
	for _, p := range []string{"Makefile", "tool.sh", "l"} {
		if by[p].Protected == "" {
			t.Errorf("%s is not protected", p)
		}
	}
	if !by["raced"].Conflict || by["a"].Conflict {
		t.Errorf("conflicts: %+v", changes)
	}

	all, err := Select(changes, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.Protected != "" {
			t.Errorf("--all took the protected %s", c.Path)
		}
	}
	if err := Apply(folder, l, all); err == nil || read(folder, "a") != "one" {
		t.Fatal("a conflict must stop everything", err)
	}
	for _, bad := range [][]string{{"nothing"}, {"."}} {
		got, err := Select(changes, false, bad)
		for _, c := range got {
			if c.Protected != "" {
				t.Errorf("%v took the protected %s", bad, c.Path)
			}
		}
		if bad[0] == "nothing" && err == nil {
			t.Error("unknown path accepted")
		}
	}
	chosen, err := Select(changes, false, []string{"a", "gone", "old", "new", "tool.sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(folder, l, chosen); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(folder, "tool.sh"))
	if read(folder, "a") != "two" || read(folder, "new/deep/n") != "n" || read(folder, "gone") != "" || read(folder, "old/f") != "" || read(folder, "old/keep") != "k" {
		t.Error("applied wrongly")
	}
	if st.Mode()&os.ModeSetuid != 0 || st.Mode().Perm()&0o100 == 0 {
		t.Error("mode", st.Mode())
	}
	if read(folder, "Makefile") != "all:" || read(folder, ".git/config") != "mine" {
		t.Error("touched what was not approved")
	}
	// writing through a link that leaves the folder is refused
	through, err := Select(changes, false, []string{"out/secret"})
	if err != nil {
		t.Fatal(err)
	}
	if Apply(folder, l, through) == nil || read(outside, "secret") != "s" {
		t.Fatal("wrote outside the folder")
	}
	left, _ := Changes(folder, start, l)
	for _, c := range left {
		if c.Path == "a" || c.Path == "gone" {
			t.Error("still listed after approval:", c.Path)
		}
	}
}

func TestSandboxRun(t *testing.T) {
	m, f, _ := setup(t)
	folder := t.TempDir()
	write(t, folder, "a", "one")
	s := spec(folder)
	s.Sandbox = true
	r, err := m.New(s)
	if err != nil {
		t.Fatal(err)
	}
	f.export = layerTar(t, []Op{{Kind: "file", Path: "a", Mode: 0o644}}, map[string]string{"a": "two"})
	if p, err := m.Diff(r.ID); err != nil || len(p.Changes) != 1 {
		t.Fatal(p, err)
	}
	if _, _, err := m.Approve(r.ID, true, nil); err == nil {
		t.Fatal("approved while the agent runs")
	}
	if _, err := m.Stop(r.ID); err != nil {
		t.Fatal(err)
	}
	applied, left, err := m.Approve(r.ID, true, nil)
	if err != nil || len(applied) != 1 || len(left.Changes) != 0 || read(folder, "a") != "two" {
		t.Fatal(applied, left, err)
	}
	write(t, folder, ".git/HEAD", "x")
	s.Folder = filepath.Join(folder, "sub")
	if _, err := m.New(s); err == nil || !strings.Contains(err.Error(), "--no-git") {
		t.Error("a git folder was sandboxed without --no-git:", err)
	}
}
