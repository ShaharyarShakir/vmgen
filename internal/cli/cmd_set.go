package cli

import (
	"os"
	"strconv"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdSet, "set") }

const setUsage = `usage: vmgen set NAME [--with SET,TOOL...] [--without SET,TOOL...] [--apt PKG,...]
                      [--service NAME,...] [--git] [--repo] [-p PORT,...|none] [-m MiB] [-c CPUS] [--idle MIN] [--restart]

  --git gives your git settings and, while you are connected, your ssh agent; --without git takes it back.
  --repo shares the repository of a Git worktree, so git works inside (vmgen new --help); --without repo takes it back.
  Tools, packages, services, --git and --idle apply at once (a stopped environment is started to install packages).
  Ports, memory, CPUs and --repo apply at the next start; --restart does that now.`

func parseSet(args []string) (envs.Change, bool, error) {
	var c envs.Change
	restart := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--restart" {
			restart = true
			continue
		}
		if a == "--git" {
			on := true
			c.Git = &on
			continue
		}
		if a == "--repo" {
			c.Repo = true
			continue
		}
		if a == "-h" || a == "--help" || i+1 >= len(args) {
			return c, false, ui.Die("%s", setUsage)
		}
		i++
		v := args[i]
		num := func() (*int, error) {
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, ui.Die("%s wants a number, not %q", a, v)
			}
			return &n, nil
		}
		var err error
		switch a {
		case "-w", "--with":
			c.With = append(c.With, splitList(v)...)
		case "--without":
			c.Without = append(c.Without, splitList(v)...)
		case "--apt", "--packages":
			c.Apt = append(c.Apt, splitList(v)...)
		case "--service", "--services":
			c.Service = append(c.Service, splitList(v)...)
		case "-p", "--ports":
			ports := []int{}
			if v != "none" {
				for _, p := range splitList(v) {
					n, err := strconv.Atoi(p)
					if err != nil {
						return c, false, ui.Die("not a port: %q", p)
					}
					ports = append(ports, n)
				}
			}
			c.Ports = &ports
		case "-m", "--memory":
			c.Memory, err = num()
		case "-c", "--cpus":
			c.CPUs, err = num()
		case "--idle":
			c.Idle, err = num()
		default:
			return c, false, ui.Die("unknown option %s\n%s", a, setUsage)
		}
		if err != nil {
			return c, false, err
		}
	}
	return c, restart, nil
}

func cmdSet(args []string) error {
	e, rest, err := load(args, strings.SplitN(setUsage, "\n", 2)[0][len("usage: "):])
	if err != nil {
		return err
	}
	c, restart, err := parseSet(rest)
	if err != nil {
		return err
	}
	base := registry.Base()
	need, err := envs.Update(base, e, c, os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	if need && restart {
		if err := envs.Stop(base, e); err != nil {
			return ui.Die("%v", err)
		}
		if err := envs.Start(base, e, os.Stdout); err != nil {
			return ui.Die("%v", err)
		}
	} else if need {
		ui.Info("ports, memory, CPUs or the shared repository change at the next start (vmgen set %s --restart, or vmgen stop/start)", e.Name)
	}
	refreshSSHConfig()
	if c.Git != nil {
		warnAgent(e)
	}
	ui.OK("%s: %s", e.Name, describe(e))
	return nil
}

func describe(e *envs.Env) string {
	var ports []string
	for _, p := range e.Ports {
		ports = append(ports, strconv.Itoa(p))
	}
	allow := ""
	if len(e.Allow) > 0 {
		allow = "; reaches this computer's ports " + portText(e.Allow)
	}
	git := ""
	if e.Git {
		git = "; git on"
	}
	if e.Repo != "" {
		git += "; repository " + clean(e.Repo)
	}
	return "tools " + dashIfEmpty(strings.Join(e.Tools, " ")) + "; packages " + dashIfEmpty(strings.Join(e.Packages, " ")) +
		"; services " + dashIfEmpty(strings.Join(e.Services, " ")) +
		"; ports " + dashIfEmpty(strings.Join(ports, ",")) + "; " + strconv.Itoa(e.Memory) + " MiB, " +
		strconv.Itoa(e.CPUs) + " cpus, idle " + strconv.Itoa(e.Idle) + " min" + git + allow
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
