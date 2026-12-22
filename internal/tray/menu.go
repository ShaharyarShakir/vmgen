package tray

import (
	"fmt"
	"sort"

	"vmgen/internal/dbus"
)

// Machine is what the menu shows about one environment.
type Machine struct {
	Name  string
	State string // "running", "stopped", or why QEMU paused it
	Busy  string // what vmgen is doing to it now ("starting"), or ""
}

func (m Machine) running() bool { return m.State != "stopped" }
func (m Machine) paused() bool  { return m.State != "stopped" && m.State != "running" }

// node is one menu entry. Ids are stable per position so a bar can keep its open menu while we update.
type node struct {
	id       int32
	label    string
	disabled bool
	sep      bool
	submenu  bool
	act      func()
	kids     []*node
}

const (
	idSep   = 9000
	idQuit  = 9001
	idEmpty = 9002
	idAdd   = 9003
	idDash  = 9004
)

// buildMenu makes the menu for the machines. do runs a vmgen command for a machine ("start", "stop", "code", "zed").
func buildMenu(ms []Machine, do func(verb, name string), quit func()) *node {
	root := &node{id: 0, submenu: true}
	for i, m := range ms {
		if i >= 800 {
			break
		}
		base := int32(10 * (i + 1))
		head := &node{id: base, label: machineLabel(m), submenu: true}
		name := m.Name
		busy := m.Busy != ""
		toggle := &node{id: base + 1, label: "Start", disabled: busy, act: func() { do("start", name) }}
		switch {
		case m.paused():
			toggle.label = "Resume"
			head.kids = append(head.kids, toggle, &node{id: base + 4, label: "Stop", disabled: busy, act: func() { do("stop", name) }})
		case m.running():
			toggle.label, toggle.act = "Stop", func() { do("stop", name) }
			head.kids = append(head.kids, toggle)
		default:
			head.kids = append(head.kids, toggle)
		}
		head.kids = append(head.kids,
			&node{id: base + 2, label: "Open in VS Code", disabled: busy, act: func() { do("code", name) }},
			&node{id: base + 3, label: "Open in Zed", disabled: busy, act: func() { do("zed", name) }},
			&node{id: base + 5, label: "Shell", disabled: busy, act: func() { do("shell", name) }},
			&node{id: base + 6, label: "Logs", act: func() { do("logs", name) }})
		root.kids = append(root.kids, head)
	}
	if len(ms) == 0 {
		root.kids = append(root.kids, &node{id: idEmpty, label: "No environments yet (vmgen new .)", disabled: true})
	}
	root.kids = append(root.kids, &node{id: idSep, sep: true},
		&node{id: idAdd, label: "Add environment…", act: func() { do("add", "") }},
		&node{id: idDash, label: "Open dashboard", act: func() { do("dash", "") }},
		&node{id: idQuit, label: "Quit", act: quit})
	return root
}

func machineLabel(m Machine) string {
	switch {
	case m.Busy != "":
		return fmt.Sprintf("◐ %s — %s…", m.Name, m.Busy)
	case m.paused():
		return fmt.Sprintf("▲ %s — %s", m.Name, m.State)
	case m.running():
		return "● " + m.Name + " — running"
	}
	return "○ " + m.Name + " — stopped"
}

func (n *node) find(id int32) *node {
	if n.id == id {
		return n
	}
	for _, k := range n.kids {
		if f := k.find(id); f != nil {
			return f
		}
	}
	return nil
}

func (n *node) props() map[string]dbus.Variant {
	p := map[string]dbus.Variant{}
	if n.sep {
		p["type"] = dbus.Variant{Sig: "s", Val: "separator"}
		return p
	}
	if n.label != "" {
		p["label"] = dbus.Variant{Sig: "s", Val: n.label}
	}
	if n.disabled {
		p["enabled"] = dbus.Variant{Sig: "b", Val: false}
	}
	if n.submenu {
		p["children-display"] = dbus.Variant{Sig: "s", Val: "submenu"}
	}
	return p
}

// layout is the "(ia{sv}av)" value for n and everything under it.
func (n *node) layout() dbus.Struct {
	kids := []any{}
	for _, k := range n.kids {
		kids = append(kids, dbus.Variant{Sig: "(ia{sv}av)", Val: k.layout()})
	}
	return dbus.Struct{n.id, n.props(), kids}
}

func (n *node) flatten(out *[]*node) {
	*out = append(*out, n)
	for _, k := range n.kids {
		k.flatten(out)
	}
}

// filterProps keeps only the asked properties (all when none were asked).
func filterProps(p map[string]dbus.Variant, want []any) map[string]dbus.Variant {
	if len(want) == 0 {
		return p
	}
	out := map[string]dbus.Variant{}
	for _, w := range want {
		if k, ok := w.(string); ok {
			if v, ok := p[k]; ok {
				out[k] = v
			}
		}
	}
	return out
}

// sameMachines reports whether the menu would look the same.
func sameMachines(a, b []Machine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sortMachines(ms []Machine) {
	sort.Slice(ms, func(i, j int) bool { return ms[i].Name < ms[j].Name })
}
