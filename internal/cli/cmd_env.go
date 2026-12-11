package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/ui"
)

func init() {
	register(cmdNew, "new", "create")
	register(cmdLs, "ls", "list")
	register(cmdStart, "start")
	register(cmdStop, "stop")
	register(cmdShell, "shell")
	register(cmdRun, "run")
	register(cmdRm, "rm", "remove")
	register(cmdSets, "sets")
	register(cmdBase, "base")
	register(cmdSSHConfig, "ssh-config")
	register(cmdProxy, "_proxy")
	register(cmdEnvAlias, "env")
}

const newUsage = `usage: vmgen new NAME [FOLDER] [--with SET,TOOL...] [--apt PKG,...] [-p PORT,...] [-m MiB] [-c CPUS] [--idle MIN]

  FOLDER        project folder (default: this folder); the same path inside, also /workspace
  --with        sets (vmgen sets) or any mise tool: node,rust or zig@0.13,github:owner/repo
  --apt         extra Debian packages
  -p, --ports   forward these ports from 127.0.0.1 here (a server inside listens on 0.0.0.0)
  -m, --memory  most memory in MiB (default 2048; what it does not use goes back)
  -c, --cpus    (default 2)
  --idle        stop after this many minutes without logins or connections (default 30, 0 never)`

func cmdEnvAlias(args []string) error {
	if len(args) == 0 {
		return cmdLs(nil)
	}
	if fn, ok := native[args[0]]; ok && args[0] != "env" {
		return fn(args[1:])
	}
	return ui.Die("unknown: vmgen env %s (see: vmgen help)", args[0])
}

func load(args []string, usage string) (*envs.Env, []string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return nil, nil, ui.Die("usage: %s", usage)
	}
	e, err := envs.Load(registry.Base(), args[0])
	if err != nil {
		return nil, nil, ui.Die("%v", err)
	}
	return e, args[1:], nil
}

func splitList(v string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, w)
	}
	return out
}

func parseNew(args []string) (envs.Options, error) {
	o := envs.Options{Memory: 2048, CPUs: 2, Idle: 30}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" {
			return o, ui.Die("%s", newUsage)
		}
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if i+1 >= len(args) {
			return o, ui.Die("%s needs a value", a)
		}
		i++
		v := args[i]
		num := func() (int, error) {
			n, err := strconv.Atoi(v)
			if err != nil {
				return 0, ui.Die("%s wants a number, not %q", a, v)
			}
			return n, nil
		}
		var err error
		switch a {
		case "-w", "--with", "-t", "--tools":
			o.Sets = append(o.Sets, splitList(v)...)
		case "--apt", "--packages":
			o.Packages = append(o.Packages, splitList(v)...)
		case "-p", "--ports":
			for _, p := range splitList(v) {
				n, err := strconv.Atoi(p)
				if err != nil {
					return o, ui.Die("not a port: %q", p)
				}
				o.Ports = append(o.Ports, n)
			}
		case "-m", "--memory":
			o.Memory, err = num()
		case "-c", "--cpus":
			o.CPUs, err = num()
		case "--idle":
			o.Idle, err = num()
		default:
			return o, ui.Die("unknown option %s\n%s", a, newUsage)
		}
		if err != nil {
			return o, err
		}
	}
	if len(pos) == 0 || len(pos) > 2 {
		return o, ui.Die("%s", newUsage)
	}
	o.Name, o.Folder = pos[0], "."
	if len(pos) == 2 {
		o.Folder = pos[1]
	}
	return o, nil
}

func cmdNew(args []string) error {
	o, err := parseNew(args)
	if err != nil {
		return err
	}
	start := time.Now()
	e, err := envs.Create(registry.Base(), o, os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("%s is ready in %s: vmgen shell %s   (editors: ssh %s.vmgen, see vmgen ssh-config)",
		e.Name, time.Since(start).Round(100*time.Millisecond), e.Name, e.Name)
	return nil
}

func cmdLs(args []string) error {
	base := registry.Base()
	list := envs.List(base)
	if len(list) == 0 {
		ui.Info("no environments yet. Make one: vmgen new myapp ~/projects/myapp --with node")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tWITH\tPORTS\tFOLDER")
	for _, e := range list {
		state := "stopped"
		if e.PID(base) != 0 {
			state = "running"
		}
		var ports []string
		for _, p := range e.Ports {
			ports = append(ports, strconv.Itoa(p))
		}
		with := strings.Join(e.Sets, ",")
		if with == "" {
			with = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.Name, state, with, strings.Join(ports, ","), e.Folder)
	}
	return w.Flush()
}

func cmdStart(args []string) error {
	e, _, err := load(args, "vmgen start NAME")
	if err != nil {
		return err
	}
	if err := envs.Start(registry.Base(), e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	return nil
}

func cmdStop(args []string) error {
	e, _, err := load(args, "vmgen stop NAME")
	if err != nil {
		return err
	}
	if err := envs.Stop(registry.Base(), e); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("stopped %s", e.Name)
	return nil
}

func cmdShell(args []string) error {
	e, _, err := load(args, "vmgen shell NAME")
	if err != nil {
		return err
	}
	base := registry.Base()
	if err := envs.Start(base, e, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	c := e.SSH(base, true, "")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return exitCode(c.Run())
}

func cmdRun(args []string) error {
	e, rest, err := load(args, "vmgen run NAME -- COMMAND")
	if err != nil {
		return err
	}
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return ui.Die("usage: vmgen run NAME -- COMMAND")
	}
	base := registry.Base()
	if err := envs.Start(base, e, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	// like ssh: the words are joined and run by bash in the project folder
	remote := "cd " + sh.Quote(e.Folder) + " && exec bash -lc " + sh.Quote(strings.Join(rest, " "))
	c := e.SSH(base, ui.IsTerminal(), remote)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return exitCode(c.Run())
}

func exitCode(err error) error {
	if err == nil {
		return nil
	}
	if x, ok := err.(interface{ ExitCode() int }); ok && x.ExitCode() > 0 {
		return &ui.Fatal{Code: x.ExitCode()}
	}
	return err
}

func cmdRm(args []string) error {
	yes := false
	var names []string
	for _, a := range args {
		if a == "-y" || a == "--yes" {
			yes = true
		} else {
			names = append(names, a)
		}
	}
	if len(names) == 0 {
		return ui.Die("usage: vmgen rm [-y] NAME...")
	}
	base := registry.Base()
	for _, n := range names {
		e, err := envs.Load(base, n)
		if err != nil {
			return ui.Die("%v", err)
		}
		if !yes && !prompt.Confirm(fmt.Sprintf("delete %s and its disk? (the folder %s stays)", n, e.Folder)) {
			continue
		}
		if err := envs.Remove(base, e); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("removed %s", n)
	}
	return nil
}

func cmdSets(args []string) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, n := range envs.SetNames() {
		fmt.Fprintf(w, "%s\t%s\n", n, envs.Sets[n].About)
	}
	_ = w.Flush()
	fmt.Println("\nAnything else is a mise tool name: --with zig@0.13,terraform,github:owner/repo (see: mise registry)")
	return nil
}

func cmdBase(args []string) error {
	envs.Refresh = len(args) > 0 && args[0] == "--refresh"
	key, err := envs.EnsureBase(registry.Base(), os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("base disk %s is ready", key)
	return nil
}

func cmdSSHConfig(args []string) error {
	base := registry.Base()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	text := envs.SSHConfig(base, exe)
	if len(args) > 0 && args[0] == "--print" {
		fmt.Print(text)
		return nil
	}
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".ssh", "vmgen.config")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return err
	}
	ui.OK("wrote %s", path)
	cfg, _ := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if !strings.Contains(string(cfg), "vmgen.config") {
		ui.Info("add this as the first line of ~/.ssh/config:  Include ~/.ssh/vmgen.config")
	}
	return nil
}

func cmdProxy(args []string) error {
	if len(args) != 1 {
		return ui.Die("usage: vmgen _proxy NAME (used by ssh)")
	}
	e, err := envs.Load(registry.Base(), args[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	return envs.Proxy(registry.Base(), e)
}
