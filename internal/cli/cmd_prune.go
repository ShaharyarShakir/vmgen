package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

type PruneItem struct {
	Type   string
	Path   string
	Size   int64
	Reason string
	IsDir  bool
	Extra  []string
	VMName string
}

func cmdPrune(args []string) error {
	var dryRun, yes, keepVMs, onlyImages, onlyVMs, onlyData, onlyCache bool

	for _, a := range args {
		switch a {
		case "-n", "--dry-run":
			dryRun = true
		case "-y", "--yes":
			yes = true
		case "-a", "--all":
			// -a/--all is default behavior (removes everything not running), accepted for compatibility
		case "--keep-vms":
			keepVMs = true
		case "--images":
			onlyImages = true
		case "--vms":
			onlyVMs = true
		case "--data":
			onlyData = true
		case "--cache":
			onlyCache = true
		case "-h", "--help":
			fmt.Println("usage: vmgen prune [-y] [-n|--dry-run] [--keep-vms] [--images] [--vms] [--data] [--cache]")
			fmt.Println()
			fmt.Println("Prunes EVERYTHING not currently in use:")
			fmt.Println("  • Stopped VMs and their disks")
			fmt.Println("  • Base images not used by running VMs (.images/*)")
			fmt.Println("  • Incomplete download artifacts (.images/*.part)")
			fmt.Println("  • Orphaned VM directories and leftover disks")
			fmt.Println("  • Orphaned kept data disks (.data/*.qcow2)")
			fmt.Println("  • Stale VirtioFS and VNC socket/pid files")
			fmt.Println("  • Package caches and unlinked toolchain builds (.cache/ & .tools/)")
			fmt.Println()
			fmt.Println("options:")
			fmt.Println("  -n, --dry-run  show what would be deleted and space reclaimed")
			fmt.Println("  -y, --yes      proceed without confirmation prompt")
			fmt.Println("  --keep-vms     do not delete stopped VMs")
			fmt.Println("  --images       prune base images and partial downloads only")
			fmt.Println("  --vms          prune stopped VMs only")
			fmt.Println("  --data         prune orphaned data disks only")
			fmt.Println("  --cache        prune package and toolchain caches only")
			return nil
		default:
			return ui.Die("unknown option: %s (see: vmgen prune --help)", a)
		}
	}

	base := registry.Base()
	isSelective := onlyImages || onlyVMs || onlyData || onlyCache

	var items []PruneItem

	// Determine if stopped VMs will be pruned
	pruningVMs := (!isSelective && !keepVMs) || onlyVMs

	// Map of images actively needed by VMs that will survive this prune
	neededImages := make(map[string]bool)
	runningVMs := make(map[string]bool)

	for _, name := range registry.Names(base) {
		if m, err := registry.Load(base, name); err == nil {
			isRunning := vmrun.Listening(m) || registry.State(m) == "running"
			if isRunning {
				runningVMs[name] = true
			}
			// If this VM will survive (running OR stopped VMs not being pruned)
			if isRunning || !pruningVMs {
				if m.Tag != "" {
					neededImages[m.Tag+".qcow2"] = true
					neededImages[m.Tag] = true
				}
				if m.IsoFile != "" {
					neededImages[m.IsoFile] = true
				}
				if m.URL != "" {
					neededImages[filepath.Base(m.URL)] = true
				}
				diskPath := filepath.Join(base, name, "disk.qcow2")
				if bName := getBackingImageName(diskPath); bName != "" {
					neededImages[bName] = true
				}
			}
		}
	}

	// 1. Stopped VMs (unless --keep-vms, or selective without --vms)
	if (!isSelective && !keepVMs) || onlyVMs {
		for _, name := range registry.Names(base) {
			if !runningVMs[name] {
				vmDir := filepath.Join(base, name)
				sz := calcPathSize(vmDir, true)
				var extras []string
				for _, ext := range []string{".conf", ".meta", ".sh", ".ports", ".shares"} {
					ep := filepath.Join(base, name+ext)
					if _, err := os.Stat(ep); err == nil {
						extras = append(extras, ep)
						sz += calcPathSize(ep, false)
					}
				}
				items = append(items, PruneItem{
					Type:   "Stopped VM",
					Path:   vmDir,
					Size:   sz,
					Reason: "stopped (not currently running)",
					IsDir:  true,
					Extra:  extras,
					VMName: name,
				})
			}
		}
	}

	// 2. Incomplete downloads in .images/ (*.part)
	if !isSelective || onlyImages {
		partFiles, _ := filepath.Glob(filepath.Join(base, ".images", "*.part"))
		for _, pf := range partFiles {
			if fi, err := os.Stat(pf); err == nil {
				items = append(items, PruneItem{
					Type:   "Partial Download",
					Path:   pf,
					Size:   fi.Size(),
					Reason: "incomplete image download",
					IsDir:  false,
				})
			}
		}
	}

	// 3. Base images in .images/ not used by any surviving VM
	if !isSelective || onlyImages {
		imgEntries, _ := os.ReadDir(filepath.Join(base, ".images"))
		for _, ie := range imgEntries {
			if ie.IsDir() || strings.HasSuffix(ie.Name(), ".part") {
				continue
			}
			if !neededImages[ie.Name()] {
				p := filepath.Join(base, ".images", ie.Name())
				if fi, err := os.Stat(p); err == nil {
					items = append(items, PruneItem{
						Type:   "Unused Image",
						Path:   p,
						Size:   fi.Size(),
						Reason: "not used by any surviving VM",
						IsDir:  false,
					})
				}
			}
		}
	}

	// 4. Orphaned VM directories (folder in $BASE but no .meta)
	if !isSelective || onlyVMs {
		knownVMs := make(map[string]bool)
		for _, name := range registry.Names(base) {
			knownVMs[name] = true
		}
		reserved := map[string]bool{
			".images": true, ".cache": true, ".tools": true, ".spaces": true,
			".k8s": true, ".data": true, "boxhome": true, "mvm": true,
		}

		baseEntries, _ := os.ReadDir(base)
		for _, be := range baseEntries {
			name := be.Name()
			if !be.IsDir() || reserved[name] || strings.HasPrefix(name, ".") {
				continue
			}
			if !knownVMs[name] {
				vmDir := filepath.Join(base, name)
				hasDisk := false
				if _, err := os.Stat(filepath.Join(vmDir, "disk.qcow2")); err == nil {
					hasDisk = true
				}
				hasConf := false
				if _, err := os.Stat(filepath.Join(base, name+".conf")); err == nil {
					hasConf = true
				}
				if hasDisk || hasConf {
					sz := calcPathSize(vmDir, true)
					var extras []string
					for _, ext := range []string{".conf", ".sh", ".ports", ".shares"} {
						ep := filepath.Join(base, name+ext)
						if _, err := os.Stat(ep); err == nil {
							extras = append(extras, ep)
							sz += calcPathSize(ep, false)
						}
					}
					items = append(items, PruneItem{
						Type:   "Orphaned VM",
						Path:   vmDir,
						Size:   sz,
						Reason: "missing .meta registration",
						IsDir:  true,
						Extra:  extras,
					})
				}
			}
		}
	}

	// 5. Orphaned data disks in .data/
	if !isSelective || onlyData {
		activeDataDisks := make(map[string]bool)
		for _, name := range registry.Names(base) {
			if runningVMs[name] {
				if m, err := registry.Load(base, name); err == nil && m.DataDisk != "" {
					activeDataDisks[name+".qcow2"] = true
				}
			}
		}
		dataEntries, _ := os.ReadDir(filepath.Join(base, ".data"))
		for _, de := range dataEntries {
			if de.IsDir() || !strings.HasSuffix(de.Name(), ".qcow2") {
				continue
			}
			if !activeDataDisks[de.Name()] {
				p := filepath.Join(base, ".data", de.Name())
				if fi, err := os.Stat(p); err == nil {
					items = append(items, PruneItem{
						Type:   "Orphaned Data Disk",
						Path:   p,
						Size:   fi.Size(),
						Reason: "unattached data disk",
						IsDir:  false,
					})
				}
			}
		}
	}

	// 6. Stale VirtioFS and VNC sockets & PID files
	if !isSelective {
		sockPatterns := []string{
			filepath.Join(base, "*", "*.sock"),
			filepath.Join(base, "*", "*.pid"),
			filepath.Join(base, "*.sock"),
			filepath.Join(base, "*.pid"),
		}
		for _, pat := range sockPatterns {
			matches, _ := filepath.Glob(pat)
			for _, m := range matches {
				if strings.HasSuffix(m, ".pid") {
					if isDeadPIDFile(m) {
						fi, _ := os.Stat(m)
						sz := int64(0)
						if fi != nil {
							sz = fi.Size()
						}
						sockPath := strings.TrimSuffix(m, ".pid") + ".sock"
						var extras []string
						if _, err := os.Stat(sockPath); err == nil {
							extras = append(extras, sockPath)
						}
						items = append(items, PruneItem{
							Type:   "Stale Socket/PID",
							Path:   m,
							Size:   sz,
							Reason: "virtiofsd/process no longer running",
							IsDir:  false,
							Extra:  extras,
						})
					}
				}
			}
		}
	}

	// 7. Temporary quickget staging folders
	if !isSelective {
		qgDirs, _ := filepath.Glob(filepath.Join(base, ".quickget-*"))
		for _, qd := range qgDirs {
			if st, err := os.Stat(qd); err == nil && st.IsDir() {
				sz := calcPathSize(qd, true)
				items = append(items, PruneItem{
					Type:   "Staging Dir",
					Path:   qd,
					Size:   sz,
					Reason: "temporary quickget workspace",
					IsDir:  true,
				})
			}
		}
	}

	// 8. Package & toolchain caches in .cache/
	if !isSelective || onlyCache {
		cacheDir := filepath.Join(base, ".cache")
		sz := calcPathSize(cacheDir, true)
		if sz > 0 {
			items = append(items, PruneItem{
				Type:   "Package Cache",
				Path:   cacheDir,
				Size:   sz,
				Reason: "downloaded packages and build caches",
				IsDir:  true,
			})
		}
	}

	if len(items) == 0 {
		ui.OK("nothing to prune: your vmgen storage is clean")
		return nil
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Size > items[j].Size
	})

	var totalBytes int64
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TYPE\tITEM\tSIZE\tREASON")

	for _, item := range items {
		totalBytes += item.Size
		rel := item.Path
		if strings.HasPrefix(rel, base) {
			rel = strings.TrimPrefix(rel, base)
			rel = strings.TrimPrefix(rel, "/")
		}
		if item.IsDir && !strings.HasSuffix(rel, "/") {
			rel += "/"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", item.Type, rel, formatBytes(item.Size), item.Reason)
	}
	w.Flush()

	fmt.Println()
	if dryRun {
		ui.Info("total reclaimable space: %s (%d item(s)) [dry-run: nothing deleted]", formatBytes(totalBytes), len(items))
		return nil
	}

	if !yes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to prune without -y when not running in an interactive terminal")
		}
		if !prompt.Confirm(fmt.Sprintf("Permanently remove %d item(s) and reclaim %s?", len(items), formatBytes(totalBytes))) {
			ui.Info("prune cancelled")
			return nil
		}
	}

	var freedBytes int64
	deletedCount := 0
	hasVMsDeleted := false

	for _, item := range items {
		var err error
		if item.Type == "Package Cache" {
			_ = os.RemoveAll(item.Path)
			_ = toolchain.EnsureCaches(base)
			freedBytes += item.Size
			deletedCount++
			continue
		}

		if item.VMName != "" {
			vmrun.ShareDaemonsStop(base, item.VMName)
			hasVMsDeleted = true
		}

		if item.IsDir {
			err = os.RemoveAll(item.Path)
		} else {
			err = os.Remove(item.Path)
		}
		if err == nil {
			freedBytes += item.Size
			deletedCount++
			for _, ex := range item.Extra {
				_ = os.RemoveAll(ex)
			}
		}
	}

	if hasVMsDeleted {
		sshAutosync(base)
	}

	_ = toolchain.Prune(base, io.Discard, io.Discard)

	ui.OK("prune complete: reclaimed %s of disk space (%d item(s) deleted)", formatBytes(freedBytes), deletedCount)
	return nil
}

func calcPathSize(p string, isDir bool) int64 {
	if !isDir {
		if fi, err := os.Stat(p); err == nil {
			return fi.Size()
		}
		return 0
	}
	var total int64
	_ = filepath.Walk(p, func(_ string, info fs.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func isDeadPIDFile(pidPath string) bool {
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return false
	}
	pidStr := strings.TrimSpace(string(data))
	pid, err := strconv.Atoi(pidStr)
	if err != nil || pid <= 0 {
		return true
	}
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); os.IsNotExist(err) {
		return true
	}
	return false
}

func getBackingImageName(diskPath string) string {
	out, err := exec.Command("qemu-img", "info", diskPath).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "backing file:") {
			parts := strings.SplitN(trimmed, ":", 2)
			if len(parts) == 2 {
				bf := strings.TrimSpace(parts[1])
				if idx := strings.Index(bf, " (actual path:"); idx != -1 {
					bf = strings.TrimSpace(bf[:idx])
				}
				return filepath.Base(bf)
			}
		}
	}
	return ""
}
