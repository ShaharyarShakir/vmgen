package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vmgen/internal/hostdeps"
	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/ui"
)

// vmgen setup --install | --deps | --dry-run [-y] [--all] [--try-unverified]; everything else about setup is still the bash version.
//
//	--install          install what is missing (asks first, or -y)
//	--dry-run, --deps  only print the commands; nothing is installed or downloaded
//	--all              also the optional tools (microVMs, boxes, ...); by default only required and recommended ones
//	--try-unverified   also use package names that were not looked up in the distro's index
func cmdSetup(args []string) error {
	var install, dry, yes, all, unverified, refresh bool
	for _, a := range args {
		switch a {
		case "--install":
			install = true
		case "--deps", "--dry-run":
			dry = true
		case "-y", "--yes":
			yes = true
		case "--all":
			all = true
		case "--try-unverified":
			unverified = true
		case "--refresh":
			refresh = true
		case "-h", "--help":
			fmt.Println("usage: vmgen setup [--install [-y]] [--deps|--dry-run] [--all] [--refresh]")
			return nil
		default:
			return ui.Die("unknown option: %s", a)
		}
	}
	if refresh {
		cacheDir := os.Getenv("XDG_CACHE_HOME")
		if cacheDir == "" {
			h, _ := os.UserHomeDir()
			cacheDir = filepath.Join(h, ".cache")
		}
		matches, _ := filepath.Glob(filepath.Join(cacheDir, "vmgen", "path*"))
		for _, m := range matches {
			_ = os.Remove(m)
		}
		ui.Info("dependency cache cleared; fetching again")
	}
	level := hostdeps.Recommended
	if all {
		level = hostdeps.Optional
	}
	mgr := hostdeps.Detect()
	hostdeps.AddToolsToPath()
	if mgr.Name == "nix" {
		nixenv.Ensure() // the same bootstrap every other command uses, so what is checked below is what vmgen will really see
	}
	missing := hostdeps.Missing(level)
	if len(missing) == 0 {
		ui.OK("every program vmgen needs is already installed")
		return nil
	}
	var names []string
	for _, t := range missing {
		names = append(names, t.Cmd)
	}
	ui.Info("host: %s; missing: %s", mgr.Name, strings.Join(names, " "))
	if mgr.Name == "nix" {
		ui.Warn("these are still missing after the nix-shell bootstrap (no network, or not in the package list): %s", strings.Join(names, " "))
		ui.Info("vmgen setup --refresh retries the bootstrap")
		return &ui.Fatal{Code: 1}
	}
	if mgr.Name == "unknown" {
		return ui.Die("no supported package manager found (apt, dnf, pacman or zypper): install these programs yourself: %s", strings.Join(names, " "))
	}

	plan := hostdeps.Plan(mgr, missing, hostdeps.Options{TryUnverified: unverified})
	for _, l := range plan.Unverified {
		ui.Warn("not installed, package name unconfirmed: %s", l)
	}
	for _, l := range plan.Manual {
		ui.Warn("no package, do it by hand: %s", l)
	}
	if len(plan.Unverified) > 0 {
		ui.Info("--try-unverified uses the guessed names anyway")
	}

	var cmd []string
	if len(plan.Packages) > 0 {
		priv, err := hostdeps.Privilege()
		if err != nil {
			if !dry {
				return ui.Die("%v", err)
			}
			ui.Warn("%v (showing sudo)", err)
			priv = []string{"sudo"}
		}
		cmd = hostdeps.InstallCommand(mgr, priv, plan.Packages)
	}
	if dry {
		if cmd != nil {
			fmt.Println(hostdeps.Display(cmd))
		}
		if plan.Quickemu {
			fmt.Fprintf(os.Stderr, "quickemu %s: vmgen setup --install downloads it from github.com/quickemu-project/quickemu and checks its sha256\n", hostdeps.QuickemuVersion)
		}
		return nil
	}

	if !install {
		if cmd != nil {
			ui.Info("to install: run 'vmgen setup --install' (or --deps to view commands)")
		}
		return nil
	}

	if cmd != nil {
		ui.Info("will run: %s", hostdeps.Display(cmd))
		if !yes {
			if !ui.IsTerminal() {
				return ui.Die("refusing to install packages without -y when not on a terminal")
			}
			if !prompt.Confirm("Install these packages?") {
				ui.Info("cancelled")
				return nil
			}
		}
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return ui.Die("the package manager failed: %v", err)
		}
	}
	if plan.Quickemu {
		if err := hostdeps.FetchQuickemu(func(s string) { ui.Info("%s", s) }); err != nil {
			return ui.Die("quickemu: %v", err)
		}
		ui.OK("quickemu %s installed in %s/bin (vmgen finds it there)", hostdeps.QuickemuVersion, hostdeps.ToolsDir())
	}
	hostdeps.AddToolsToPath()
	if left := hostdeps.Missing(level); len(left) > 0 {
		var l []string
		for _, t := range left {
			l = append(l, t.Cmd)
		}
		ui.Warn("still missing: %s", strings.Join(l, " "))
		return &ui.Fatal{Code: 1}
	}
	ui.OK("all set")
	return nil
}
