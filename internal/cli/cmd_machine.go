package cli

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"vmgen/internal/hub"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

func init() {
	register(cmdMachine, "machine")
}

var machineNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

func cmdMachine(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "ls", "list":
		return cmdMachineLs(args)
	case "distros":
		return cmdMachineDistros()
	case "start":
		return cmdMachineStart(args)
	case "stop":
		return cmdMachineStop(args)
	case "rm", "remove", "delete":
		return cmdMachineRm(args)
	case "enter", "shell":
		return cmdMachineEnter(args)
	case "run":
		return cmdMachineRun(args)
	case "create":
		return cmdMachineCreate(args)
	case "-h", "--help":
		fmt.Println("usage: vmgen machine create NAME [--hub H] [-d DISTRO] [-u USER] [-e \"pkgs\"] [-S script] [--dotfiles DIR|--no-dotfiles]")
		fmt.Println("       vmgen machine ls [--json] [--hub H]")
		fmt.Println("       vmgen machine distros")
		fmt.Println("       vmgen machine start|stop|rm|enter|run NAME [--hub H]")
		return nil
	default:
		return ui.Die("usage: vmgen machine create|ls|distros|start|stop|rm|enter|run NAME [--hub H]")
	}
}

func cmdMachineDistros() error {
	for _, c := range hub.MachineChoices {
		fmt.Printf("%s %s\n", c.ID, c.Label)
	}
	fmt.Println("(also any fedora:NN, ubuntu:YY.MM or debian codename)")
	return nil
}

func cmdMachineLs(args []string) error {
	jsonOut := false
	specificHub := ""

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--json":
			jsonOut = true
		case "--hub":
			if i+1 >= len(args) {
				return ui.Die("--hub requires an argument")
			}
			specificHub = args[i+1]
			i++
		}
		i++
	}

	base := registry.Base()
	machines, err := hub.MachineList(base, specificHub)
	if err != nil {
		return err
	}

	if jsonOut {
		if machines == nil {
			machines = []hub.Machine{}
		}
		b, _ := json.MarshalIndent(machines, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if len(machines) == 0 {
		ui.Info("no machines (or no running hub). Create one: vmgen machine create NAME")
		return nil
	}

	var b strings.Builder
	b.WriteString("HUB\tMACHINE\tSTATE\tDISTRO\tUSER\n")
	for _, m := range machines {
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\t%s\n", m.Hub, m.Name, m.State, m.Distro, m.User))
	}
	tsvOut(b.String())
	return nil
}

func resolveMachineArgs(args []string, sub string) (h, m string, rest []string, forceYes bool, err error) {
	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--hub":
			if i+1 >= len(args) {
				return "", "", nil, false, ui.Die("--hub requires an argument")
			}
			h = args[i+1]
			i++
		case "--":
			rest = args[i+1:]
			i = len(args)
		case "-y", "--yes":
			forceYes = true
		default:
			if strings.HasPrefix(a, "-") {
				return "", "", nil, false, ui.Die("unknown option: %s", a)
			}
			if m == "" {
				m = a
			} else {
				rest = append(rest, a)
			}
		}
		i++
	}

	base := registry.Base()
	if m == "" {
		// Picker
		machines, err := hub.MachineList(base, h)
		if err != nil || len(machines) == 0 {
			return "", "", nil, false, ui.Die("usage: vmgen machine %s NAME [--hub H]", sub)
		}
		var choices []string
		for _, mach := range machines {
			if sub == "start" && mach.State == "running" {
				continue
			}
			choices = append(choices, mach.Name)
		}
		if len(choices) == 0 {
			return "", "", nil, false, ui.Die("no machines available to %s", sub)
		}
		if len(choices) == 1 {
			m = choices[0]
		} else {
			if !ui.IsTerminal() {
				return "", "", nil, false, ui.Die("machine name is required: %s", strings.Join(choices, ", "))
			}
			m = prompt.Choose(fmt.Sprintf("Select machine to %s:", sub), choices)
			if m == "" {
				return "", "", nil, false, ui.Die("cancelled")
			}
		}
	}

	if !machineNameRe.MatchString(m) {
		return "", "", nil, false, ui.Die("machine name '%s': lowercase letters, digits and hyphens (max 31)", m)
	}

	targetHub, err := hub.PickHub(base, h)
	if err != nil {
		return "", "", nil, false, err
	}

	return targetHub, m, rest, forceYes, nil
}

func cmdMachineStart(args []string) error {
	base := registry.Base()
	h, m, _, _, err := resolveMachineArgs(args, "start")
	if err != nil {
		return err
	}

	if err := hub.ShareNet(base, h, m); err != nil {
		return err
	}

	hub.EnsureMachineBinds(base, h, m)
	_ = hub.SyncMachineGitConfig(base, h, m, "")

	cmd, err := space.HubSudo(base, h, false, "machinectl", "start", m)
	if err != nil {
		return ui.Die("%v", err)
	}
	if err := cmd.Run(); err != nil {
		return ui.Die("failed to start %s in %s: %v", m, h, err)
	}

	ui.OK("%s started in %s", m, h)
	return nil
}

func cmdMachineStop(args []string) error {
	base := registry.Base()
	h, m, _, _, err := resolveMachineArgs(args, "stop")
	if err != nil {
		return err
	}

	cmd, err := space.HubSudo(base, h, false, "machinectl", "poweroff", m)
	if err != nil {
		return ui.Die("%v", err)
	}
	if err := cmd.Run(); err != nil {
		return ui.Die("failed to stop %s: %v", m, err)
	}

	ui.OK("%s is shutting down", m)
	return nil
}

func cmdMachineRm(args []string) error {
	base := registry.Base()
	var targets []string
	h := ""
	forceYes := false
	all := false

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--hub":
			if i+1 < len(args) {
				h = args[i+1]
				i++
			}
		case "-y", "--yes":
			forceYes = true
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
		i++
	}

	targetHub, err := hub.PickHub(base, h)
	if err != nil {
		return err
	}

	machines, err := hub.MachineList(base, targetHub)
	if err != nil || len(machines) == 0 {
		return ui.Die("no machines found in hub %s", targetHub)
	}

	if all {
		for _, mach := range machines {
			targets = append(targets, mach.Name)
		}
	} else if len(targets) == 0 {
		if !ui.IsTerminal() {
			var names []string
			for _, mach := range machines {
				names = append(names, mach.Name)
			}
			return ui.Die("machine name is required: %s", strings.Join(names, ", "))
		}
		var opts []string
		for _, mach := range machines {
			opts = append(opts, mach.Name+"\t"+mach.Distro+" ("+mach.State+")")
		}
		picked := prompt.MultiChoose("Select machines to remove (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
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
		msg := fmt.Sprintf("Delete %d machine(s) (%s) and their files in %s?", len(targets), strings.Join(targets, ", "), targetHub)
		if len(targets) == 1 {
			msg = fmt.Sprintf("Delete machine '%s' and its files in %s?", targets[0], targetHub)
		}
		if !prompt.Confirm(msg) {
			ui.Info("cancelled")
			return nil
		}
	}

	for _, m := range targets {
		termCmd, _ := space.HubSudo(base, targetHub, false, "machinectl", "terminate", m)
		if termCmd != nil {
			_ = termCmd.Run()
		}
		rmCmd, err := space.HubSudo(base, targetHub, false, "rm", "-rf",
			fmt.Sprintf("/var/lib/machines/%s", m),
			fmt.Sprintf("/var/lib/machines/.vmgen/%s.env", m),
			fmt.Sprintf("/etc/systemd/nspawn/%s.nspawn", m),
			fmt.Sprintf("/etc/systemd/system/systemd-nspawn@%s.service.d", m),
		)
		if err != nil || rmCmd.Run() != nil {
			ui.Warn("failed to remove %s in %s", m, targetHub)
			continue
		}
		ui.OK("removed %s", m)
	}
	return nil
}

func cmdMachineEnter(args []string) error {
	base := registry.Base()
	h, m, rest, _, err := resolveMachineArgs(args, "enter")
	if err != nil {
		return err
	}

	if err := hub.WaitMachine(base, h, m); err != nil {
		return ui.Die("%v", err)
	}

	return hub.ExecMachine(base, h, m, true, rest...)
}

func cmdMachineRun(args []string) error {
	base := registry.Base()
	h, m, rest, _, err := resolveMachineArgs(args, "run")
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return ui.Die("usage: vmgen machine run NAME -- COMMAND...")
	}

	if err := hub.WaitMachine(base, h, m); err != nil {
		return ui.Die("%v", err)
	}

	return hub.ExecMachine(base, h, m, false, rest...)
}

func cmdMachineCreate(args []string) error {
	var opts hub.CreateOpts
	var name string

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--hub":
			if i+1 >= len(args) {
				return ui.Die("--hub requires an argument")
			}
			opts.Hub = args[i+1]
			i++
		case "-d", "--distro":
			if i+1 >= len(args) {
				return ui.Die("-d requires an argument")
			}
			opts.Distro = args[i+1]
			i++
		case "-u", "--user":
			if i+1 >= len(args) {
				return ui.Die("-u requires an argument")
			}
			opts.User = args[i+1]
			i++
		case "--no-host":
			opts.NoHost = true
		case "-e", "--packages":
			if i+1 >= len(args) {
				return ui.Die("-e requires an argument")
			}
			opts.Packages = args[i+1]
			i++
		case "-S", "--script":
			if i+1 >= len(args) {
				return ui.Die("-S requires an argument")
			}
			opts.Scripts = append(opts.Scripts, args[i+1])
			i++
		case "-B", "--bind":
			if i+1 >= len(args) {
				return ui.Die("-B requires an argument")
			}
			opts.Binds = append(opts.Binds, args[i+1])
			i++
		case "--hub-bind":
			if i+1 >= len(args) {
				return ui.Die("--hub-bind requires an argument")
			}
			opts.HubBinds = append(opts.HubBinds, args[i+1])
			i++
		case "--env":
			if i+1 >= len(args) {
				return ui.Die("--env requires an argument")
			}
			opts.Envs = append(opts.Envs, args[i+1])
			i++
		case "--dotfiles":
			if i+1 >= len(args) {
				return ui.Die("--dotfiles requires an argument")
			}
			opts.Dotfiles = args[i+1]
			i++
		case "--no-dotfiles":
			opts.NoDotfiles = true
		case "-h", "--help":
			fmt.Println("usage: vmgen machine create NAME [--hub H] [-d DISTRO] [-u USER] [-e \"pkgs\"] [-S script] [--dotfiles DIR|--no-dotfiles]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else {
				return ui.Die("unexpected argument: %s", a)
			}
		}
		i++
	}

	if name == "" {
		return ui.Die("usage: vmgen machine create NAME [--hub H] [-d DISTRO] [-u USER] [-e \"pkgs\"] [-S script] [--dotfiles DIR|--no-dotfiles]")
	}

	base := registry.Base()
	return hub.Create(base, name, opts)
}
