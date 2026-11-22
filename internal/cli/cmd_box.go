package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/box"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() {
	register(cmdBox, "box")
}

func cmdBox(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "ls", "list":
		return cmdBoxLs(args)
	case "create":
		return cmdBoxCreate(args)
	case "enter", "shell":
		return cmdBoxAct("enter", args)
	case "run":
		return cmdBoxAct("run", args)
	case "start":
		return cmdBoxAct("start", args)
	case "stop":
		return cmdBoxAct("stop", args)
	case "rm", "remove", "delete":
		return cmdBoxAct("rm", args)
	case "export":
		return cmdBoxAct("export", args)
	case "-h", "--help":
		fmt.Println("usage: vmgen box create NAME [-i IMAGE] [--init] [--pkg \"git curl\"] [--isolated] [--home DIR]")
		fmt.Println("       vmgen box ls [--json]")
		fmt.Println("       vmgen box enter|shell NAME [-- cmd...]")
		fmt.Println("       vmgen box run NAME -- cmd...")
		fmt.Println("       vmgen box start|stop|rm [-y] NAME")
		fmt.Println("       vmgen box export NAME --app APP")
		return nil
	default:
		return ui.Die("usage: vmgen box create|ls|enter|run|start|stop|rm|export NAME")
	}
}

func cmdBoxLs(args []string) error {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}

	rows, err := box.ListRows("distrobox")
	if err != nil {
		return ui.Die("%v", err)
	}

	if jsonOut {
		if rows == nil {
			rows = []box.ContainerRow{}
		}
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if len(rows) == 0 {
		ui.Info("none yet")
		return nil
	}

	var b strings.Builder
	b.WriteString("NAME\tSTATE\tIMAGE\tPORTS\n")
	for _, r := range rows {
		ports := r.Ports
		if ports == "" {
			ports = "-"
		}
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\n", r.Name, r.State, r.Image, ports))
	}
	tsvOut(b.String())
	return nil
}

func cmdBoxCreate(args []string) error {
	name := ""
	img := "ubuntu:24.04"
	initFlag := false
	pkgs := ""
	isolated := false
	homeDir := ""

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "-i", "--image":
			if i+1 >= len(args) {
				return ui.Die("-i requires an argument")
			}
			img = args[i+1]
			i++
		case "--init":
			initFlag = true
		case "--pkg":
			if i+1 >= len(args) {
				return ui.Die("--pkg requires an argument")
			}
			pkgs = args[i+1]
			i++
		case "--isolated":
			isolated = true
		case "--home":
			if i+1 >= len(args) {
				return ui.Die("--home requires an argument")
			}
			homeDir = args[i+1]
			i++
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			name = a
		}
		i++
	}

	if name == "" {
		return ui.Die("usage: vmgen box create NAME [-i ubuntu:24.04] [--init] [--pkg \"git curl\"] [--isolated] [--home DIR]")
	}

	if err := box.ValidateName(name); err != nil {
		return ui.Die("%v", err)
	}
	if err := box.NeedDistrobox(); err != nil {
		return ui.Die("%v", err)
	}
	if _, err := box.Engine(); err != nil {
		return ui.Die("%v", err)
	}

	if pkgs != "" && !regexp.MustCompile(`^[A-Za-z0-9+._\ -]+$`).MatchString(pkgs) {
		return ui.Die("bad package list '%s'", pkgs)
	}

	if box.Exists("distrobox", name) {
		return ui.Die("box '%s' already exists", name)
	}

	resolvedImg, err := box.ResolveImage(img)
	if err != nil {
		return ui.Die("%v", err)
	}

	var dargs []string
	if isolated && homeDir == "" {
		homeDir = filepath.Join(registry.Base(), "boxhome", name)
	}
	if homeDir != "" {
		_ = os.MkdirAll(homeDir, 0755)
		dargs = append(dargs, "--home", homeDir)
	}
	if isolated {
		dargs = append(dargs, "--unshare-all")
	}
	if initFlag {
		dargs = append(dargs, "--init")
		if pkgs != "" {
			pkgs = "systemd " + pkgs
		} else {
			pkgs = "systemd"
		}
	}
	if pkgs != "" {
		dargs = append(dargs, "--additional-packages", pkgs)
	}

	ui.Info("creating box %s from %s (the first pull takes a while)", name, resolvedImg)
	cmdArgs := append([]string{"create", "--name", name, "--image", resolvedImg, "--yes"}, dargs...)
	c := exec.Command("distrobox", cmdArgs...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		return ui.Die("distrobox create failed: %v", err)
	}

	ui.Info("first-time setup inside the box (a few minutes: do not interrupt)")
	setupCmd := exec.Command("distrobox", "enter", "-T", name, "--", "true")
	setupCmd.Stdin = os.Stdin
	setupCmd.Stdout = os.Stdout
	setupCmd.Stderr = os.Stderr
	if err := setupCmd.Run(); err != nil {
		_ = exec.Command("distrobox", "rm", "--force", name).Run()
		return ui.Die("the first-time setup of %s failed, so the half-built box was removed. Try again with a different image", name)
	}

	ui.OK("box %s is ready:  vmgen box enter %s", name, name)
	return nil
}

func boxPick(sub string) (string, error) {
	rows, err := box.ListRows("distrobox")
	if err != nil || len(rows) == 0 {
		return "", ui.Die("nothing to %s", sub)
	}
	var choices []string
	for _, r := range rows {
		if sub == "start" && r.State == "running" {
			continue
		}
		if sub == "stop" && r.State == "stopped" {
			continue
		}
		choices = append(choices, r.Name)
	}
	if len(choices) == 0 {
		return "", ui.Die("no boxes available to %s", sub)
	}
	if len(choices) == 1 {
		return choices[0], nil
	}
	if !ui.IsTerminal() {
		return "", ui.Die("a name is required (%s)", strings.Join(choices, ", "))
	}
	picked := prompt.Choose(fmt.Sprintf("Select one to %s:", sub), choices)
	if picked == "" {
		return "", ui.Die("cancelled")
	}
	return picked, nil
}

func cmdBoxAct(sub string, args []string) error {
	if err := box.NeedDistrobox(); err != nil {
		return ui.Die("%v", err)
	}

	name := ""
	var rest []string
	forceYes := false
	app := ""

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--":
			rest = args[i+1:]
			i = len(args)
		case "-y", "--yes":
			forceYes = true
		case "--app":
			if i+1 >= len(args) {
				return ui.Die("--app requires an argument")
			}
			app = args[i+1]
			i++
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else {
				rest = append(rest, a)
			}
		}
		i++
	}

	if sub == "rm" || sub == "remove" {
		var targets []string
		if name != "" {
			targets = append([]string{name}, rest...)
		} else {
			rows, err := box.ListRows("distrobox")
			if err != nil || len(rows) == 0 {
				return ui.Die("no boxes found")
			}
			var opts []string
			for _, r := range rows {
				opts = append(opts, r.Name+"\t"+r.Image+" ("+r.State+")")
			}
			picked := prompt.MultiChoose("Select boxes to remove (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
			if len(picked) == 0 {
				ui.Info("cancelled")
				return nil
			}
			targets = picked
		}

		if !forceYes {
			if !ui.IsTerminal() {
				return ui.Die("refusing to delete without -y when not on a terminal")
			}
			msg := fmt.Sprintf("Delete %d box(es) (%s)?", len(targets), strings.Join(targets, ", "))
			if len(targets) == 1 {
				msg = fmt.Sprintf("Delete box '%s'?", targets[0])
			}
			if !prompt.Confirm(msg) {
				ui.Info("cancelled")
				return nil
			}
		}

		for _, bName := range targets {
			if err := exec.Command("distrobox", "rm", "--force", bName).Run(); err != nil {
				ui.Warn("failed to remove %s: %v", bName, err)
				continue
			}
			ui.OK("removed %s", bName)
		}
		return nil
	}

	if sub == "stop" {
		var targets []string
		if name != "" {
			targets = append([]string{name}, rest...)
		} else {
			rows, err := box.ListRows("distrobox")
			if err != nil || len(rows) == 0 {
				return ui.Die("no boxes found")
			}
			var running []string
			var opts []string
			for _, r := range rows {
				if r.State == "running" {
					running = append(running, r.Name)
					opts = append(opts, r.Name+"\t"+r.Image)
				}
			}
			if len(running) == 0 {
				ui.Info("no boxes are currently running")
				return nil
			}
			if len(running) == 1 {
				targets = running
			} else {
				if !ui.IsTerminal() {
					return ui.Die("box name required (running: %s)", strings.Join(running, ", "))
				}
				picked := prompt.MultiChoose("Select boxes to stop (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
				if len(picked) == 0 {
					ui.Info("cancelled")
					return nil
				}
				targets = picked
			}
		}

		for _, bName := range targets {
			if err := exec.Command("distrobox", "stop", "--yes", bName).Run(); err != nil {
				ui.Warn("failed to stop %s: %v", bName, err)
				continue
			}
			ui.OK("%s stopped", bName)
		}
		return nil
	}

	if name == "" {
		picked, err := boxPick(sub)
		if err != nil {
			return err
		}
		name = picked
	}

	if err := box.ValidateName(name); err != nil {
		return ui.Die("%v", err)
	}
	if !box.Exists("distrobox", name) {
		return ui.Die("no box '%s' (vmgen box ls)", name)
	}

	switch sub {
	case "enter", "shell":
		cmdArgs := []string{"enter", name}
		if len(rest) > 0 {
			cmdArgs = append(cmdArgs, "--")
			cmdArgs = append(cmdArgs, rest...)
		}
		c := exec.Command("distrobox", cmdArgs...)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	case "run":
		if len(rest) == 0 {
			return ui.Die("usage: vmgen box run NAME -- COMMAND...")
		}
		cmdArgs := append([]string{"enter", name, "--"}, rest...)
		c := exec.Command("distrobox", cmdArgs...)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	case "start":
		eng, err := box.Engine()
		if err != nil {
			return ui.Die("%v", err)
		}
		if err := exec.Command(eng, "start", name).Run(); err != nil {
			return ui.Die("failed to start %s: %v", name, err)
		}
		ui.OK("%s started", name)
		return nil
	case "export":
		if app == "" || !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(app) {
			return ui.Die("usage: vmgen box export NAME --app APP   (adds APP from the box to your application menu)")
		}
		c := exec.Command("distrobox", "enter", name, "--", "distrobox-export", "--app", app)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	}
	return nil
}
