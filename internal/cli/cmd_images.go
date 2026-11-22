package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"vmgen/internal/catalog"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func cmdImages(args []string) error {
	sub := "ls"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "ls", "list":
		asJSON := false
		for _, a := range args {
			if a == "--json" {
				asJSON = true
			}
		}
		if asJSON {
			data, err := catalog.JSONList()
			if err != nil {
				return err
			}
			fmt.Println(string(data))
			return nil
		}

		base := registry.Base()
		cachedFiles := make(map[string]int64)
		if entries, err := os.ReadDir(filepath.Join(base, ".images")); err == nil {
			for _, de := range entries {
				if fi, err := de.Info(); err == nil && !de.IsDir() && !strings.HasSuffix(de.Name(), ".part") {
					cachedFiles[de.Name()] = fi.Size()
				}
			}
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tKIND\tCACHED\tTITLE\tNOTE")
		for _, e := range catalog.List() {
			cached := "-"
			if sz, ok := cachedFiles[e.ID+".qcow2"]; ok {
				cached = formatBytes(sz)
			} else if sz, ok := cachedFiles[e.ID]; ok {
				cached = formatBytes(sz)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.ID, e.Kind, cached, e.Title, e.Note)
		}
		w.Flush()

		fmt.Println()
		fmt.Println("kinds: cloud = cloud-init (user/key/packages/scripts automatic) | iso, quickget = installer you click through | disk = prebuilt, as is")
		fmt.Println("quickget = downloaded by quickemu's own quickget (Windows, macOS, Linux Mint, ...)")
		fmt.Println("use:   vmgen create -d ID -n NAME      cached images: vmgen images cache      add your own: vmgen images add ID KIND URL")
		return nil

	case "cache", "cached":
		base := registry.Base()
		imgDir := filepath.Join(base, ".images")
		entries, err := os.ReadDir(imgDir)
		if err != nil || len(entries) == 0 {
			ui.Info("no cached images found in %s", imgDir)
			return nil
		}

		vmUses := make(map[string][]string)
		for _, name := range registry.Names(base) {
			if m, err := registry.Load(base, name); err == nil {
				if m.Tag != "" {
					vmUses[m.Tag+".qcow2"] = append(vmUses[m.Tag+".qcow2"], name)
				}
				if m.IsoFile != "" {
					vmUses[m.IsoFile] = append(vmUses[m.IsoFile], name)
				}
			}
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "IMAGE FILE\tSIZE\tUSED BY")
		var totalSize int64
		count := 0
		for _, de := range entries {
			if de.IsDir() || strings.HasSuffix(de.Name(), ".part") {
				continue
			}
			fi, err := de.Info()
			if err != nil {
				continue
			}
			totalSize += fi.Size()
			count++
			used := "-"
			if vms, ok := vmUses[de.Name()]; ok && len(vms) > 0 {
				used = strings.Join(vms, ", ")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", de.Name(), formatBytes(fi.Size()), used)
		}
		w.Flush()

		if count == 0 {
			ui.Info("no cached images found in %s", imgDir)
		} else {
			fmt.Printf("\n· total image cache: %s (%d file(s) in %s)\n", formatBytes(totalSize), count, imgDir)
		}
		return nil

	case "check":
		var targetID string
		if len(args) > 0 {
			targetID = args[0]
		}
		var targets []catalog.Entry
		if targetID != "" {
			e, err := catalog.Get(targetID)
			if err != nil {
				return ui.Die("%v", err)
			}
			targets = append(targets, *e)
		} else {
			for _, e := range catalog.List() {
				if !e.Builtin {
					targets = append(targets, e)
				}
			}
		}

		fails := 0
		for _, e := range targets {
			msg, err := catalog.Check(e.ID)
			if err != nil {
				ui.Warn("%s: %v", e.ID, err)
				fails++
			} else {
				ui.OK("%s  %s", e.ID, msg)
			}
		}
		if fails > 0 {
			return ui.Die("%d image checks failed", fails)
		}
		return nil

	case "add":
		if len(args) < 3 {
			return ui.Die("usage: vmgen images add ID cloud|disk|iso URL [--title T] [--pattern REGEX]")
		}
		id := args[0]
		kind := args[1]
		loc := args[2]
		title := id
		pattern := ""

		i := 3
		for i < len(args) {
			switch args[i] {
			case "--title":
				i++
				if i < len(args) {
					title = args[i]
				}
			case "--pattern":
				i++
				if i < len(args) {
					pattern = args[i]
				}
			default:
				return ui.Die("unknown option: %s", args[i])
			}
			i++
		}

		if err := catalog.Add(id, kind, title, loc, pattern); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("added %s to %s  (use it: vmgen create -d %s -n NAME)", id, catalog.UserFilePath(), id)
		return nil

	default:
		return ui.Die("usage: vmgen images [ls|cache|check [ID]|add ID KIND URL]")
	}
}

func cmdReleases(args []string) error {
	uReleases := getUbuntuReleases()
	fReleases := getFedoraReleases()

	fmt.Printf("ubuntu:  %s (or a codename, e.g. noble)\n", strings.Join(uReleases, " "))
	fmt.Printf("debian:  13 12 11 (or a codename, e.g. trixie)\n")
	fmt.Printf("fedora:  latest %s\n", strings.Join(fReleases, " "))
	fmt.Printf("arch:    latest (rolling; no older releases)\n")
	fmt.Printf("more:    vmgen images   (catalog: cloud images, installer ISOs such as Parrot and Kali, your own entries)\n")
	return nil
}

func getUbuntuReleases() []string {
	out, err := exec.Command("curl", "-fsSL", "--max-time", "15", "https://changelogs.ubuntu.com/meta-release").Output()
	if err != nil {
		return []string{"26.04", "24.04", "22.04", "20.04"}
	}
	// Parse blocks separated by blank lines
	blocks := strings.Split(string(out), "\n\n")
	var rels []string
	for _, b := range blocks {
		lines := strings.Split(b, "\n")
		var ver string
		var supported bool
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "Version:") {
				parts := strings.Fields(strings.TrimPrefix(l, "Version:"))
				if len(parts) > 0 {
					ver = parts[0]
					// e.g. 24.04.1 -> 24.04
					dotParts := strings.Split(ver, ".")
					if len(dotParts) >= 2 {
						ver = dotParts[0] + "." + dotParts[1]
					}
				}
			} else if strings.HasPrefix(l, "Supported:") {
				val := strings.TrimSpace(strings.TrimPrefix(l, "Supported:"))
				supported = (val == "1")
			}
		}
		if ver != "" && supported {
			rels = append(rels, ver)
		}
	}
	// Deduplicate and sort descending
	seen := make(map[string]bool)
	var dedup []string
	for _, r := range rels {
		if !seen[r] {
			seen[r] = true
			dedup = append(dedup, r)
		}
	}
	sort.Slice(dedup, func(i, j int) bool {
		return dedup[i] > dedup[j]
	})
	if len(dedup) == 0 {
		return []string{"26.04", "24.04", "22.04", "20.04"}
	}
	return dedup
}

func getFedoraReleases() []string {
	fedReleases, err := latestFedoraRelease()
	if err != nil || fedReleases == "" {
		return []string{"45", "44", "43", "42", "41"}
	}
	out, err := exec.Command("curl", "-fsSL", "--max-time", "15", "https://dl.fedoraproject.org/pub/fedora/linux/releases/").Output()
	if err != nil {
		return []string{fedReleases}
	}
	re := regexp.MustCompile(`href="([0-9]+)/"`)
	var list []int
	seen := make(map[int]bool)
	for _, m := range re.FindAllStringSubmatch(string(out), -1) {
		r, err := strconv.Atoi(m[1])
		if err == nil && r >= 39 && !seen[r] {
			seen[r] = true
			list = append(list, r)
		}
	}
	// Sort descending numerically
	sort.Slice(list, func(i, j int) bool {
		return list[i] > list[j]
	})
	if len(list) > 5 {
		list = list[:5]
	}
	var res []string
	for _, n := range list {
		res = append(res, strconv.Itoa(n))
	}
	return res
}

func cmdEject(args []string) error {
	yes := false
	var name string
	for _, a := range args {
		switch a {
		case "-y", "--yes":
			yes = true
		default:
			if name == "" {
				name = a
			}
		}
	}

	base := registry.Base()
	if name == "" {
		var candidates []string
		for _, n := range registry.Names(base) {
			m, err := registry.Load(base, n)
			if err == nil && (m.Kind == "iso" || m.Kind == "quickget") {
				candidates = append(candidates, n)
			}
		}
		if len(candidates) == 0 {
			return ui.Die("no installer VMs found to eject")
		}
		name = prompt.Choose("Eject installer from which VM?", candidates)
		if name == "" {
			return ui.Die("aborted")
		}
	}

	m, err := registry.Load(base, name)
	if err != nil {
		return ui.Die("VM '%s' not found", name)
	}

	if m.Kind != "iso" && m.Kind != "quickget" {
		return ui.Die("%s was not made from an installer", name)
	}

	if m.Installed == "1" {
		ui.Info("%s's installer is already detached", name)
		return nil
	}

	if registry.State(m) == "running" {
		if !yes {
			ok := prompt.Confirm(fmt.Sprintf("%s must be stopped to detach its installer. Stop it now?", name))
			if !ok {
				return ui.Die("aborted")
			}
		}
		ui.Info("stopping %s", name)
		vmrun.Stop(base, m, false)
	}

	m.Installed = "1"
	if err := m.Write(base); err != nil {
		return err
	}
	if err := registry.WriteConf(base, m, m.Forwards()); err != nil {
		return err
	}

	ui.OK("installer detached from %s. Start it: vmgen start %s", name, name)
	return nil
}
