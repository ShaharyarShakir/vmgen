package cache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, p string, n int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanAndPrune(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".images", "ubuntu.qcow2"), 100)
	write(t, filepath.Join(base, ".images", "old.iso"), 300)
	write(t, filepath.Join(base, ".images", "x.iso.part"), 50)
	write(t, filepath.Join(base, ".tools", "node", "bin", "node"), 1000)
	write(t, filepath.Join(base, ".cache", "pkg", "a"), 10)
	write(t, filepath.Join(base, "mvm", ".kernels", "x86_64", "vmlinux"), 200)
	write(t, filepath.Join(base, ".quickget-win", "tmp"), 5)
	// a VM that needs ubuntu.qcow2
	write(t, filepath.Join(base, "vm1", "disk.qcow2"), 1)
	write(t, filepath.Join(base, "vm1.meta"), 0)
	os.WriteFile(filepath.Join(base, "vm1.meta"), []byte("tag='ubuntu'\n"), 0o644)

	age(t, base)
	items := Scan(base, nil)
	by := map[string]Item{}
	for _, i := range items {
		by[i.Category+"/"+i.Name] = i
	}
	if len(items) != 7 { // (tools are listed; the spaces rule is tested below)
		t.Fatalf("%d items: %+v", len(items), items)
	}
	if got := by["images/ubuntu.qcow2"]; len(got.UsedBy) != 1 || got.Removable() {
		t.Errorf("used image: %+v", got)
	}
	if !by["images/x.iso.part"].Partial || by["tools/node"].Size != 1000 || by["kernels/x86_64/vmlinux"].Size != 200 {
		t.Errorf("%+v", by)
	}

	// dry run removes nothing
	rem, kept, err := Prune(items, nil, true)
	if err != nil || len(rem) != 6 || len(kept) != 1 {
		t.Fatalf("dry: %d removed %d kept %v", len(rem), len(kept), err)
	}
	if _, err := os.Stat(filepath.Join(base, ".images", "old.iso")); err != nil {
		t.Fatal("dry run deleted a file")
	}
	// only images
	rem, _, _ = Prune(items, []string{Images}, false)
	if len(rem) != 2 {
		t.Fatalf("images: %d", len(rem))
	}
	if _, err := os.Stat(filepath.Join(base, ".images", "ubuntu.qcow2")); err != nil {
		t.Fatal("a used image was deleted")
	}
	if _, err := os.Stat(filepath.Join(base, ".tools", "node")); err != nil {
		t.Fatal("tools deleted by an images prune")
	}
	if _, err := os.Stat(filepath.Join(base, "vm1", "disk.qcow2")); err != nil {
		t.Fatal("a VM disk was touched")
	}
}

// age makes everything under base look old, so the "changed recently" rule does not apply.
func age(t *testing.T, base string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}

func vm(t *testing.T, base, name, tag string) {
	t.Helper()
	write(t, filepath.Join(base, name, "disk.qcow2"), 1)
	if err := os.WriteFile(filepath.Join(base, name+".meta"), []byte("tag='"+tag+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestBackingChainKeepsEveryLayer(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".images", "base.qcow2"), 10)
	write(t, filepath.Join(base, ".images", "mid.qcow2"), 10)
	write(t, filepath.Join(base, ".images", "unused.qcow2"), 10)
	vm(t, base, "v", "other")
	age(t, base)
	chain := func(string) ([]string, error) { return []string{"mid.qcow2", "base.qcow2"}, nil }
	items := Scan(base, chain)
	rem, _, _ := Prune(items, []string{Images}, true)
	if len(rem) != 1 || rem[0].Name != "unused.qcow2" {
		t.Fatalf("%+v", rem)
	}
}

// qemu-img fails on a disk a running VM has open unless it is told -U; any failure must keep all images.
func TestUnreadableDiskKeepsAllImages(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".images", "base.qcow2"), 10)
	write(t, filepath.Join(base, ".images", "other.iso"), 10)
	vm(t, base, "running", "x")
	age(t, base)
	items := Scan(base, func(string) ([]string, error) { return nil, errors.New("Failed to get shared write lock") })
	rem, kept, _ := Prune(items, []string{Images}, true)
	if len(rem) != 0 || len(kept) != 2 {
		t.Fatalf("removed %+v", rem)
	}
	if !strings.Contains(kept[0].UsedBy[0], "cannot check the disk of running") {
		t.Errorf("%v", kept[0].UsedBy)
	}
}

func TestUnreadableVMMetaKeepsAllImages(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".images", "a.iso"), 10)
	if err := os.MkdirAll(filepath.Join(base, "bad.meta"), 0o755); err != nil { // a VM whose meta cannot be read
		t.Fatal(err)
	}
	age(t, base)
	rem, kept, _ := Prune(Scan(base, func(string) ([]string, error) { return nil, nil }), []string{Images}, true)
	if len(rem) != 0 || len(kept) != 1 {
		t.Fatalf("an image was offered although a VM could not be checked: %+v", rem)
	}
}

func TestRecentItemsAreKept(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".images", "fresh.iso"), 10)      // just downloaded, VM not registered yet
	write(t, filepath.Join(base, ".images", "going.iso.part"), 10) // a download in progress
	write(t, filepath.Join(base, ".quickget-x", "f"), 10)
	write(t, filepath.Join(base, ".images", "stale.iso"), 10)
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(filepath.Join(base, ".images", "stale.iso"), old, old)
	rem, kept, _ := Prune(Scan(base, nil), nil, true)
	if len(rem) != 1 || rem[0].Name != "stale.iso" || len(kept) != 3 {
		t.Fatalf("removed %+v kept %+v", rem, kept)
	}
}

func TestToolsStayWhileSpacesExist(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".tools", "shims", "node"), 10)
	write(t, filepath.Join(base, ".tools", "bin", "mise"), 10)
	age(t, base)
	if rem, _, _ := Prune(Scan(base, nil), []string{Tools}, true); len(rem) != 2 {
		t.Fatalf("without spaces tools can go: %+v", rem)
	}
	write(t, filepath.Join(base, ".spaces", "web.env"), 1)
	age(t, base)
	items := Scan(base, nil)
	if rem, kept, _ := Prune(items, []string{Tools}, true); len(rem) != 0 || len(kept) != 2 {
		t.Fatalf("tools used by a space were offered: %+v", rem)
	}
}

// A VM created after the list was shown, before the removal: PruneFresh sees it, the old list does not.
func TestVMCreatedDuringScanKeepsItsImage(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, ".images", "ubuntu.qcow2"), 10)
	age(t, base)
	items := Scan(base, nil) // user looks at the list: nothing needs the image
	if !items[0].Removable() {
		t.Fatal("setup")
	}
	vm(t, base, "new", "ubuntu") // ... and a VM is created now
	age(t, base)
	removed, _, err := PruneFresh(base, nil, nil)
	if err != nil || len(removed) != 0 || !exists(filepath.Join(base, ".images", "ubuntu.qcow2")) {
		t.Fatalf("removed %+v %v", removed, err)
	}
}

func TestParseChain(t *testing.T) {
	two := []byte(`[{"filename":"/v/disk.qcow2","backing-filename":"/i/mid.qcow2"},{"filename":"/i/mid.qcow2","backing-filename":"base.qcow2"},{"filename":"/i/base.qcow2"}]`)
	got, err := parseChain(two)
	if err != nil || strings.Join(got, ",") != "mid.qcow2,mid.qcow2,base.qcow2,base.qcow2" {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := parseChain([]byte(`[{"filename":"/v/d.qcow2"}]`)); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := parseChain([]byte("not json")); err == nil {
		t.Fatal("garbage must be an error, not 'no dependencies'")
	}
}

func TestPruneNeverTouchesVMs(t *testing.T) {
	base := t.TempDir()
	vm(t, base, "v", "none")
	write(t, filepath.Join(base, "mvm", "m1", "kernel"), 5)
	write(t, filepath.Join(base, "mvm", ".kernels", "x86_64", "vmlinux-1"), 5)
	age(t, base)
	PruneFresh(base, nil, nil)
	if !exists(filepath.Join(base, "v", "disk.qcow2")) || !exists(filepath.Join(base, "mvm", "m1", "kernel")) {
		t.Fatal("a VM file was removed")
	}
	if exists(filepath.Join(base, "mvm", ".kernels", "x86_64", "vmlinux-1")) {
		t.Error("an unneeded cached kernel should go (microVMs keep their own copy)")
	}
}
