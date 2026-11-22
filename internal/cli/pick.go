package cli

import (
	"errors"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// pickVM returns the VM to act on: the name given, or one chosen from the VMs that fit filter (see registry.Matches).
func pickVM(base, name, filter, verb string) (string, error) {
	if name != "" {
		if !registry.Exists(base, name) {
			return "", ui.Die("no such VM: %s (see: vmgen ls)", name)
		}
		return name, nil
	}
	all := registry.Names(base)
	if len(all) == 0 {
		return "", ui.Die("no VMs yet (create one: vmgen create)")
	}
	var cand []string
	labels := map[string]string{}
	var opts []string
	for _, n := range all {
		m, err := registry.Load(base, n)
		if err != nil || !registry.Matches(m, filter) {
			continue
		}
		cand = append(cand, n)
		labels[n] = registry.Label(m)
		opts = append(opts, labels[n])
	}
	if len(cand) == 0 {
		switch filter {
		case "running", "display":
			return "", ui.Die("no running VM to %s (start one: vmgen start)", verb)
		case "stopped":
			return "", ui.Die("every VM is already running")
		case "ssh":
			return "", ui.Die("no VM can be reached over ssh right now (running, with a user; or idle-stopped): vmgen ls")
		case "installer":
			return "", ui.Die("no VM has an installer attached")
		}
		return "", ui.Die("no matching VM")
	}
	if !ui.IsTerminal() {
		return "", ui.Die("VM name required (%s: %s)", strings.Replace(filter, "any", "available", 1), strings.Join(cand, " "))
	}
	pick := prompt.Choose("Select a VM to "+verb, opts)
	if pick == "" {
		return "", &ui.Fatal{Code: 1}
	}
	return strings.Fields(pick)[0], nil
}

func asFatal(err error, f **ui.Fatal) bool { return errors.As(err, f) }
