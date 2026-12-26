package tray

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/dbus"
)

func TestMenuForMachines(t *testing.T) {
	var did []string
	ms := []Machine{{Name: "a", State: "running"}, {Name: "b", State: "stopped"}, {Name: "c", State: "paused: disk full"}, {Name: "d", State: "stopped", Busy: "starting"}}
	root := buildMenu(ms, func(v, n string) { did = append(did, v+" "+n) }, func() { did = append(did, "quit") })
	// 4 machines, separator, add, dashboard, quit
	if len(root.kids) != 8 {
		t.Fatalf("%d entries", len(root.kids))
	}
	a, b, c := root.kids[0], root.kids[1], root.kids[2]
	if a.label != "● a — running" || a.kids[0].label != "Stop" {
		t.Fatalf("running: %q %q", a.label, a.kids[0].label)
	}
	if b.label != "○ b — stopped" || b.kids[0].label != "Start" {
		t.Fatalf("stopped: %q %q", b.label, b.kids[0].label)
	}
	if c.kids[0].label != "Resume" || len(c.kids) != 6 {
		t.Fatalf("paused offers resume and stop: %+v", c.kids)
	}
	if d := root.kids[3]; !d.kids[0].disabled || d.label != "◐ d — starting…" {
		t.Fatalf("busy machine: %+v", d)
	}
	a.kids[0].act()
	b.kids[0].act()
	b.kids[1].act()
	root.kids[7].act()
	b.kids[3].act()
	b.kids[4].act()
	root.kids[5].act()
	root.kids[6].act()
	if got := join(did); got != "stop a|start b|code b|quit|shell b|logs b|add |dash " {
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
	if len(root.kids) != 5 || !root.kids[0].disabled {
		t.Fatalf("%+v", root.kids)
	}
}

func TestLayoutShape(t *testing.T) {
	root := buildMenu([]Machine{{Name: "a", State: "stopped"}}, nil, nil)
	l := root.layout()
	if l[0] != int32(0) || len(l[2].([]any)) != 5 {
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
	px := pixmap(50, colorRunning) // one pixel is 2 units of docs/icon.svg
	at := func(x, y int) [4]uint8 { return [4]uint8(px[(y*50+x)*4:]) }
	for _, c := range []struct {
		what string
		x, y int
		want [4]uint8
	}{
		{"outside the corner", 0, 0, [4]uint8{}},
		{"this computer", 10, 10, [4]uint8{255, 0x4b, 0x51, 0xd6}},
		{"the gap", 23, 37, [4]uint8{}},
		{"the machine", 37, 37, [4]uint8{255, 0xff, 0xc0, 0x2e}},
	} {
		if got := at(c.x, c.y); got != c.want {
			t.Errorf("%s: %v, want %v", c.what, got, c.want)
		}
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

func TestTerminalCommand(t *testing.T) {
	have := func(names ...string) func(string) (string, error) {
		return func(n string) (string, error) {
			for _, h := range names {
				if h == n {
					return "/bin/" + n, nil
				}
			}
			return "", errors.New("no")
		}
	}
	got := terminalCommand(have("foot", "xterm"), "", "echo hi").Args
	if strings.Join(got, " ") != "/bin/foot --app-id vmgen -e sh -c echo hi" {
		t.Fatalf("%q", got)
	}
	got = terminalCommand(have("kitty", "foot"), "foot", "x").Args
	if got[0] != "/bin/foot" {
		t.Fatalf("$TERMINAL comes first: %q", got)
	}
	got = terminalCommand(have("kitty"), "", "x").Args
	if strings.Join(got, " ") != "/bin/kitty --class vmgen sh -c x" {
		t.Fatalf("%q", got)
	}
	if got = terminalCommand(have("mine"), "mine", "x").Args; strings.Join(got, " ") != "/bin/mine -e sh -c x" {
		t.Fatalf("unknown terminal: %q", got)
	}
	if terminalCommand(have(), "", "x") != nil {
		t.Fatal("no terminal at all must give nil")
	}
}

func TestScripts(t *testing.T) {
	if got := script("/a b/vmgen", "shell", "web"); got != "exec '/a b/vmgen' shell 'web'" && got != "exec '/a b/vmgen' shell web" {
		t.Fatal(got)
	}
	if !strings.Contains(script("/v", "logs", "web"), " log ") || script("/v", "start", "web") != "" {
		t.Fatal("verbs")
	}
}

func TestTransitionsTellAboutPausesAndStops(t *testing.T) {
	prev := map[string]string{"a": "running", "b": "running", "c": "stopped", "vmgen-doctor": "running", "d": "running"}
	cur := []Machine{{Name: "a", State: "paused: disk full"}, {Name: "b", State: "stopped"}, {Name: "c", State: "running"},
		{Name: "vmgen-doctor", State: "stopped"}, {Name: "d", State: "stopped", Busy: "stopping"}, {Name: "new", State: "running"}}
	notes, next := transitions(prev, cur)
	if len(notes) != 2 || notes[0].Summary != "a is paused" || !notes[0].Urgent || notes[1].Summary != "b stopped" || notes[1].Urgent {
		t.Fatalf("%+v", notes)
	}
	if next["c"] != "running" || next["new"] != "running" || len(next) != 6 {
		t.Fatalf("next %v", next)
	}
	if again, _ := transitions(next, cur); len(again) != 0 {
		t.Fatalf("nothing changed, nothing to say: %+v", again)
	}
	if first, _ := transitions(nil, cur); len(first) != 0 {
		t.Fatalf("the first look says nothing: %+v", first)
	}
}

func TestWithDisplay(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"wayland-1", "wayland-1.lock"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(withDisplay([]string{"A=b"}, dir), " ")
	if !strings.Contains(got, "WAYLAND_DISPLAY=wayland-1") || strings.Contains(got, ".lock") {
		t.Fatal(got)
	}
	if env := withDisplay([]string{"DISPLAY=:0"}, dir); len(env) != 1 {
		t.Fatal("an environment with a display stays as it is")
	}
}

func TestWindowSizeOnlyForTheDashboardWindow(t *testing.T) {
	have := func(names ...string) func(string) (string, error) {
		return func(n string) (string, error) {
			for _, h := range names {
				if h == n {
					return "/bin/" + n, nil
				}
			}
			return "", errors.New("no")
		}
	}
	plain := strings.Join(terminalCommand(have("kitty"), "", "x").Args, " ")
	win := strings.Join(terminalWindow(have("kitty"), "", "x", true).Args, " ")
	if strings.Contains(plain, "initial_window_width") || !strings.Contains(win, "initial_window_width=84c") ||
		!strings.Contains(win, "--class vmgen") {
		t.Errorf("plain %q, window %q", plain, win)
	}
	// an unknown $TERMINAL gets no size flag it may not know
	if got := strings.Join(terminalWindow(have("mine"), "mine", "x", true).Args, " "); got != "/bin/mine -e sh -c x" {
		t.Errorf("unknown terminal: %q", got)
	}
}

func TestHyprRulesTryEachSyntax(t *testing.T) {
	// a Hyprland that only knows the old text
	var asked []string
	oldOnly := func(a ...string) (string, error) {
		asked = append(asked, strings.Join(a, " | "))
		if a[0] == "eval" || strings.Contains(a[2], "match:") {
			return "invalid", nil
		}
		return "ok", nil
	}
	if !setHyprRules(oldOnly) || len(asked) != 4 || !strings.Contains(asked[2], "float, class:") {
		t.Errorf("asked %q", asked)
	}
	// one that takes Lua: nothing else is tried
	asked = nil
	lua := func(a ...string) (string, error) { asked = append(asked, a[0]); return "ok", nil }
	if !setHyprRules(lua) || len(asked) != 1 || asked[0] != "eval" {
		t.Errorf("asked %q", asked)
	}
	if setHyprRules(func(...string) (string, error) { return "", errors.New("no hyprland") }) {
		t.Error("no compositor: nothing set")
	}
}

func TestHyprEnvFindsTheInstance(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "hypr", "abc_123"), 0o700); err != nil {
		t.Fatal(err)
	}
	if hyprEnv([]string{}, dir) != nil {
		t.Error("no socket, no Hyprland")
	}
	if err := os.WriteFile(filepath.Join(dir, "hypr", "abc_123", ".socket.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(hyprEnv([]string{"A=1"}, dir), " "); !strings.Contains(got, "HYPRLAND_INSTANCE_SIGNATURE=abc_123") {
		t.Errorf("%q", got)
	}
}

// A tray started at login has none of the desktop's variables; the session has them by the time of a click.
func TestSessionVariablesFillInForATrayStartedAtLogin(t *testing.T) {
	session := "PATH=/other\nWAYLAND_DISPLAY=wayland-1\nDISPLAY=:0\nXDG_CURRENT_DESKTOP=$'a\\nb'\nSECRET=x\nHYPRLAND_INSTANCE_SIGNATURE=abc\n"
	got := strings.Join(withSession([]string{"PATH=/bin", "DISPLAY=:9"}, session), " ")
	if got != "PATH=/bin DISPLAY=:9 WAYLAND_DISPLAY=wayland-1 HYPRLAND_INSTANCE_SIGNATURE=abc" {
		t.Fatal(got)
	}
}

func TestFloatRuleOncePerHyprlandAndAgainAfterAFailure(t *testing.T) {
	tr, calls, up := &Tray{}, 0, false
	run := func(...string) (string, error) {
		if !up {
			return "", errors.New("no socket yet")
		}
		calls++
		return "ok", nil
	}
	one, two := []string{"HYPRLAND_INSTANCE_SIGNATURE=one"}, []string{"HYPRLAND_INSTANCE_SIGNATURE=two"}
	tr.floatOnce(one, run)
	up = true
	tr.floatOnce(one, run)
	tr.floatOnce(one, run)
	if calls != 1 {
		t.Fatalf("%d calls after a failed try and two good ones", calls)
	}
	if tr.floatOnce(two, run); calls != 2 {
		t.Fatal("a new Hyprland did not get the rule")
	}
}
