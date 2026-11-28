package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"vmgen/internal/sh"
	"vmgen/internal/space"

	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/sshconf"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// vmgen stop [-f] [-a|--all] [NAME...]
func cmdStop(args []string) error {
	force, all := false, false
	var targets []string
	for _, a := range args {
		switch a {
		case "-f", "--force":
			force = true
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}
	base := registry.Base()
	allVMs := registry.Names(base)
	if len(allVMs) == 0 {
		return ui.Die("no VMs yet (create one: vmgen create)")
	}

	if all {
		for _, name := range allVMs {
			if m, err := registry.Load(base, name); err == nil && (vmrun.Listening(m) || registry.State(m) == "running") {
				targets = append(targets, name)
			}
		}
		if len(targets) == 0 {
			ui.Info("no VMs are running")
			return nil
		}
	} else if len(targets) == 0 {
		var running []string
		var opts []string
		for _, name := range allVMs {
			if m, err := registry.Load(base, name); err == nil && (vmrun.Listening(m) || registry.State(m) == "running") {
				running = append(running, name)
				opts = append(opts, name+"\t"+registry.Label(m))
			}
		}
		if len(running) == 0 {
			ui.Info("no VMs are running")
			return nil
		}
		if len(running) == 1 {
			targets = running
		} else {
			if !ui.IsTerminal() {
				return ui.Die("VM name required (running: %s)", strings.Join(running, ", "))
			}
			picked := prompt.MultiChoose("Select VMs to stop (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
			if len(picked) == 0 {
				ui.Info("cancelled")
				return nil
			}
			targets = picked
		}
	}

	failed := 0
	for _, name := range targets {
		if !registry.Exists(base, name) {
			ui.Warn("no such VM: %s (see: vmgen ls)", name)
			failed++
			continue
		}
		m, err := registry.Load(base, name)
		if err != nil {
			ui.Warn("could not load VM %s: %v", name, err)
			failed++
			continue
		}
		vmrun.Stop(base, m, force)
	}
	if failed > 0 { // a name that does not exist is a failure, so scripts and the web UI's jobs see it
		return &ui.Fatal{Code: 1}
	}
	return nil
}

// vmgen rm [-y] [--keep-data] [-a|--all] [NAME...]
func cmdRm(args []string) error {
	yes, keep, all := false, false, false
	var targets []string
	for _, a := range args {
		switch a {
		case "-y", "--yes":
			yes = true
		case "--keep-data":
			keep = true
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}
	base := registry.Base()
	allVMs := registry.Names(base)
	if len(allVMs) == 0 {
		return ui.Die("no VMs yet (create one: vmgen create)")
	}

	if all {
		targets = allVMs
	} else if len(targets) == 0 {
		if !ui.IsTerminal() {
			return ui.Die("VM name required (available: %s)", strings.Join(allVMs, ", "))
		}
		var opts []string
		for _, name := range allVMs {
			m, err := registry.Load(base, name)
			if err == nil {
				opts = append(opts, name+"\t"+registry.Label(m))
			} else {
				opts = append(opts, name)
			}
		}
		picked := prompt.MultiChoose("Select VMs to delete (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
		if len(picked) == 0 {
			ui.Info("cancelled")
			return nil
		}
		targets = picked
	}

	for _, name := range targets {
		if !registry.Exists(base, name) {
			return ui.Die("no such VM: %s (see: vmgen ls)", name)
		}
	}

	if !yes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to delete without -y when not on a terminal")
		}
		msg := fmt.Sprintf("Delete %d VM(s) (%s) and all their data?", len(targets), strings.Join(targets, ", "))
		if len(targets) == 1 {
			msg = fmt.Sprintf("Delete '%s' and all of its data?", targets[0])
		}
		if !prompt.Confirm(msg) {
			ui.Info("cancelled")
			return nil
		}
	}

	for _, name := range targets {
		m, err := registry.Load(base, name)
		if err != nil {
			ui.Warn("could not load VM %s: %v", name, err)
			continue
		}
		if vmrun.Listening(m) {
			vmrun.Kill(base, name)
		}
		vmrun.ShareDaemonsStop(base, name)
		data := filepath.Join(base, name, "data.qcow2")
		if _, err := os.Stat(data); err == nil && keep {
			os.MkdirAll(filepath.Join(base, ".data"), 0o755)
			kept := filepath.Join(base, ".data", name+".qcow2")
			if err := os.Rename(data, kept); err == nil {
				ui.Info("data disk kept at %s (a new '%s' created with --data-disk --reuse-data picks it up)", kept, name)
			}
		}
		os.RemoveAll(filepath.Join(base, name))
		for _, ext := range []string{".conf", ".sh", ".ports", ".meta", ".shares"} {
			os.Remove(filepath.Join(base, name+ext))
		}
		ui.OK("deleted %s (cached images in %s are kept)", name, filepath.Join(base, ".images"))
	}
	sshAutosync(base)
	return nil
}

// sshAutosync refreshes ~/.ssh/vmgen.conf, but only for people who opted in by creating it.
func sshAutosync(base string) {
	if _, err := os.Stat(sshconf.ConfPath()); err != nil {
		return
	}
	if _, err := sshconf.Write(base, wakeScript()); err != nil {
		ui.Warn("could not update %s", sshconf.ConfPath())
	}
}

// vmgen ssh [NAME] [-- COMMAND...]
func cmdSSH(args []string) error {
	n := ""
	if len(args) > 0 && args[0] != "--" {
		n, args = args[0], args[1:]
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	base := registry.Base()
	name, err := pickVM(base, n, "ssh", "connect to")
	if err != nil {
		return err
	}
	m, err := registry.Load(base, name)
	if err != nil {
		return err
	}
	if m.VMUser == "" {
		return ui.Die("%s has no ssh user configured (it was made from an installer or a prebuilt image). Set one up inside the VM, or use the web console.", name)
	}
	if !vmrun.Listening(m) {
		if m.IdleOn() {
			ui.Info("starting %s (it was stopped while idle)", name)
			if err := cmdStart([]string{name}); err != nil {
				return err
			}
			if m, err = registry.Load(base, name); err != nil {
				return err
			}
		}
		if !vmrun.Listening(m) {
			return ui.Die("%s is not running (start it: vmgen start %s)", name, name)
		}
	}
	nixenv.Ensure()
	var a []string
	if m.Hub == "1" {
		a = append(a, space.AgentArgs()...)
	}
	if m.Hub == "1" && len(args) == 0 {
		targetDir := hubCwd(base, name)
		if targetDir != "" {
			a = append(a, "-t", "-p", m.Port, "-i", m.KeyPath())
			a = append(a, vmrun.SSHOpts...)
			a = append(a, m.VMUser+"@localhost")
			a = append(a, fmt.Sprintf("cd %s 2>/dev/null; exec \"$SHELL\" -l", sh.Quote(targetDir)))
			return runnerExec("ssh", a)
		}
	}
	a = append(a, "-p", m.Port, "-i", m.KeyPath())
	a = append(a, vmrun.SSHOpts...)
	a = append(a, m.VMUser+"@localhost")
	a = append(a, args...)
	return runnerExec("ssh", a)
}

func hubCwd(base, name string) string {
	for _, s := range registry.Shares(base, name) {
		if s.Tag == "host" {
			pwd, err := os.Getwd()
			if err != nil {
				return ""
			}
			home, err := os.UserHomeDir()
			if err != nil || home == "" {
				return ""
			}
			if pwd == home || strings.HasPrefix(pwd, strings.TrimSuffix(home, "/")+"/") {
				return "/mnt/host" + strings.TrimPrefix(pwd, home)
			}
			return ""
		}
	}
	return ""
}

func runnerExec(name string, args []string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return ui.Die("%s not found", name)
	}
	return syscall.Exec(path, append([]string{name}, args...), os.Environ())
}
