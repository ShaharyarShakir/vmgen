package cli

import (
	"fmt"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() {
	register(cmdMenu, "menu")
}

func cmdMenu(args []string) error {
	if !ui.IsTerminal() {
		return ui.Die("the menu needs a terminal (see: vmgen --help)")
	}

	base := registry.Base()
	for {
		names := registry.Names(base)
		if len(names) == 0 {
			if err := cmdCreate([]string{}); err != nil {
				return err
			}
			if len(registry.Names(base)) == 0 {
				return nil
			}
			continue
		}

		var choices []string
		for _, n := range names {
			m, err := registry.Load(base, n)
			mark := "○"
			st := "stopped"
			tag := ""
			if err == nil {
				if registry.Listening(m.PortInt()) {
					mark = "●"
					st = "running"
				}
				tag = m.Tag
			}
			choices = append(choices, fmt.Sprintf("%s %-18s %-8s %s", mark, n, st, tag))
		}
		choices = append(choices, "+ Create a new VM", "x Quit")

		sel := prompt.Choose("vmgen: pick a VM to manage", choices)
		if sel == "" || sel == "x Quit" {
			return nil
		}
		if sel == "+ Create a new VM" {
			_ = cmdCreate([]string{})
			continue
		}

		fields := strings.Fields(sel)
		if len(fields) >= 2 {
			vmName := fields[1]
			vmMenu(vmName)
		}
	}
}

func vmMenu(name string) {
	base := registry.Base()
	for {
		if !registry.Exists(base, name) {
			return
		}

		m, err := registry.Load(base, name)
		if err != nil {
			return
		}

		running := registry.Listening(m.PortInt())
		st := "stopped"
		var acts []string
		if running {
			st = "running"
			acts = []string{
				fmt.Sprintf("ssh into %s", name),
				fmt.Sprintf("stop %s", name),
				"info",
				fmt.Sprintf("clone %s", name),
				fmt.Sprintf("snapshot %s", name),
				"restore a snapshot",
				"push a folder in",
				"pull a folder out",
				"share a host folder",
				fmt.Sprintf("delete %s", name),
				"<- back",
			}
		} else {
			acts = []string{
				fmt.Sprintf("start %s", name),
				"info",
				fmt.Sprintf("clone %s", name),
				fmt.Sprintf("snapshot %s", name),
				"restore a snapshot",
				"share a host folder",
				fmt.Sprintf("delete %s", name),
				"<- back",
			}
		}

		act := prompt.Choose(fmt.Sprintf("%s  (%s)", name, st), acts)
		if act == "" || act == "<- back" {
			return
		}

		switch {
		case strings.HasPrefix(act, "ssh"):
			_ = cmdSSH([]string{name})
		case strings.HasPrefix(act, "start"):
			_ = cmdStart([]string{name})
		case strings.HasPrefix(act, "stop"):
			_ = cmdStop([]string{name})
		case act == "info":
			_ = cmdInfo([]string{name})
		case strings.HasPrefix(act, "clone"):
			_ = cmdClone([]string{name})
		case strings.HasPrefix(act, "snapshot"):
			_ = cmdSnapshot([]string{name})
		case strings.HasPrefix(act, "restore"):
			_ = cmdRestore([]string{name})
		case strings.HasPrefix(act, "share"):
			_ = cmdShare([]string{name})
		case strings.HasPrefix(act, "push"):
			_ = cmdPush([]string{name})
		case strings.HasPrefix(act, "pull"):
			_ = cmdPull([]string{name})
		case strings.HasPrefix(act, "delete"):
			_ = cmdRm([]string{name})
		default:
			return
		}
	}
}
