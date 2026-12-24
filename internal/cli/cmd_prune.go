package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

func init() { register(cmdCache, "cache") }

const cacheUsage = `usage: vmgen cache                   what the downloads take: the shared cache and each machine's own layer
       vmgen cache prune [-y]       delete them all (they download again when needed); needs every machine stopped
       vmgen tools prune [-y]       delete tool versions in the shared store that no machine uses`

func cmdCache(args []string) error {
	base := registry.Base()
	if len(args) > 0 && args[0] == "prune" {
		return cacheFree(base, args[1:])
	}
	if len(args) > 0 {
		return ui.Die("%s", cacheUsage)
	}
	all := envs.List(base)
	shared := dirSize(toolchain.CacheDir(base))
	total := shared
	var b strings.Builder
	b.WriteString("WHERE\tSIZE\n")
	fmt.Fprintf(&b, "shared cache (read by every machine)\t%s\n", formatBytes(shared))
	layers := envs.Layers(base, all)
	names := make([]string, 0, len(layers))
	for n := range layers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sz := dirSize(layers[n])
		total += sz
		fmt.Fprintf(&b, "layer of %s (what it downloaded)\t%s\n", n, formatBytes(sz))
	}
	fmt.Fprintf(&b, "total\t%s\n", formatBytes(total))
	tsvOut(b.String())
	return nil
}

func cacheFree(base string, args []string) error {
	yes := false
	for _, a := range args {
		if a != "-y" && a != "--yes" {
			return ui.Die("%s", cacheUsage)
		}
		yes = true
	}
	all := envs.List(base)
	for _, e := range all {
		if e.PID(base) != 0 {
			return ui.Die("%s is running: the cache is read through it. Stop the machines first (vmgen stop NAME)", e.Name)
		}
	}
	layers := envs.Layers(base, all)
	total := dirSize(toolchain.CacheDir(base))
	for _, p := range layers {
		total += dirSize(p)
	}
	if total == 0 {
		ui.OK("no downloads to delete")
		return nil
	}
	if !yes && !prompt.Confirm(fmt.Sprintf("delete the shared cache and %d layer(s), %s in all? (they download again when needed)", len(layers), formatBytes(total))) {
		return nil
	}
	if err := envs.EmptyFolder(toolchain.CacheDir(base)); err != nil {
		return ui.Die("%v", err)
	}
	for n, p := range layers {
		if err := envs.EmptyFolder(p); err != nil {
			return ui.Die("layer of %s: %v", n, err)
		}
	}
	if err := toolchain.EnsureCaches(base); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("deleted %s of downloads", formatBytes(total))
	return nil
}

func cmdToolsPrune(base string, args []string) error {
	yes := false
	for _, a := range args {
		if a != "-y" && a != "--yes" {
			return ui.Die("usage: vmgen tools prune [-y]")
		}
		yes = true
	}
	installed, err := toolchain.List(base)
	if err != nil {
		return ui.Die("%v", err)
	}
	// mise also lists a version a config asks for but nothing installed
	var there []toolchain.ToolInfo
	for _, t := range installed {
		if st, err := os.Stat(t.Path); err == nil && st.IsDir() {
			there = append(there, t)
		}
	}
	unused := envs.UnusedTools(there, envs.List(base))
	if len(unused) == 0 {
		ui.OK("every installed tool version is used by a machine")
		return nil
	}
	var total int64
	var specs []string
	for _, t := range unused {
		sz := dirSize(t.Path)
		total += sz
		specs = append(specs, t.Name+"@"+t.Version)
		fmt.Printf("  %-34s %s\n", t.Name+"@"+t.Version, formatBytes(sz))
	}
	if !yes && !prompt.Confirm(fmt.Sprintf("delete these %d version(s), %s? (a machine that needs one later installs it again)", len(unused), formatBytes(total))) {
		return nil
	}
	if err := toolchain.Uninstall(base, specs, os.Stdout, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("deleted %s of unused tools", formatBytes(total))
	return nil
}
