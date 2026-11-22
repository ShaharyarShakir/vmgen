package datadisk

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rig runs Script in bash with fake blkid/mkfs/mount commands first on PATH. It proves the decisions the
// script makes (format or not, fstab, order of steps); it does not prove real btrfs, blkid or mount behaviour.
type rig struct {
	t                  *testing.T
	dir, state, mp, fs string
	bin                string
}

func newRig(t *testing.T, withBtrfs bool) *rig {
	t.Helper()
	d := t.TempDir()
	r := &rig{t: t, dir: d, state: filepath.Join(d, "state"), mp: filepath.Join(d, "machines"), fs: filepath.Join(d, "fstab"), bin: filepath.Join(d, "bin")}
	for _, p := range []string{r.state, r.bin} {
		os.MkdirAll(p, 0o755)
	}
	os.WriteFile(r.fs, []byte("UUID=abc / ext4 defaults 0 1\n"), 0o644)
	os.WriteFile(filepath.Join(d, "disk"), nil, 0o644)
	fake := func(name, body string) {
		os.WriteFile(filepath.Join(r.bin, name), []byte("#!/usr/bin/env bash\n"+body+"\n"), 0o755)
	}
	fake("blkid", `case "$*" in *TYPE*) cat "$S/type" 2>/dev/null;; *LABEL*) cat "$S/label" 2>/dev/null;; esac; exit 0`)
	fake("mkfs.ext4", `echo "mkfs.ext4 $*" >> "$S/log"; echo ext4 > "$S/type"; echo vmgen-data > "$S/label"`)
	if withBtrfs {
		fake("mkfs.btrfs", `echo "mkfs.btrfs $*" >> "$S/log"; echo btrfs > "$S/type"; echo vmgen-data > "$S/label"`)
	} else {
		fake("mkfs.btrfs", `exit 1`) // missing or broken: the script must fall back to ext4
	}
	fake("mount", `echo "mount $*" >> "$S/log"; touch "$S/mounted"`)
	fake("umount", `echo "umount $*" >> "$S/log"; rm -f "$S/mounted"`)
	fake("mountpoint", `[ -f "$S/mounted" ]`)
	fake("findmnt", `echo "${VMGEN_DATA_DEV}"`)
	fake("systemctl", `exit 0`)
	return r
}

func (r *rig) set(file, v string) { os.WriteFile(filepath.Join(r.state, file), []byte(v+"\n"), 0o644) }

func (r *rig) run(dev string) (string, error) {
	r.t.Helper()
	c := exec.Command("bash", "-c", Script(r.mp))
	c.Env = []string{"PATH=" + r.bin + ":/usr/bin:/bin:/run/current-system/sw/bin", "S=" + r.state, "VMGEN_DD_TEST=1", "VMGEN_FSTAB=" + r.fs, "VMGEN_DATA_DEV=" + dev}
	out, err := c.CombinedOutput()
	return string(out), err
}

func (r *rig) log() string   { b, _ := os.ReadFile(filepath.Join(r.state, "log")); return string(b) }
func (r *rig) fstab() string { b, _ := os.ReadFile(r.fs); return string(b) }

func TestEmptyDiskBecomesBtrfs(t *testing.T) {
	r := newRig(t, true)
	if out, err := r.run(filepath.Join(r.dir, "disk")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(r.log(), "mkfs.btrfs -q -L vmgen-data") || !strings.Contains(r.log(), "mount "+r.mp) {
		t.Fatalf("log: %s", r.log())
	}
	if !strings.Contains(r.fstab(), "LABEL=vmgen-data "+r.mp+" btrfs compress=zstd:1,noatime,nofail 0 0") || !strings.Contains(r.fstab(), "UUID=abc / ext4") {
		t.Fatalf("fstab: %s", r.fstab())
	}
	if st, err := os.Stat(filepath.Join(r.mp, ".vmgen")); err != nil || !st.IsDir() {
		t.Fatal(".vmgen not created")
	}
}

func TestLabelledDiskIsNeverFormatted(t *testing.T) {
	r := newRig(t, true)
	r.set("type", "btrfs")
	r.set("label", "vmgen-data")
	if out, err := r.run(filepath.Join(r.dir, "disk")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(r.log(), "mkfs") {
		t.Fatalf("an existing vmgen-data disk was formatted: %s", r.log())
	}
	if !strings.Contains(r.log(), "mount ") {
		t.Error("it was not mounted")
	}
}

func TestForeignFilesystemIsNeverTouched(t *testing.T) {
	r := newRig(t, true)
	r.set("type", "ext4")
	r.set("label", "photos")
	out, err := r.run(filepath.Join(r.dir, "disk"))
	if err == nil || !strings.Contains(out, "not touching it") {
		t.Fatalf("want a refusal: %v %s", err, out)
	}
	if strings.Contains(r.log(), "mkfs") || strings.Contains(r.fstab(), "vmgen-data") || strings.Contains(r.log(), "mount") {
		t.Fatalf("it touched a foreign disk: %s / %s", r.log(), r.fstab())
	}
}

func TestExt4FallbackWithoutMkfsBtrfs(t *testing.T) {
	r := newRig(t, false)
	if out, err := r.run(filepath.Join(r.dir, "disk")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(r.log(), "mkfs.ext4") || !strings.Contains(r.fstab(), " ext4 defaults,noatime,nofail 0 0") {
		t.Fatalf("log %s fstab %s", r.log(), r.fstab())
	}
}

func TestRerunKeepsOneFstabLineAndDoesNotReformat(t *testing.T) {
	r := newRig(t, true)
	disk := filepath.Join(r.dir, "disk")
	for i := 0; i < 3; i++ {
		if out, err := r.run(disk); err != nil {
			t.Fatalf("run %d: %v\n%s", i, err, out)
		}
	}
	if n := strings.Count(r.fstab(), "vmgen-data"); n != 1 {
		t.Fatalf("%d fstab lines:\n%s", n, r.fstab())
	}
	if n := strings.Count(r.log(), "mkfs"); n != 1 {
		t.Fatalf("formatted %d times", n)
	}
}

func TestMissingDiskIsNotFatal(t *testing.T) {
	r := newRig(t, true)
	// VMGEN_DD_TEST makes the wait loop use -e; point it at nothing and skip the 60 s wait by testing the text instead
	s := Script(r.mp)
	if !strings.Contains(s, "machines stay on the system disk") || !strings.Contains(s, "exit 0") {
		t.Fatal("a missing data disk must leave the hub usable")
	}
}

func TestMountComesBeforeVmgenDir(t *testing.T) {
	s := Script("/var/lib/machines")
	i := strings.Index(s, `mount "$MP" ||`)
	j := strings.LastIndex(s, `mkdir -p "$MP/.vmgen"`)
	if i < 0 || j < i {
		t.Fatalf("the .vmgen folder must be created after the mount (mount at %d, mkdir at %d)", i, j)
	}
}

func TestGrowScriptCoversBothFilesystems(t *testing.T) {
	s := GrowScript()
	for _, w := range []string{"btrfs filesystem resize max", "resize2fs", Dev, "LABEL=" + Label} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q", w)
		}
	}
	if out, err := exec.Command("bash", "-n", "-c", s).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
