package tray

import "strings"

// note is a desktop notification about a machine.
type note struct {
	Summary, Body string
	Urgent        bool
}

// transitions compares what was seen at the last look (name -> state) with now and says what to tell the user:
// a machine QEMU paused (a full disk), and one that stopped without the tray asking (idle stop, or a command).
// A machine seen for the first time, and vmgen's own test machines, say nothing. It returns the states to
// remember for the next look.
func transitions(prev map[string]string, cur []Machine) ([]note, map[string]string) {
	next := map[string]string{}
	var notes []note
	for _, m := range cur {
		next[m.Name] = m.State
		p, known := prev[m.Name]
		if !known || p == m.State || strings.HasPrefix(m.Name, "vmgen-doctor") {
			continue
		}
		switch {
		case m.paused() && p == "running":
			notes = append(notes, note{m.Name + " is paused", m.State + ". Free some space, then start it again from the tray menu (Resume).", true})
		case m.State == "stopped" && p != "stopped" && m.Busy != "stopping":
			notes = append(notes, note{m.Name + " stopped", "It stopped by itself (idle) or from a command.", false})
		}
	}
	return notes, next
}
