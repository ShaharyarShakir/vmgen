package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Real bash on a temporary folder with a fake machinectl: proves the order of steps and what survives a
// failure; it does not prove that a real nspawn machine boots from a reflink copy.
type snapRig struct {
	t                *testing.T
	root, state, bin string
}

func newSnapRig(t *testing.T) *snapRig {
	t.Helper()
	d := t.TempDir()
	r := &snapRig{t: t, root: filepath.Join(d, "machines"), state: filepath.Join(d, "state"), bin: filepath.Join(d, "bin")}
	for _, p := range []string{r.state, r.bin, filepath.Join(r.root, "sp-web", "etc")} {
		os.MkdirAll(p, 0o755)
	}
	os.WriteFile(filepath.Join(r.root, "sp-web", "etc", "hostname"), []byte("v1"), 0o644)
	fake := `#!/usr/bin/env bash
echo "$@" >> "$STATE/log"
case "$1" in
  show) cat "$STATE/state" 2>/dev/null || echo "" ;;
  poweroff|terminate) echo off > "$STATE/state" ;;
  start) echo running > "$STATE/state" ;;
esac
exit 0
`
	os.WriteFile(filepath.Join(r.bin, "machinectl"), []byte(fake), 0o755)
	return r
}

func (r *snapRig) run(script string) (string, error) {
	c := exec.Command("bash", "-c", script)
	c.Env = []string{"PATH=" + r.bin + ":/usr/bin:/bin:/run/current-system/sw/bin", "STATE=" + r.state, "VMGEN_MACHINES=" + r.root}
	out, err := c.CombinedOutput()
	return string(out), err
}
func (r *snapRig) set(v string) { os.WriteFile(filepath.Join(r.state, "state"), []byte(v+"\n"), 0o644) }
func (r *snapRig) cur() string {
	b, _ := os.ReadFile(filepath.Join(r.state, "state"))
	return strings.TrimSpace(string(b))
}
func (r *snapRig) read(p ...string) string {
	b, _ := os.ReadFile(filepath.Join(append([]string{r.root}, p...)...))
	return string(b)
}

func TestMachineSnapshotRollback(t *testing.T) {
	r := newSnapRig(t)
	r.set("running")
	snap, _ := SnapshotMachineScript("sp-web", "clean")
	if out, err := r.run(snap); err != nil || !strings.Contains(out, "VMGEN:SNAP=OK") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.read(".vmgen", "snaps", "sp-web", "clean", "etc", "hostname") != "v1" {
		t.Fatal("the snapshot lacks the files")
	}
	if r.cur() != "running" {
		t.Fatalf("a machine that was running must run again (state %q)", r.cur())
	}
	if _, err := r.run(snap); err == nil {
		t.Fatal("overwrote a snapshot")
	}

	os.WriteFile(filepath.Join(r.root, "sp-web", "etc", "hostname"), []byte("v2 broken"), 0o644)
	rb, _ := RollbackMachineScript("sp-web", "clean")
	if out, err := r.run(rb); err != nil || !strings.Contains(out, "VMGEN:ROLLBACK=OK") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.read("sp-web", "etc", "hostname") != "v1" {
		t.Fatal("not rolled back")
	}
	if r.cur() != "running" {
		t.Fatal("not started again")
	}
	if left, _ := filepath.Glob(filepath.Join(r.root, "sp-web.*")); len(left) != 0 {
		t.Fatalf("leftovers %v", left)
	}
	lst, _ := ListMachineSnapshotsScript("sp-web")
	if out, _ := r.run(lst); strings.TrimSpace(out) != "clean" {
		t.Fatalf("list: %q", out)
	}
	rm, _ := RemoveMachineSnapshotScript("sp-web", "clean")
	r.run(rm)
	if out, _ := r.run(lst); strings.TrimSpace(out) != "" {
		t.Fatalf("not removed: %q", out)
	}
}

func TestStoppedMachineStaysStopped(t *testing.T) {
	r := newSnapRig(t)
	r.set("")
	snap, _ := SnapshotMachineScript("sp-web", "s")
	if out, err := r.run(snap); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if r.cur() == "running" {
		t.Fatal("a stopped machine was started")
	}
}

func TestRollbackToMissingSnapshotChangesNothing(t *testing.T) {
	r := newSnapRig(t)
	r.set("running")
	rb, _ := RollbackMachineScript("sp-web", "nope")
	if _, err := r.run(rb); err == nil {
		t.Fatal("must fail")
	}
	if r.read("sp-web", "etc", "hostname") != "v1" || r.cur() != "running" {
		t.Fatal("the machine was touched")
	}
}

func TestSnapshotScriptsRefuseHostileNames(t *testing.T) {
	for _, bad := range []string{"", "a b", "../x", "x;rm -rf /", "$(id)", "a\nb", "-x"} {
		if _, err := SnapshotMachineScript("sp-web", bad); err == nil {
			t.Errorf("tag %q accepted", bad)
		}
	}
	for _, bad := range []string{"", "../etc", "sp web", "x;id", "SP", "sp-web\n"} {
		if _, err := SnapshotMachineScript(bad, "t"); err == nil {
			t.Errorf("machine %q accepted", bad)
		}
		if _, err := RollbackMachineScript(bad, "t"); err == nil {
			t.Errorf("rollback machine %q accepted", bad)
		}
	}
	if !ValidSnapTag("before-upgrade_1.0") || ValidSnapTag(".x") {
		t.Error("ValidSnapTag")
	}
}
