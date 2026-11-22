package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"vmgen/internal/registry"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

func cmdTools(args []string) error {
	base := registry.Base()
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "ls", "list":
		return cmdToolsLs(base, args)
	case "add", "install", "use":
		return cmdToolsAdd(base, args)
	case "rm", "remove", "uninstall":
		return cmdToolsRm(base, args)
	case "update", "upgrade":
		return cmdToolsUpdate(base, args)
	case "prune":
		return cmdToolsPrune(base, args)
	case "caches", "cache":
		return cmdToolsCaches(base, args)
	case "-h", "--help", "help":
		fmt.Println("usage: vmgen tools ls")
		fmt.Println("       vmgen tools add TOOL[@VER]...  (e.g. node, go, rust, zig, c, python, java)")
		fmt.Println("       vmgen tools rm TOOL...")
		fmt.Println("       vmgen tools update")
		fmt.Println("       vmgen tools prune")
		fmt.Println("       vmgen tools caches")
		return nil
	default:
		return ui.Die("unknown tools subcommand: %s (run 'vmgen tools --help')", sub)
	}
}

func cmdToolsLs(base string, args []string) error {
	tools, err := toolchain.List(base)
	if err != nil || len(tools) == 0 {
		ui.Info("no shared toolchains installed yet")
		ui.Info("add toolchains with: vmgen tools add <tool> (e.g. zig, c, node, go, rust, python, java)")
		return nil
	}

	var b strings.Builder
	b.WriteString("TOOL\tVERSION\tSTATUS\tPATH\n")
	for _, t := range tools {
		st := "installed"
		if t.Active {
			st = "active"
		}
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\n", t.Name, t.Version, st, t.Path))
	}
	tsvOut(b.String())

	// Print store and cache sizes
	toolsDir := toolchain.ToolsDir(base)
	cacheDir := toolchain.CacheDir(base)
	toolsSize := dirSize(toolsDir)
	cacheSize := dirSize(cacheDir)
	fmt.Printf("\nShared Store (%s): %s\n", toolsDir, formatBytes(toolsSize))
	fmt.Printf("Shared Package Cache (%s): %s\n", cacheDir, formatBytes(cacheSize))
	return nil
}

func cmdToolsAdd(base string, args []string) error {
	if len(args) == 0 {
		return ui.Die("usage: vmgen tools add TOOL[@VER]... (e.g. zig, c, node@22, go@1.23, rust, python)")
	}

	ui.Info("installing shared toolchains via mise into %s...", toolchain.ToolsDir(base))
	if err := toolchain.Install(base, args, os.Stdout, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}

	ui.OK("toolchains ready in %s", toolchain.ToolsDir(base))
	return nil
}

func cmdToolsRm(base string, args []string) error {
	if len(args) == 0 {
		return ui.Die("usage: vmgen tools rm TOOL...")
	}

	if err := toolchain.Uninstall(base, args, os.Stdout, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}

	ui.OK("removed %s", strings.Join(args, ", "))
	return nil
}

func cmdToolsUpdate(base string, args []string) error {
	ui.Info("updating all shared toolchains in %s...", toolchain.ToolsDir(base))
	if err := toolchain.Upgrade(base, os.Stdout, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("toolchains updated to latest")
	return nil
}

func cmdToolsPrune(base string, args []string) error {
	ui.Info("pruning old unused toolchains...")
	if err := toolchain.Prune(base, os.Stdout, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("prune complete")
	return nil
}

func cmdToolsCaches(base string, args []string) error {
	_ = toolchain.EnsureCaches(base)
	cacheDir := toolchain.CacheDir(base)

	caches := []struct {
		name string
		desc string
		sub  string
	}{
		{"pnpm", "Node.js pnpm global content-addressable store", "pnpm"},
		{"cargo", "Rust Cargo crates & registry cache", "cargo"},
		{"go", "Go versioned module cache (GOPATH/pkg/mod)", "go/pkg/mod"},
		{"uv", "Python uv wheel and environments cache", "uv"},
		{"zig", "Zig global compilation & dependency cache", "zig"},
	}

	var b strings.Builder
	b.WriteString("CACHE\tSIZE\tDESCRIPTION\tPATH\n")
	for _, c := range caches {
		p := filepath.Join(cacheDir, c.sub)
		sz := formatBytes(dirSize(p))
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\n", c.name, sz, c.desc, p))
	}
	tsvOut(b.String())
	return nil
}

func dirSize(path string) int64 {
	var size int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d != nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), []string{"KB", "MB", "GB", "TB"}[exp])
}
