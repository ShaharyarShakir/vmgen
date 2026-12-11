package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdEnv, "env") }

const envUsage = `usage: vmgen env new NAME [FOLDER] -l LAYER[,LAYER...] [-p PORT,...] [-m MiB] [-c CPUS]
       vmgen env shell NAME             boot it and get a shell; "exit" powers it off
       vmgen env run NAME -- COMMAND    boot it, run one command, power it off
       vmgen env ls | layers | rm NAME [-y]

A layer is a ready-made name (see "env layers"), apt:PACKAGE, mise:TOOL[@VERSION],
image:REF=/PATH (copied out of any container image), or your own $VMGEN_HOME/layers/NAME.layer
(Containerfile lines). Each environment is its own microVM; FOLDER appears at /workspace.
A server inside must listen on 0.0.0.0 to be reached through -p.`

func cmdEnv(args []string) error {
	base := registry.Base()
	if len(args) == 0 {
		args = []string{"ls"}
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "ls", "list":
		list := envs.List(base)
		if len(list) == 0 {
			ui.Info("no environments yet. Make one: vmgen env new myapp ~/projects/myapp -l node")
		}
		for _, e := range list {
			state := "stopped"
			if e.Running(base) != 0 {
				state = "running"
			}
			fmt.Printf("%-20s %-8s %-30s %s\n", e.Name, state, strings.Join(e.Layers, ","), e.Folder)
		}
		return nil
	case "layers":
		for _, l := range envs.Known(base) {
			fmt.Printf("%-12s %s\n", l[0], l[1])
		}
		fmt.Println("\nalso: apt:PACKAGE  mise:TOOL[@VERSION]  image:REF=/PATH")
		return nil
	case "new", "create":
		return envNew(base, args)
	case "shell", "run":
		if len(args) == 0 {
			return ui.Die("%s", envUsage)
		}
		e, err := envs.Load(base, args[0])
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd := ""
		if sub == "run" {
			rest := args[1:]
			if len(rest) > 0 && rest[0] == "--" {
				rest = rest[1:]
			}
			if cmd = strings.Join(rest, " "); cmd == "" {
				return ui.Die("%s", envUsage)
			}
		}
		return envs.Run(base, e, cmd)
	case "rm", "remove":
		yes, name := false, ""
		for _, a := range args {
			if a == "-y" || a == "--yes" {
				yes = true
			} else {
				name = a
			}
		}
		if name == "" {
			return ui.Die("%s", envUsage)
		}
		if !yes {
			return ui.Die("this deletes the environment's disk (not the project folder); add -y")
		}
		if err := envs.Remove(base, name); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("removed %s", name)
		return nil
	case "help", "-h", "--help":
		fmt.Println(envUsage)
		return nil
	}
	return ui.Die("%s", envUsage)
}

func envNew(base string, args []string) error {
	e := &envs.Env{Memory: 1024, CPUs: 2}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if i+1 >= len(args) {
			return ui.Die("%s requires a value", a)
		}
		i++
		v := args[i]
		switch a {
		case "-l", "--layers":
			for _, l := range strings.Split(v, ",") {
				if l = strings.TrimSpace(l); l != "" {
					e.Layers = append(e.Layers, l)
				}
			}
		case "-p", "--ports":
			for _, p := range strings.Split(v, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(p))
				if err != nil {
					return ui.Die("not a port: %q", p)
				}
				e.Ports = append(e.Ports, n)
			}
		case "-m", "--memory", "-c", "--cpus":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return ui.Die("%s wants a number", a)
			}
			if a == "-m" || a == "--memory" {
				e.Memory = max(n, 256)
			} else {
				e.CPUs = n
			}
		default:
			return ui.Die("unknown option %s", a)
		}
	}
	if len(pos) == 0 || len(pos) > 2 {
		return ui.Die("%s", envUsage)
	}
	e.Name, e.Folder = pos[0], "."
	if len(pos) == 2 {
		e.Folder = pos[1]
	} else if wd, err := os.Getwd(); err == nil {
		e.Folder = filepath.Clean(wd)
	}
	if err := envs.Create(base, e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("%s is ready: vmgen env shell %s", e.Name, e.Name)
	return nil
}
