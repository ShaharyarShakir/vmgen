// Package cache is the one place that knows what vmgen downloads and keeps: installer and
// cloud images, toolchains, package caches, microVM kernels and leftover staging folders.
// It lists them with sizes, says what still needs each one, and removes what is safe to remove.
// It never touches VMs, their disks, workspaces, clusters or labs.
package cache

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vmgen/internal/registry"
)

// Categories, in the order they are shown.
const (
	Images   = "images"   // $BASE/.images: ISOs, cloud images, the Talos disk
	Tools    = "tools"    // $BASE/.tools: toolchains shared by every VM and space
	Packages = "packages" // $BASE/.cache: package and build caches
	Kernels  = "kernels"  // $BASE/mvm/.kernels: microVM kernels
	Staging  = "staging"  // $BASE/.quickget-*: unfinished downloads of installers
)

// All lists every category.
var All = []string{Images, Tools, Packages, Kernels, Staging}

// Item is one thing in the cache.
type Item struct {
	Category string   `json:"category"`
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Size     int64    `json:"size"`
	UsedBy   []string `json:"used_by,omitempty"` // VMs that need this file; it is never removed while any exist
	Partial  bool     `json:"partial,omitempty"` // an unfinished download
	Recent   bool     `json:"recent,omitempty"`  // changed in the last RecentWindow: a download or install may be using it right now
}

// RecentWindow is how long after its last change an item is left alone. A download that is still
// running, or an image fetched a moment before its VM is registered, looks unused but is not.
const RecentWindow = 30 * time.Minute

// Backing returns the file names a disk image depends on (its backing chain). An error means
// "could not tell", and then no image is removed. Passed in so this package needs no qemu.
type Backing func(diskPath string) ([]string, error)

// Scan lists everything in the cache.
func Scan(base string, backing Backing) []Item {
	var out []Item
	uses, unsure := imageUses(base, backing)

	for _, e := range readDir(filepath.Join(base, ".images")) {
		p := filepath.Join(base, ".images", e.Name())
		used := uses[e.Name()]
		if unsure != "" {
			used = append(used, unsure)
		}
		out = append(out, Item{Category: Images, Name: e.Name(), Path: p, Size: Size(p), UsedBy: used, Partial: strings.HasSuffix(e.Name(), ".part")})
	}
	toolUsers := toolUsers(base)
	for _, e := range readDir(filepath.Join(base, ".tools")) {
		p := filepath.Join(base, ".tools", e.Name())
		out = append(out, Item{Category: Tools, Name: e.Name(), Path: p, Size: Size(p), UsedBy: toolUsers})
	}
	for _, e := range readDir(filepath.Join(base, ".cache")) {
		p := filepath.Join(base, ".cache", e.Name())
		out = append(out, Item{Category: Packages, Name: e.Name(), Path: p, Size: Size(p)})
	}
	for _, arch := range readDir(filepath.Join(base, "mvm", ".kernels")) {
		ad := filepath.Join(base, "mvm", ".kernels", arch.Name())
		for _, e := range readDir(ad) {
			p := filepath.Join(ad, e.Name())
			out = append(out, Item{Category: Kernels, Name: arch.Name() + "/" + e.Name(), Path: p, Size: Size(p)})
		}
	}
	if m, _ := filepath.Glob(filepath.Join(base, ".quickget-*")); len(m) > 0 {
		for _, p := range m {
			out = append(out, Item{Category: Staging, Name: filepath.Base(p), Path: p, Size: Size(p), Partial: true})
		}
	}
	for i := range out {
		out[i].Recent = time.Since(Newest(out[i].Path)) < RecentWindow
	}
	order := map[string]int{}
	for i, c := range All {
		order[c] = i
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return order[out[i].Category] < order[out[j].Category]
		}
		return out[i].Size > out[j].Size
	})
	return out
}

// imageUses maps an image file name to the VMs that need it. unsure is not empty when something could
// not be checked (a VM that does not load, a disk qemu-img cannot read): then every image is kept.
func imageUses(base string, backing Backing) (uses map[string][]string, unsure string) {
	uses = map[string][]string{}
	add := func(file, vm string) {
		if file != "" {
			uses[file] = append(uses[file], vm)
		}
	}
	for _, name := range registry.Names(base) {
		m, err := registry.Load(base, name)
		if err != nil {
			unsure = fmt.Sprintf("cannot check %s: %v", name, err)
			continue
		}
		if m.Tag != "" {
			add(m.Tag+".qcow2", name)
			add(m.Tag, name)
		}
		add(m.IsoFile, name)
		if m.URL != "" {
			add(filepath.Base(m.URL), name)
		}
		if backing == nil {
			continue
		}
		disks, _ := filepath.Glob(filepath.Join(base, name, "*.qcow2")) // the system disk and any extra disks
		for _, d := range disks {
			chain, err := backing(d)
			if err != nil {
				unsure = fmt.Sprintf("cannot check the disk of %s: %v", name, err)
				continue
			}
			for _, f := range chain {
				add(f, name)
			}
		}
	}
	return
}

// toolUsers lists the spaces: they all run on the shared toolchain store (shims, mise, installs), so
// while any space exists nothing in it is removed.
func toolUsers(base string) []string {
	var out []string
	m, _ := filepath.Glob(filepath.Join(base, ".spaces", "*.env"))
	for _, f := range m {
		out = append(out, "space "+strings.TrimSuffix(filepath.Base(f), ".env"))
	}
	return out
}

// Newest is the latest change time of a file or of anything under a folder.
func Newest(p string) time.Time {
	var t time.Time
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil {
			if info, e := d.Info(); e == nil && info.ModTime().After(t) {
				t = info.ModTime()
			}
		}
		return nil
	})
	return t
}

// Removable reports whether prune may delete the item: anything a VM still needs stays.
func (i Item) Removable() bool { return len(i.UsedBy) == 0 && !i.Recent }

// Prune deletes the removable items of the given categories (all when none are given), or only
// reports them when dry is set. It returns what was (or would be) removed and what was kept.
func Prune(items []Item, cats []string, dry bool) (removed, kept []Item, err error) {
	want := map[string]bool{}
	for _, c := range cats {
		want[c] = true
	}
	for _, it := range items {
		if len(want) > 0 && !want[it.Category] {
			continue
		}
		if !it.Removable() {
			kept = append(kept, it)
			continue
		}
		if !dry {
			if e := os.RemoveAll(it.Path); e != nil && err == nil {
				err = e
				continue
			}
		}
		removed = append(removed, it)
	}
	return
}

// PruneFresh scans again right now and removes from that fresh list, so a VM created or a download
// started since the caller last looked is seen. Use it for the real removal.
func PruneFresh(base string, backing Backing, cats []string) (removed, kept []Item, err error) {
	return Prune(Scan(base, backing), cats, false)
}

// Valid reports whether c names a category.
func Valid(c string) bool {
	for _, k := range All {
		if k == c {
			return true
		}
	}
	return false
}

// Total adds up the sizes.
func Total(items []Item) (n int64) {
	for _, i := range items {
		n += i.Size
	}
	return
}

// Size is the size of a file or of everything under a folder.
func Size(p string) int64 {
	var n int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, e := d.Info(); e == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

func readDir(p string) []os.DirEntry {
	e, _ := os.ReadDir(p)
	return e
}

// QemuBacking asks qemu-img for the whole backing chain of a disk. -U reads a disk that a running VM
// has open (without it qemu-img fails on the write lock and the VM's base image would look unused).
func QemuBacking(diskPath string) ([]string, error) {
	if _, err := os.Stat(diskPath); err != nil {
		return nil, nil
	}
	out, err := exec.Command("qemu-img", "info", "-U", "--backing-chain", "--output=json", diskPath).Output()
	if err != nil {
		return nil, err
	}
	return parseChain(out)
}

func parseChain(out []byte) ([]string, error) {
	var chain []struct {
		Filename string `json:"filename"`
		Backing  string `json:"backing-filename"`
	}
	if err := json.Unmarshal(out, &chain); err != nil {
		var one struct {
			Backing string `json:"backing-filename"`
		}
		if err2 := json.Unmarshal(out, &one); err2 != nil {
			return nil, fmt.Errorf("unreadable qemu-img output: %w", err)
		}
		chain = append(chain, struct {
			Filename string `json:"filename"`
			Backing  string `json:"backing-filename"`
		}{Backing: one.Backing})
	}
	var files []string
	for i, c := range chain {
		if i > 0 && c.Filename != "" {
			files = append(files, filepath.Base(c.Filename))
		}
		if c.Backing != "" {
			files = append(files, filepath.Base(c.Backing))
		}
	}
	return files, nil
}
