package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"vmgen/internal/hub"
	"vmgen/internal/registry"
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
	case "-h", "--help":
		fmt.Println("usage: vmgen hub create [NAME] [-d DISTRO] [-r RAM] [-c CPUS] [-s SIZE] [--data 60G] [--no-idle] [--no-host]")
		fmt.Println("       vmgen hub ls")
		return nil
	default:
		return ui.Die("usage: vmgen hub create|ls")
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
	host := true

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
		case "--no-host":
			host = false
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

	if host {
		home := os.Getenv("HOME")
		if home != "" {
			ui.Info("sharing %s at /mnt/host (restarting %s once to attach it)", home, hn)
			if err := cmdShare([]string{"add", hn, home, "/mnt/host", "--tag", "host", "--raw", "--restart"}); err != nil {
				ui.Warn("could not add host share: %v", err)
			}
		}
	}

	return nil
}
