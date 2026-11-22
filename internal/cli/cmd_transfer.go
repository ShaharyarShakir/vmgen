package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func cmdPush(args []string) error {
	return cmdTransfer("push", args)
}

func cmdPull(args []string) error {
	return cmdTransfer("pull", args)
}

func cmdTransfer(dir string, args []string) error {
	var pos, excl []string
	var delete, gitignore, watch, dry bool

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--exclude":
			i++
			if i < len(args) {
				excl = append(excl, args[i])
			}
		case "--delete":
			delete = true
		case "--gitignore":
			gitignore = true
		case "-w", "--watch":
			watch = true
		case "-n", "--dry-run":
			dry = true
		case "-h", "--help":
			if dir == "push" {
				fmt.Println("usage: vmgen push [VM] SRC [DEST] [--watch] [--exclude PAT] [--gitignore] [--delete] [-n]")
			} else {
				fmt.Println("usage: vmgen pull VM REMOTE [LOCAL] [--exclude PAT] [--delete] [-n]")
			}
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			pos = append(pos, a)
		}
		i++
	}

	if _, err := exec.LookPath("rsync"); err != nil {
		return ui.Die("rsync not found on this machine")
	}
	if watch && dir != "push" {
		return ui.Die("--watch only works with push")
	}

	base := registry.Base()
	var vm, src, dest string

	if len(pos) > 0 && registry.Exists(base, pos[0]) {
		vm = pos[0]
		pos = pos[1:]
	} else if dir == "push" && ui.IsTerminal() && len(pos) > 0 && fileExists(pos[0]) {
		var err error
		vm, err = pickVM(base, "", "ssh", "copy to")
		if err != nil {
			return err
		}
	} else if len(pos) >= 2 {
		return ui.Die("no such VM: %s (see: vmgen ls)", pos[0])
	} else {
		if dir == "push" {
			return ui.Die("usage: vmgen push [VM] SRC [DEST]")
		}
		return ui.Die("usage: vmgen pull VM REMOTE [LOCAL]")
	}

	if vm == "" {
		if dir == "push" {
			return ui.Die("usage: vmgen push [VM] SRC [DEST]")
		}
		return ui.Die("usage: vmgen pull VM REMOTE [LOCAL]")
	}

	if len(pos) == 0 {
		if dir == "push" {
			return ui.Die("usage: vmgen push [VM] SRC [DEST]")
		}
		return ui.Die("usage: vmgen pull VM REMOTE [LOCAL]")
	}

	src = pos[0]
	if len(pos) > 1 {
		dest = pos[1]
	}

	if dir == "push" {
		if _, err := os.Stat(src); err != nil {
			return ui.Die("no such path: %s", src)
		}
	}

	m, err := registry.Load(base, vm)
	if err != nil {
		return ui.Die("no such VM: %s", vm)
	}
	if m.VMUser == "" {
		return ui.Die("%s has no ssh user configured", vm)
	}

	if !vmrun.Listening(m) {
		if m.IdleOn() {
			ui.Info("starting %s (it was stopped while idle)", vm)
			if err := cmdStart([]string{vm}); err != nil {
				return err
			}
			if m, err = registry.Load(base, vm); err != nil {
				return err
			}
		}
		if !vmrun.Listening(m) {
			return ui.Die("%s is not running (start it: vmgen start %s)", vm, vm)
		}
	}

	// --delete safety check
	if delete && strings.HasSuffix(src, "/") {
		switch dest {
		case "", "~", "~/", ".", "./", "/":
			return ui.Die("--delete with a trailing-slash source needs an explicit destination directory (refusing to mirror into '%s')", dest)
		}
	}

	if err := ensureRemoteRsync(m); err != nil {
		return err
	}

	sshCmd := fmt.Sprintf("ssh -p %s -i %s %s", m.Port, m.KeyPath(), strings.Join(vmrun.SSHOpts, " "))
	rargs := []string{"-az", "-e", sshCmd}
	if ui.IsTerminal() {
		rargs = append(rargs, "--info=progress2")
	}
	for _, e := range excl {
		rargs = append(rargs, "--exclude="+e)
	}
	if gitignore {
		rargs = append(rargs, "--filter=:- .gitignore")
	}
	if delete {
		rargs = append(rargs, "--delete")
	}
	if dry {
		rargs = append(rargs, "-n", "-v")
	}

	var from, to string
	if dir == "push" {
		from = src
		destDir := dest
		if destDir == "" {
			destDir = "."
		}
		to = fmt.Sprintf("%s@localhost:%s/", m.VMUser, destDir)
	} else {
		from = fmt.Sprintf("%s@localhost:%s", m.VMUser, src)
		to = dest
		if to == "" {
			to = "."
		}
	}

	if !watch {
		cmdArgs := append(rargs, "--", from, to)
		c := exec.Command("rsync", cmdArgs...)
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return ui.Die("rsync failed: %v", err)
		}
		if dry {
			ui.Info("dry run only; nothing was copied")
		} else {
			ui.OK("%s: %s -> %s", dir, from, to)
		}
		return nil
	}

	ui.Info("watching %s; syncing to %s on every change (Ctrl-C to stop)", src, vm)
	limit := 0
	if lim := os.Getenv("VMGEN_WATCH_LIMIT"); lim != "" {
		limit, _ = strconv.Atoi(lim)
	}
	interval := 2
	if iv := os.Getenv("VMGEN_WATCH_INTERVAL"); iv != "" {
		if n, err := strconv.Atoi(iv); err == nil && n > 0 {
			interval = n
		}
	}

	n := 0
	for {
		cmdArgs := append(rargs, "--", from, to)
		c := exec.Command("rsync", cmdArgs...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			ui.Warn("sync failed (will retry)")
		}
		n++
		if limit > 0 && n >= limit {
			break
		}
		if _, err := exec.LookPath("inotifywait"); err == nil {
			_ = exec.Command("inotifywait", "-qq", "-r", "-e", "modify,create,delete,move", "--timeout", "30", src).Run()
			time.Sleep(500 * time.Millisecond)
		} else {
			time.Sleep(time.Duration(interval) * time.Second)
		}
	}
	return nil
}

func ensureRemoteRsync(m *registry.Meta) error {
	sshBaseArgs := []string{
		"-p", m.Port,
		"-i", m.KeyPath(),
		"-o", "BatchMode=yes",
	}
	sshBaseArgs = append(sshBaseArgs, vmrun.SSHOpts...)
	sshTarget := fmt.Sprintf("%s@localhost", m.VMUser)

	checkCmd := append(sshBaseArgs, sshTarget, "command -v rsync >/dev/null")
	if err := exec.Command("ssh", checkCmd...).Run(); err == nil {
		return nil
	}

	ui.Info("installing rsync in %s (one time)", m.Name)
	installScript := `if command -v apt-get >/dev/null; then sudo apt-get update -qq && sudo apt-get install -y -qq rsync;
elif command -v dnf >/dev/null; then sudo dnf install -y -q rsync;
elif command -v pacman >/dev/null; then sudo pacman -S --noconfirm rsync || sudo pacman -Sy --noconfirm rsync;
elif command -v zypper >/dev/null; then sudo zypper --non-interactive install rsync;
elif command -v apk >/dev/null; then sudo apk add --no-cache rsync;
else exit 3; fi`

	installCmd := append(sshBaseArgs, sshTarget, installScript)
	if err := exec.Command("ssh", installCmd...).Run(); err != nil {
		return ui.Die("could not install rsync in %s; install it there and retry", m.Name)
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
