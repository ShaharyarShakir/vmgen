package cli

import (
	"fmt"
	"os"

	"vmgen/internal/registry"
	"vmgen/internal/sshconf"
	"vmgen/internal/ui"
)

// wakeScript is the vmgen command ssh runs to wake idle-stopped VMs.
func wakeScript() string {
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return "vmgen"
}

// vmgen ssh-config [--install|--remove|--print]
func cmdSSHConfig(args []string) error {
	mode := "sync"
	for _, a := range args {
		switch a {
		case "--install":
			mode = "install"
		case "--remove":
			mode = "remove"
		case "--print":
			mode = "print"
		case "--write":
			mode = "sync"
		case "-h", "--help":
			fmt.Println("usage: vmgen ssh-config [--install|--remove|--print]")
			return nil
		default:
			return ui.Die("unknown option: %s (try: vmgen ssh-config --help)", a)
		}
	}
	base := registry.Base()
	switch mode {
	case "print":
		t, _ := sshconf.Render(base, wakeScript())
		fmt.Print(t)
	case "remove":
		if err := sshconf.IncludeRemove(); err != nil {
			return err
		}
		os.Remove(sshconf.ConfPath())
		ui.OK("removed %s and its Include line (VMs are untouched)", sshconf.ConfPath())
	default:
		n, err := sshconf.Write(base, wakeScript())
		if err != nil {
			return err
		}
		names := registry.Names(base)
		first := ""
		if len(names) > 0 {
			first = names[0]
		}
		ui.OK("wrote %d host(s) to %s   (kept up to date from now on)", len(names), sshconf.Tilde(sshconf.ConfPath()))
		_ = n
		if mode == "install" {
			if err := sshconf.IncludeInstall(); err != nil {
				return err
			}
		}
		if sshconf.Included() {
			extra := ""
			if first != "" {
				extra = fmt.Sprintf(": try  ssh %s  /  scp file %s:~  /  VS Code: Remote-SSH -> %s", first, first, first)
			}
			ui.Info("included from %s%s", sshconf.Tilde(sshconf.MainPath()), extra)
		} else {
			ui.Info("not included in %s yet. Run: vmgen ssh-config --install   (or add: Include %s)", sshconf.Tilde(sshconf.MainPath()), sshconf.Tilde(sshconf.ConfPath()))
		}
	}
	return nil
}
