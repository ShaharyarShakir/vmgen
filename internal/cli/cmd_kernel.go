package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"vmgen/internal/kernel"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

var moduleNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

const kernelUsage = `usage: vmgen kernel COMMAND [BOARD] [options]
  boards                       list boards (arm, aarch64, riscv64, x86_64)
  setup BOARD                  install the cross compiler, QEMU and gdb in the space
  fetch VERSION                download a kernel release into the project folder (linux/)
  build BOARD [--src DIR] [-j N] [--config CONFIG_X=y]...
  rootfs BOARD                 static BusyBox initramfs
  run BOARD [--debug] [--mem 256M] [--append "..."]   boot in QEMU, serial on this terminal
  gdb BOARD                    attach gdb to a run --debug session
  module BOARD NAME|DIR        build an out-of-tree module for that kernel
  new-module NAME [BOARD]      scaffold a character-device module in modules/NAME
options: -s SPACE (default: the space for this folder)
Create a ready space with: vmgen space new NAME --kind kernel --arch aarch64`

func cmdKernel(args []string) error {
	if len(args) == 0 {
		fmt.Println(kernelUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	if sub == "boards" {
		for _, n := range kernel.Names() {
			b, _ := kernel.Get(n)
			fmt.Printf("%-8s ARCH=%-6s %-20s %s\n", n, b.KArch, b.Cross+"gcc", b.Qemu)
		}
		return nil
	}

	// shared option parsing
	var spaceName, src, mem, appendS string
	var jobs int
	var debug bool
	var cfg, pos []string
	for i := 0; i < len(rest); i++ {
		need := func() (string, error) {
			if i+1 >= len(rest) {
				return "", ui.Die("%s needs a value", rest[i])
			}
			i++
			return rest[i], nil
		}
		var err error
		switch a := rest[i]; a {
		case "-s", "--space":
			spaceName, err = need()
		case "--src":
			src, err = need()
		case "--mem":
			mem, err = need()
		case "--append":
			appendS, err = need()
		case "--config":
			var v string
			if v, err = need(); err == nil {
				cfg = append(cfg, v)
			}
		case "-j":
			var v string
			if v, err = need(); err == nil {
				if jobs, err = strconv.Atoi(v); err != nil {
					err = ui.Die("-j needs a number")
				}
			}
		case "--debug":
			debug = true
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option %s\n%s", a, kernelUsage)
			}
			pos = append(pos, a)
		}
		if err != nil {
			return err
		}
	}

	switch sub {
	case "fetch":
		if len(pos) != 1 {
			return ui.Die("usage: vmgen kernel fetch VERSION (for example 6.12.8)")
		}
		if !kernel.ValidVersion(pos[0]) {
			return ui.Die("'%s' is not a release number like 6.12 or 6.12.8", pos[0])
		}
		return kernelRun(spaceName, kernel.FetchScript(pos[0]))
	case "new-module":
		return kernelNewModule(spaceName, pos)
	}

	if len(pos) < 1 {
		return ui.Die("usage: vmgen kernel %s BOARD", sub)
	}
	b, err := kernel.Get(pos[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	switch sub {
	case "setup":
		return kernelSetup(spaceName, b)
	case "build":
		return kernelRun(spaceName, kernel.BuildScript(b, src, jobs, cfg))
	case "rootfs":
		return kernelRun(spaceName, kernel.RootfsScript(b))
	case "run":
		return kernelRun(spaceName, kernel.RunScript(b, kernel.RunOpts{Mem: mem, Debug: debug, Append: appendS}))
	case "gdb":
		return kernelRun(spaceName, kernel.GDBScript(b))
	case "module":
		if len(pos) != 2 {
			return ui.Die("usage: vmgen kernel module BOARD NAME|DIR")
		}
		dir := pos[1]
		if !strings.Contains(dir, "/") {
			dir = kernel.WS + "/modules/" + dir
		}
		return kernelRun(spaceName, kernel.ModuleScript(b, dir))
	}
	return ui.Die("unknown kernel command %q\n%s", sub, kernelUsage)
}

// kernelRun runs script in the space through its normal shell path
// (TTY attached, so QEMU's serial console and gdb work).
func kernelRun(name, script string) error {
	base := registry.Base()
	sp, err := resolveSpaceName(base, name, "kernel")
	if err != nil {
		return err
	}
	return cmdSpaceShell([]string{sp, "bash", "-c", script})
}

func kernelSetup(name string, b kernel.Board) error {
	base := registry.Base()
	sp, err := resolveSpaceName(base, name, "kernel")
	if err != nil {
		return err
	}
	return cmdSpacePkg(append([]string{"add", sp}, kernel.Packages(b)...))
}

func kernelNewModule(name string, pos []string) error {
	if len(pos) < 1 || len(pos) > 2 {
		return ui.Die("usage: vmgen kernel new-module NAME [BOARD]")
	}
	mod := pos[0]
	if !moduleNameRe.MatchString(mod) {
		return ui.Die("module name must be letters, digits and _ (got %q)", mod)
	}
	board := "aarch64"
	if len(pos) == 2 {
		board = pos[1]
	}
	b, err := kernel.Get(board)
	if err != nil {
		return ui.Die("%v", err)
	}
	base := registry.Base()
	sp, err := resolveSpaceName(base, name, "kernel")
	if err != nil {
		return err
	}
	s, err := space.Load(base, sp)
	if err != nil {
		return ui.Die("%v", err)
	}
	dir := filepath.Join(s.Folder, "modules", mod)
	if _, err := os.Stat(dir); err == nil {
		return ui.Die("%s already exists", dir)
	}
	if err := writeModule(dir, kernel.DefaultDriverSpec(mod), b); err != nil {
		return ui.Die("%v", err)
	}
	ui.Info("module scaffolded in %s", dir)
	fmt.Printf("build it: vmgen kernel module %s %s\n", b.Name, mod)
	return nil
}

func writeModule(dir string, spec kernel.DriverSpec, b kernel.Board) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, spec.ModuleName+".c"), []byte(kernel.GenerateDriverC(spec)), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "Makefile"), []byte(kernel.GenerateDriverMakefile(spec, b)), 0o644)
}
