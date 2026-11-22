package cli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var specRE = regexp.MustCompile(`^[0-9]{1,5}:[0-9]{1,5}$`)

// forwardArgs splits "[VM] ARGS... [--restart]": the first word is the VM when it exists, else a VM is picked.
func forwardArgs(base string, args []string) (vm string, pos []string, restart bool, err error) {
	for _, a := range args {
		switch {
		case a == "--restart":
			restart = true
		case strings.HasPrefix(a, "-"):
			return "", nil, false, ui.Die("unknown option: %s", a)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 0 && registry.Exists(base, pos[0]) {
		return pos[0], pos[1:], restart, nil
	}
	vm, err = pickVM(base, "", "any", "use")
	return vm, pos, restart, err
}

func forwardSave(base string, m *registry.Meta) error {
	if err := m.Write(base); err != nil {
		return err
	}
	if err := registry.WriteConf(base, m, m.Forwards()); err != nil {
		return err
	}
	sshAutosync(base)
	return nil
}

// restartIfRunning applies a change that only takes effect when QEMU starts again.
func restartIfRunning(base string, m *registry.Meta, restart bool) error {
	if !vmrun.Listening(m) {
		return nil
	}
	if restart || (ui.IsTerminal() && prompt.Confirm(m.Name+" is running. Restart it now to apply the change?")) {
		vmrun.Stop(base, m, false)
		return cmdStart([]string{m.Name})
	}
	ui.Info("takes effect after a restart:  vmgen stop %s && vmgen start %s", m.Name, m.Name)
	return nil
}

// vmgen forward add|ls|rm ...
func cmdForward(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	base := registry.Base()
	switch sub {
	case "add":
		vm, pos, restart, err := forwardArgs(base, args)
		if err != nil {
			return err
		}
		spec := at(pos, 0)
		if !specRE.MatchString(spec) {
			return ui.Die("usage: vmgen forward add [VM] HOST:GUEST   e.g. 8080:80")
		}
		hs, gs, _ := strings.Cut(spec, ":")
		hp, _ := strconv.Atoi(hs)
		gp, _ := strconv.Atoi(gs)
		if hp < 1024 || hp > 65535 {
			return ui.Die("host port must be 1024-65535 (a normal user cannot bind below 1024)")
		}
		if gp < 1 || gp > 65535 {
			return ui.Die("guest port must be 1-65535")
		}
		m, err := registry.Load(base, vm)
		if err != nil {
			return err
		}
		for _, c := range registry.ClaimedPorts(base) {
			if c == hp {
				return ui.Die("host port %d is already used by a VM (see: vmgen ls)", hp)
			}
		}
		if registry.Listening(hp) {
			return ui.Die("host port %d is in use on this machine", hp)
		}
		if m.FwdStr != "" {
			m.FwdStr += " "
		}
		m.FwdStr += fmt.Sprintf("%d:%d", hp, gp)
		if err := forwardSave(base, m); err != nil {
			return err
		}
		ui.OK("forwarding localhost:%d -> %s:%d", hp, vm, gp)
		return restartIfRunning(base, m, restart)
	case "rm", "remove", "delete":
		vm, pos, restart, err := forwardArgs(base, args)
		if err != nil {
			return err
		}
		hp := at(pos, 0)
		if _, e := strconv.Atoi(hp); e != nil {
			return ui.Die("usage: vmgen forward rm [VM] HOSTPORT")
		}
		m, err := registry.Load(base, vm)
		if err != nil {
			return err
		}
		var keep []string
		found := false
		for _, f := range m.Forwards() {
			if h, _, _ := strings.Cut(f, ":"); h == hp {
				found = true
			} else {
				keep = append(keep, f)
			}
		}
		if !found {
			return ui.Die("%s does not forward host port %s (see: vmgen forward ls %s)", vm, hp, vm)
		}
		m.FwdStr = strings.Join(keep, " ")
		if err := forwardSave(base, m); err != nil {
			return err
		}
		ui.OK("removed forward on localhost:%s", hp)
		return restartIfRunning(base, m, restart)
	case "ls", "list":
		v := at(args, 0)
		var err error
		if v == "" {
			if v, err = pickVM(base, "", "any", "use"); err != nil {
				return err
			}
		}
		m, err := registry.Load(base, v)
		if err != nil {
			return err
		}
		if m.FwdStr == "" {
			ui.Info("%s has no extra port forwards (add one: vmgen forward add %s 8080:80)", v, v)
			return nil
		}
		rows := [][]string{{"HOST", "VM"}}
		for _, f := range m.Forwards() {
			h, g, _ := strings.Cut(f, ":")
			rows = append(rows, []string{"localhost:" + h, g[strings.LastIndex(g, ":")+1:]})
		}
		ui.Table(rows)
		return nil
	case "-h", "--help":
		fmt.Println("usage: vmgen forward add NAME HOST:GUEST")
		fmt.Println("       vmgen forward rm NAME HOSTPORT")
		fmt.Println("       vmgen forward ls NAME")
		return nil
	}
	return ui.Die("usage: vmgen forward add|ls|rm ...")
}
