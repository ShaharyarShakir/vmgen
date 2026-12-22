package tray

import (
	"testing"

	"vmgen/internal/dbus"
)

func TestMenuForMachines(t *testing.T) {
	var did []string
	ms := []Machine{{Name: "a", State: "running"}, {Name: "b", State: "stopped"}, {Name: "c", State: "paused: disk full"}, {Name: "d", State: "stopped", Busy: "starting"}}
	root := buildMenu(ms, func(v, n string) { did = append(did, v+" "+n) }, func() { did = append(did, "quit") })
	// 4 machines, separator, quit
	if len(root.kids) != 6 {
		t.Fatalf("%d entries", len(root.kids))
	}
	a, b, c := root.kids[0], root.kids[1], root.kids[2]
	if a.label != "● a — running" || a.kids[0].label != "Stop" {
		t.Fatalf("running: %q %q", a.label, a.kids[0].label)
	}
	if b.label != "○ b — stopped" || b.kids[0].label != "Start" {
		t.Fatalf("stopped: %q %q", b.label, b.kids[0].label)
	}
	if c.kids[0].label != "Resume" || len(c.kids) != 4 {
		t.Fatalf("paused offers resume and stop: %+v", c.kids)
	}
	if d := root.kids[3]; !d.kids[0].disabled || d.label != "◐ d — starting…" {
		t.Fatalf("busy machine: %+v", d)
	}
	a.kids[0].act()
	b.kids[0].act()
	b.kids[1].act()
	root.kids[5].act()
	if got := join(did); got != "stop a|start b|code b|quit" {
		t.Fatalf("actions: %s", got)
	}
	seen := map[int32]bool{}
	var all []*node
	root.flatten(&all)
	for _, n := range all {
		if seen[n.id] {
			t.Fatalf("id %d twice", n.id)
		}
		seen[n.id] = true
	}
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += "|"
		}
		out += x
	}
	return out
}

func TestEmptyMenuSaysSo(t *testing.T) {
	root := buildMenu(nil, nil, nil)
	if len(root.kids) != 3 || !root.kids[0].disabled {
		t.Fatalf("%+v", root.kids)
	}
}

func TestLayoutShape(t *testing.T) {
	root := buildMenu([]Machine{{Name: "a", State: "stopped"}}, nil, nil)
	l := root.layout()
	if l[0] != int32(0) || len(l[2].([]any)) != 3 {
		t.Fatalf("%v", l)
	}
	first := l[2].([]any)[0].(dbus.Variant)
	if first.Sig != "(ia{sv}av)" {
		t.Fatalf("children are variants of structs: %v", first)
	}
}

func TestIconAndTooltip(t *testing.T) {
	if len(pixmap(22, colorIdle)) != 22*22*4 {
		t.Fatal("pixmap size")
	}
	px := pixmap(22, colorRunning)
	if px[0] != 0 { // the corner is outside the rounded square
		t.Fatalf("corner alpha %d", px[0])
	}
	if px[(11*22+11)*4] != 255 {
		t.Fatal("center must be opaque")
	}
	if iconFor(nil) != "idle" || iconFor([]Machine{{State: "running"}}) != "running" ||
		iconFor([]Machine{{State: "running"}, {State: "io-error"}}) != "paused" {
		t.Fatal("icon state")
	}
	if got := tooltip([]Machine{{State: "running"}, {State: "stopped"}}); got != "2 environments, 1 running" {
		t.Fatal(got)
	}
}

func TestPropertiesGetAndGetAll(t *testing.T) {
	all := menuProps()
	sig, out, err := properties(all, propsIf, menuIfce, "Get", []any{menuIfce, "Version"})
	if err != nil || sig != "v" || out[0].(dbus.Variant).Val != uint32(3) {
		t.Fatalf("%v %v %v", sig, out, err)
	}
	if _, _, err := properties(all, propsIf, menuIfce, "Get", []any{menuIfce, "Nope"}); err == nil {
		t.Fatal("unknown property")
	}
	if sig, _, _ := properties(all, propsIf, menuIfce, "GetAll", []any{menuIfce}); sig != "a{sv}" {
		t.Fatal(sig)
	}
}
