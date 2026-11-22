package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// vmgen start [-a|--all] [NAME...]
func cmdStart(args []string) error {
	base := registry.Base()
	all := false
	var targets []string
	for _, a := range args {
		switch a {
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}

	allVMs := registry.Names(base)
	if len(allVMs) == 0 {
		return ui.Die("no VMs yet (create one: vmgen create)")
	}

	if all {
		for _, name := range allVMs {
			if m, err := registry.Load(base, name); err == nil && !vmrun.Listening(m) && registry.State(m) != "running" {
				targets = append(targets, name)
			}
		}
		if len(targets) == 0 {
			ui.Info("every VM is already running")
			return nil
		}
	} else if len(targets) == 0 {
		var stopped []string
		var opts []string
		for _, name := range allVMs {
			if m, err := registry.Load(base, name); err == nil && !vmrun.Listening(m) && registry.State(m) != "running" {
				stopped = append(stopped, name)
				opts = append(opts, name+"\t"+registry.Label(m))
			}
		}
		if len(stopped) == 0 {
			ui.Info("every VM is already running")
			return nil
		}
		if len(stopped) == 1 {
			targets = stopped
		} else {
			if !ui.IsTerminal() {
				return ui.Die("VM name required (stopped: %s)", strings.Join(stopped, ", "))
			}
			picked := prompt.MultiChoose("Select VMs to start (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
			if len(picked) == 0 {
				ui.Info("cancelled")
				return nil
			}
			targets = picked
		}
	}

	failed := false
	for _, name := range targets {
		if !registry.Exists(base, name) {
			ui.Warn("no such VM: %s (see: vmgen ls)", name)
			failed = true
			continue
		}
		m, err := registry.Load(base, name)
		if err != nil {
			ui.Warn("could not load VM %s: %v", name, err)
			failed = true
			continue
		}
		if vmrun.Listening(m) {
			ui.Info("%s is already running", name)
			continue
		}
		ui.Info("booting %s", name)
		if err := vmrun.Start(base, m); err != nil {
			var f *ui.Fatal
			if asFatal(err, &f) {
				return err
			}
			if b, e := os.ReadFile(filepath.Join(base, name, "vmgen.log")); e == nil {
				lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
				if len(lines) > 15 {
					lines = lines[len(lines)-15:]
				}
				fmt.Fprintln(os.Stderr, strings.Join(lines, "\n"))
			}
			ui.Warn("quickemu failed to start %s", name)
			failed = true
			continue
		}
		if m.VMUser == "" {
			ui.OK("%s is started (no cloud-init user: use the web console, 'vmgen serve')", name)
			continue
		}
		if !vmrun.WaitSSH(m) {
			ui.Warn("SSH for %s did not answer within 7 minutes", name)
			failed = true
			continue
		}
		vmrun.ShareMount(base, m)
		vmrun.DataFsGrow(m)
		ui.OK("%s is up   (vmgen ssh %s)", name, name)
	}
	if failed {
		return &ui.Fatal{Code: 1}
	}
	return nil
}
