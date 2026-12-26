// Package cli is vmgen's command line: development environments (internal/envs) and the shared tool store.
package cli

import (
	"errors"
	"fmt"
	"os"

	"vmgen/internal/envs"
	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// Version is printed by `vmgen --version`. Release builds set it with -ldflags "-X vmgen/internal/cli.Version=...".
var Version = "0.2.0"

type command func(args []string) error

// native holds all supported CLI commands.
var native = map[string]command{
	"tools":  cmdTools,
	"doctor": cmdDoctor,
}

// aliases are the other names of a command: "list" is "ls".
var aliases = map[string]string{}

// register adds ported commands from a module's init(): register(cmdFoo, "foo", "f").
func register(fn command, names ...string) {
	for i, n := range names {
		native[n] = fn
		if i > 0 {
			aliases[n] = names[0]
		}
	}
}

// privateHome keeps other users of this computer out of the VM folder: it holds disk images, whose files are
// created world-readable, and control sockets.
func privateHome(base string) {
	if st, err := os.Stat(base); err == nil && st.IsDir() && st.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(base, 0o700)
	}
}

// Main runs vmgen and returns the process exit code.
func Main(args []string) int {
	// QEMU runs this for a try machine's connections: only the connection may be written to stdout
	if len(args) == 2 && args[0] == "_web" {
		return finish(cmdWeb(args[1]))
	}
	// shells run these at every start and every press of TAB: nothing may be fetched, changed or complained about
	if len(args) > 0 && (args[0] == "completion" || args[0] == "_complete") {
		return finish(native[args[0]](args[1:]))
	}
	// runs vmgen on a server: this computer need not be able to run machines, so before anything is fetched
	if len(args) > 0 && args[0] == "--on" {
		return finish(cmdOn(args[1:]))
	}
	privateHome(registry.Base())
	if err := envs.LoadUser(registry.Base()); err != nil {
		ui.Warn("your presets and services: %v", err)
	}
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-V", "version":
			fmt.Println("vmgen " + Version)
			return 0
		case "--help", "-h", "help":
			return finish(cmdHelp(args[1:]))
		}
		// asked before anything runs: "vmgen doctor --help" must not start a doctor
		if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
			if h := commandHelp(args[0]); h != "" {
				fmt.Println(h)
				return 0
			}
		}
		// connect only needs ssh: a computer that runs no machines is not given QEMU for it
		if args[0] != "connect" {
			nixenv.Ensure()
		}
		if fn, ok := native[args[0]]; ok {
			return finish(fn(args[1:]))
		}
	} else {
		nixenv.Ensure()
		if ui.IsTerminal() && os.Getenv("VMGEN_PLAIN") == "" && os.Getenv("TERM") != "dumb" {
			return finish(native["ui"](nil))
		}
		return finish(cmdHelp([]string{}))
	}
	return finish(ui.Die("unknown command '%s' (see: vmgen --help)", args[0]))
}

func finish(err error) int {
	if err == nil {
		return 0
	}
	var f *ui.Fatal
	if errors.As(err, &f) {
		if f.Msg != "" {
			fmt.Fprintln(os.Stderr, "error: "+f.Msg)
		}
		return f.Code
	}
	fmt.Fprintln(os.Stderr, "error: "+err.Error())
	return 1
}
