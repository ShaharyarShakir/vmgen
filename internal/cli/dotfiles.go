package cli

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"vmgen/internal/sh"

	"vmgen/internal/dotfiles"
	"vmgen/internal/hub"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var usernameRegex = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)

// defaultDotfilesDir is the dotfiles folder shipped with vmgen (VMGEN_DOTFILES
// overrides it, like --dotfiles does on the command line).
func defaultDotfilesDir() string {
	return dotfiles.DefaultDir()
}

func guestDotfilesScript(user, dir string) (string, error) {
	return dotfiles.GuestScript(user, dir)
}

func cmdDotfiles(args []string) error {
	dots := ""
	dotsGiven := false
	user := ""
	all := false
	var names []string

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--dotfiles":
			i++
			if i >= len(args) {
				return ui.Die("missing argument for --dotfiles")
			}
			dots = args[i]
			dotsGiven = true
		case "-u", "--user":
			i++
			if i >= len(args) {
				return ui.Die("missing argument for --user")
			}
			user = args[i]
		case "--all":
			all = true
		case "-h", "--help":
			fmt.Println("usage: vmgen dotfiles [NAME...] [--all] [--dotfiles DIR] [-u USER]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s (try: vmgen dotfiles --help)", a)
			}
			names = append(names, a)
		}
		i++
	}

	if user != "" && !usernameRegex.MatchString(user) {
		return ui.Die("bad username '%s'", user)
	}

	base := registry.Base()
	if all {
		if len(names) > 0 {
			return ui.Die("usage: vmgen dotfiles --all   (or name the VMs: vmgen dotfiles web-1 web-2)")
		}
		names = registry.Names(base)
		for _, sn := range space.Names(base) {
			names = append(names, sn)
		}
		if len(names) == 0 {
			return ui.Die("no VMs or spaces yet")
		}
	} else if len(names) == 0 {
		picked, err := pickVM(base, "", "ssh", "install the dotfiles in")
		if err != nil {
			return err
		}
		names = []string{picked}
	}

	if dotsGiven {
		if dots == "none" {
			dots = ""
		}
		if dots != "" {
			if st, err := os.Stat(dots); err != nil || !st.IsDir() {
				return ui.Die("dotfiles folder not found: %s", dots)
			}
		}
	} else {
		dots = defaultDotfilesDir()
		if dots == "" {
			ui.Warn("no dotfiles-vmgen folder found: only zsh is installed (set VMGEN_DOTFILES or pass --dotfiles DIR)")
		}
	}

	failed := 0
	for _, n := range names {
		if err := dotfilesVM(base, n, dots, user, all); err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			failed++
		}
	}
	if failed > 0 {
		return ui.Die("%d VM(s)/space(s) could not be updated", failed)
	}
	return nil
}

func dotfilesSpace(base, name, dots, wantUser string) error {
	sp, err := space.Load(base, name)
	if err != nil {
		return err
	}

	u := wantUser
	if u == "" {
		u = hub.MachineUser(base, sp.Hub, sp.Machine)
	}
	if u == "" {
		u = sh.EnvUser()
		if u == "" {
			u = "dev"
		}
	}

	msg := "installing zsh in space " + name + " as " + u
	if dots != "" {
		msg = "installing zsh and the dotfiles in space " + name + " as " + u
	}
	ui.Info("%s", msg)

	script, err := dotfiles.GuestScript(u, dots)
	if err != nil {
		return err
	}

	runCmd := fmt.Sprintf("sudo systemd-run -M %s --pipe --wait bash -s", sp.Machine)
	if space.MachineState(base, sp.Hub, sp.Machine) != "running" {
		runCmd = fmt.Sprintf("sudo systemd-nspawn -q -D /var/lib/machines/%s --pipe bash -s", sp.Machine)
	}

	cmd, err := space.HubSSH(base, sp.Hub, false, runCmd)
	if err != nil {
		return err
	}
	cmd.Stdin = strings.NewReader(script)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return ui.Die("failed to install dotfiles in space %s: %v", name, err)
	}

	if dots != "" {
		ui.OK("space %s now uses zsh and the dotfiles from %s", name, dots)
	} else {
		ui.OK("space %s now uses zsh", name)
	}
	return nil
}

func dotfilesVM(base, name, dots, wantUser string, skip bool) error {
	if space.Exists(base, name) {
		return dotfilesSpace(base, name, dots, wantUser)
	}
	if strings.HasPrefix(name, "sp-") && space.Exists(base, strings.TrimPrefix(name, "sp-")) {
		return dotfilesSpace(base, strings.TrimPrefix(name, "sp-"), dots, wantUser)
	}

	m, err := registry.Load(base, name)
	if err != nil {
		if skip {
			ui.Warn("%s not found: skipped", name)
			return nil
		}
		return ui.Die("no such VM: %s (see: vmgen ls)", name)
	}

	u := wantUser
	if u == "" {
		u = m.VMUser
	}
	if u == "" {
		if skip {
			ui.Warn("%s has no ssh user (installer or prebuilt image): skipped", name)
			return nil
		}
		return ui.Die("%s has no ssh user configured", name)
	}

	if !vmrun.Listening(m) {
		if m.IdleOn() {
			ui.Info("starting %s (it was stopped while idle)", name)
			if err := cmdStart([]string{name}); err != nil {
				if skip {
					ui.Warn("could not start %s: skipped", name)
					return nil
				}
				return err
			}
			if m, err = registry.Load(base, name); err != nil {
				return err
			}
		}
		if !vmrun.Listening(m) {
			if skip {
				ui.Warn("%s is not running (start it: vmgen start %s): skipped", name, name)
				return nil
			}
			return ui.Die("%s is not running (start it: vmgen start %s)", name, name)
		}
	}

	scriptContent, err := guestDotfilesScript(u, dots)
	if err != nil {
		return err
	}

	msg := "installing zsh in " + name + " as " + u
	if dots != "" {
		msg = "installing zsh and the dotfiles in " + name + " as " + u
	}
	ui.Info("%s", msg)

	sshArgs := []string{
		"-p", m.Port,
		"-i", m.KeyPath(),
		"-o", "BatchMode=yes",
	}
	sshArgs = append(sshArgs, vmrun.SSHOpts...)
	sshArgs = append(sshArgs, fmt.Sprintf("%s@localhost", u), "sudo -n bash -s")

	cmd := exec.Command("ssh", sshArgs...)
	cmd.Stdin = strings.NewReader(scriptContent)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		if skip {
			ui.Warn("%s: the setup failed; %s needs passwordless sudo", name, u)
			return err
		}
		return ui.Die("%s: the setup failed; %s needs passwordless sudo (cloud-init sets it)", name, u)
	}

	if dots != "" {
		ui.OK("%s now uses zsh and the dotfiles from %s", name, dots)
	} else {
		ui.OK("%s now uses zsh", name)
	}
	return nil
}
