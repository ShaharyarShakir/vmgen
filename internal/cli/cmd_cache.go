package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"vmgen/internal/cache"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdCache, "cache") }

// cmdCache lists and clears everything vmgen downloads and keeps.
func cmdCache(args []string) error {
	sub := "ls"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") || sub == "help" {
		fmt.Println("usage: vmgen cache [ls] [--json]")
		fmt.Println("       vmgen cache prune [images|tools|packages|kernels|staging ...] [-n] [-y]")
		fmt.Println()
		fmt.Println("Shows what vmgen has downloaded (installer and cloud images, toolchains, package caches,")
		fmt.Println("microVM kernels, unfinished downloads) and what still needs it. 'prune' removes what no VM")
		fmt.Println("needs; it never touches VMs, workspaces, clusters or labs. Everything is downloaded again on demand.")
		return nil
	}
	base := registry.Base()
	items := cache.Scan(base, cache.QemuBacking)

	switch sub {
	case "ls", "list":
		if len(args) > 0 && args[0] == "--json" {
			if items == nil {
				items = []cache.Item{}
			}
			b, _ := json.MarshalIndent(items, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		if len(items) == 0 {
			ui.Info("the cache is empty")
			return nil
		}
		var b strings.Builder
		b.WriteString("KIND\tNAME\tSIZE\tNEEDED BY\n")
		for _, it := range items {
			used := "-"
			if len(it.UsedBy) > 0 {
				used = strings.Join(it.UsedBy, ",")
			} else if it.Recent {
				used = "(changed in the last 30 minutes)"
			} else if it.Partial {
				used = "(unfinished download)"
			}
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", it.Category, it.Name, formatBytes(it.Size), used)
		}
		tsvOut(b.String())
		var free int64
		for _, it := range items {
			if it.Removable() {
				free += it.Size
			}
		}
		fmt.Printf("\ntotal %s, of which %s can be removed with: vmgen cache prune\n", formatBytes(cache.Total(items)), formatBytes(free))
		return nil

	case "prune", "rm", "clean":
		var cats []string
		dry, yes := false, false
		for _, a := range args {
			switch a {
			case "-n", "--dry-run":
				dry = true
			case "-y", "--yes":
				yes = true
			default:
				if !cache.Valid(a) {
					return ui.Die("unknown kind '%s' (images, tools, packages, kernels, staging)", a)
				}
				cats = append(cats, a)
			}
		}
		would, _, _ := cache.Prune(items, cats, true)
		if len(would) == 0 {
			ui.OK("nothing to remove")
			return nil
		}
		for _, it := range would {
			fmt.Printf("  %-9s %-40s %s\n", it.Category, it.Name, formatBytes(it.Size))
		}
		if dry {
			ui.Info("would free %s (dry run, nothing removed)", formatBytes(cache.Total(would)))
			return nil
		}
		if !yes {
			if !ui.IsTerminal() {
				return ui.Die("use -y to confirm in non-interactive mode")
			}
			if !prompt.Confirm(fmt.Sprintf("Remove these and free %s?", formatBytes(cache.Total(would)))) {
				return nil
			}
		}
		removed, _, err := cache.PruneFresh(base, cache.QemuBacking, cats) // scan again: things change while you read the list
		if err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("removed %d items, freed %s", len(removed), formatBytes(cache.Total(removed)))
		return nil
	}
	return ui.Die("usage: vmgen cache [ls|prune] (vmgen cache --help)")
}
