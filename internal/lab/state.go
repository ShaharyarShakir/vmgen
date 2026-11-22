package lab

import (
	"os/exec"

	"vmgen/internal/box"
	"vmgen/internal/registry"
	"vmgen/internal/vmrun"
)

// States returns "running" or "stopped" for the attacker VM and for each target of a lab. It only looks; it never starts anything.
func States(base string, l *Lab) (attacker string, targets map[string]string) {
	attacker = "stopped"
	if m, err := registry.Load(base, l.AttackerVM()); err == nil && vmrun.Listening(m) {
		attacker = "running"
	}
	cs := map[string]string{}
	if eng, err := box.Engine(); err == nil {
		out, _ := exec.Command(eng, "ps", "-a", "--filter", "label=vmgen.lab="+l.Name, "--format", "{{.Names}}|{{.State}}").Output()
		cs = ParseContainerStates(string(out))
	}
	targets = map[string]string{}
	for _, id := range l.Targets {
		t, _ := TargetByID(id)
		st := "stopped"
		if t.VM {
			if m, err := registry.Load(base, l.TargetVM(id)); err == nil && vmrun.Listening(m) {
				st = "running"
			}
		} else if l.Private() {
			// the containers live in the targets machine and restart with it
			if m, err := registry.Load(base, l.TargetsVM()); err == nil && vmrun.Listening(m) {
				st = "running"
			}
		} else if cs[l.Container(id)] == "running" {
			st = "running"
		}
		targets[id] = st
	}
	return attacker, targets
}
