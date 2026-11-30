package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"vmgen/internal/hub"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func init() {
	register(cmdHub, "hub")
}

func cmdHub(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "ls", "list":
		return cmdHubLs(args)
	case "create":
		return cmdHubCreate(args)
	case "projects":
		return cmdHubProjects(args)
	case "-h", "--help":
		fmt.Println("usage: vmgen hub create [NAME] [-d DISTRO] [-r RAM] [-c CPUS] [-s SIZE] [--data 60G] [--no-idle] [--projects DIR]...")
		fmt.Println("       vmgen hub projects [HUB] [DIR...] [--restart]   show or replace the folders the hub sees")
		fmt.Println("       vmgen hub ls")
		return nil
	default:
		return ui.Die("usage: vmgen hub create|ls|projects")
	}
}

func cmdHubLs(args []string) error {
	base := registry.Base()
	hubNames := hub.HubNames(base)
	if len(hubNames) == 0 {
		ui.Info("no hubs yet (create one: vmgen hub create)")
		return nil
	}

	var b strings.Builder
	b.WriteString("HUB\tSTATE\tMACHINES\n")
	for _, n := range hubNames {
		m, err := registry.Load(base, n)
		if err != nil {
			continue
		}
		st := "stopped"
		count := "-"
		if vmrun.Listening(m) {
			st = "running"
			c := hub.MachineCount(base, n)
			if c >= 0 {
				count = strconv.Itoa(c)
			} else {
				count = "?"
			}
		}
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\n", n, st, count))
	}
	tsvOut(b.String())
	return nil
}

func cmdHubCreate(args []string) error {
	hn := "hub"
	dist := "fedora"
	ram := "8G"
	cpus := "4"
	size := "20G"
	data := "60G"
	idle := []string{"--idle", "30"}
	var projects []string

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "-d":
			if i+1 >= len(args) {
				return ui.Die("-d requires an argument")
			}
			dist = args[i+1]
			i++
		case "-r":
			if i+1 >= len(args) {
				return ui.Die("-r requires an argument")
			}
			ram = args[i+1]
			i++
		case "-c":
			if i+1 >= len(args) {
				return ui.Die("-c requires an argument")
			}
			cpus = args[i+1]
			i++
		case "-s":
			if i+1 >= len(args) {
				return ui.Die("-s requires an argument")
			}
			size = args[i+1]
			i++
		case "--data":
			if i+1 >= len(args) {
				return ui.Die("--data requires an argument")
			}
			data = args[i+1]
			i++
		case "--no-idle":
			idle = nil
		case "--no-host": // the default: nothing is shared without --projects
			projects = nil
		case "--projects":
			if i+1 >= len(args) {
				return ui.Die("--projects requires a folder")
			}
			projects = append(projects, args[i+1])
			i++
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			hn = a
		}
		i++
	}

	var hpk string
	distPrefix := dist
	if idx := strings.Index(dist, ":"); idx >= 0 {
		distPrefix = dist[:idx]
	}
	switch distPrefix {
	case "ubuntu", "debian":
		hpk = "systemd-container debootstrap podman xauth"
	case "fedora":
		hpk = "systemd-container podman xorg-x11-xauth"
	case "arch":
		hpk = "podman xorg-xauth"
	default:
		return ui.Die("a hub can be fedora, arch, ubuntu or debian: -d fedora (default), -d arch, -d ubuntu:26.04, -d debian:13")
	}

	// check the folders before the VM is built
	hostShares, err := hub.ProjectShares(os.Getenv("HOME"), registry.Base(), projects)
	if err != nil {
		return ui.Die("%v", err)
	}

	createArgs := []string{
		"-n", hn,
		"-d", dist,
		"-r", ram,
		"-c", cpus,
		"-s", size,
		"--data-disk", data,
		"--hub",
		"--auto-forward",
		"-e", hpk,
		"-y",
	}
	createArgs = append(createArgs, idle...)

	if err := cmdCreate(createArgs); err != nil {
		return err
	}

	if len(hostShares) == 0 {
		ui.Info("%s sees none of your folders. Spaces need one: vmgen hub projects %s DIR --restart", hn, hn)
		return nil
	}
	if err := setHostShares(registry.Base(), hn, hostShares, true); err != nil {
		ui.Warn("could not add the project folders: %v", err)
	}
	return nil
}

// setHostShares replaces the folders of this computer that a hub sees, keeping its other shares.
func setHostShares(base, hn string, hostShares []registry.Share, restart bool) error {
	m, err := registry.Load(base, hn)
	if err != nil {
		return err
	}
	list := hostShares
	for _, s := range registry.Shares(base, hn) {
		if len(hub.HostShares([]registry.Share{s})) == 0 {
			list = append(list, s)
		}
	}
	if err := registry.WriteShares(base, hn, list); err != nil {
		return err
	}
	if err := registry.WriteConf(base, m, m.Forwards()); err != nil {
		return err
	}
	for _, s := range hostShares {
		ui.OK("%s sees %s at %s", hn, s.HostPath, s.GuestPath)
	}
	return restartIfRunning(base, m, restart)
}

// vmgen hub projects [HUB] [DIR...] [--restart]
func cmdHubProjects(args []string) error {
	base := registry.Base()
	var pos []string
	restart := false
	for _, a := range args {
		switch {
		case a == "--restart":
			restart = true
		case strings.HasPrefix(a, "-"):
			return ui.Die("unknown option: %s", a)
		default:
			pos = append(pos, a)
		}
	}
	named := ""
	if len(pos) > 0 && registry.Exists(base, pos[0]) {
		named, pos = pos[0], pos[1:]
	}
	hn, err := hub.PickHub(base, named)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		shares := hub.HostShares(registry.Shares(base, hn))
		if len(shares) == 0 {
			ui.Info("%s sees none of your folders", hn)
		}
		for _, s := range shares {
			fmt.Printf("%s -> %s\n", s.HostPath, s.GuestPath)
		}
		return nil
	}
	shares, err := hub.ProjectShares(os.Getenv("HOME"), base, pos)
	if err != nil {
		return ui.Die("%v", err)
	}
	// a space whose folder is no longer shared would not start again
	for _, n := range space.Names(base) {
		if sp, err := space.Load(base, n); err == nil && sp.Hub == hn {
			if _, ok := hub.HubPath(shares, sp.Folder); !ok {
				ui.Warn("space %s uses %s, which the hub will no longer see: it will not start", sp.Name, sp.Folder)
			}
		}
	}
	return setHostShares(base, hn, shares, restart)
}
