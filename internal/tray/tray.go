// Package tray is vmgen's tray icon: it shows in a bar's system tray (the StatusNotifierItem protocol, which
// Noctalia, Waybar, KDE and others read) with a menu of the environments. Like the dashboard it only reads
// the state files and runs the vmgen binary to change anything.
package tray

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"vmgen/internal/dbus"
	"vmgen/internal/envs"
)

const (
	itemPath = "/StatusNotifierItem"
	menuPath = "/MenuBar"
	sniIface = "org.kde.StatusNotifierItem"
	menuIfce = "com.canonical.dbusmenu"
	propsIf  = "org.freedesktop.DBus.Properties"
	watcher  = "org.kde.StatusNotifierWatcher"
	ownName  = "org.vmgen.Tray"
)

// Tray is the running icon.
type Tray struct {
	conn *dbus.Conn
	base string // $VMGEN_HOME
	exe  string // the vmgen binary, run for every action

	mu       sync.Mutex
	machines []Machine
	busy     map[string]string
	seen     map[string]string // each machine's state at the last look, for notifications; nil before the first look
	menu     *node
	revision uint32
	icon     string // "idle", "running" or "paused"
	register bool   // the watcher knows us
	stop     context.CancelFunc
	window   *exec.Cmd // the dashboard window a click opened, while it is open

	ruleMu sync.Mutex
	ruled  string // the Hyprland instance that has the float rule
}

// Run shows the tray icon until the session bus closes or the process is told to stop.
func Run(ctx context.Context, base, exe string) error {
	conn, err := dbus.Session()
	if err != nil {
		return err
	}
	defer conn.Close()
	ok, err := conn.RequestName(ownName)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the tray is already running")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	t := &Tray{conn: conn, base: base, exe: exe, busy: map[string]string{}, stop: cancel}
	t.menu = buildMenu(nil, t.do, cancel)
	conn.Handle(itemPath, t.handleItem)
	conn.Handle(menuPath, t.handleMenu)
	conn.OnSignal(t.onSignal)
	if err := conn.AddMatch("type='signal',sender='org.freedesktop.DBus',member='NameOwnerChanged',arg0='" + watcher + "'"); err != nil {
		return err
	}
	if _, err := conn.RequestName(fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())); err != nil {
		return err
	}
	t.refresh()
	t.tryRegister()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-conn.Done():
			return fmt.Errorf("the session bus closed")
		case <-tick.C:
			t.refresh()
			t.tryRegister()
		}
	}
}

// tryRegister tells the bar's tray about us; it is repeated until a tray exists (the bar may start later).
func (t *Tray) tryRegister() {
	t.mu.Lock()
	done := t.register
	t.mu.Unlock()
	if done {
		return
	}
	svc := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	if _, err := t.conn.Call(watcher, "/StatusNotifierWatcher", watcher, "RegisterStatusNotifierItem", "s", svc); err == nil {
		t.mu.Lock()
		t.register = true
		t.mu.Unlock()
	}
}

func (t *Tray) onSignal(m *dbus.Message) {
	if m.Member == "NameOwnerChanged" && len(m.Body) == 3 {
		if name, _ := m.Body[0].(string); name == watcher {
			t.mu.Lock()
			t.register = false // the bar restarted: register again at the next tick
			t.mu.Unlock()
		}
	}
}

// collect reads the environments' state files.
func collect(base string) []Machine {
	var ms []Machine
	for _, e := range envs.List(base) {
		m := Machine{Name: e.Name, State: "stopped"}
		if e.PID(base) > 0 {
			m.State = "running"
			if st := e.Status(base); st != "" && st != "running" {
				m.State = st
				if st == "io-error" {
					m.State = "paused: disk full"
				}
			}
		}
		ms = append(ms, m)
	}
	sortMachines(ms)
	return ms
}

// refresh reads the state and, when the menu or icon would change, tells the bar.
func (t *Tray) refresh() {
	ms := collect(t.base)
	t.mu.Lock()
	for i := range ms {
		ms[i].Busy = t.busy[ms[i].Name]
	}
	var notes []note
	if t.seen != nil {
		notes, t.seen = transitions(t.seen, ms)
	} else {
		_, t.seen = transitions(nil, ms)
	}
	same := sameMachines(ms, t.machines)
	if same {
		t.mu.Unlock()
		t.tell(notes)
		return
	}
	t.machines = ms
	t.menu = buildMenu(ms, t.do, t.stop)
	t.revision++
	rev := t.revision
	icon := iconFor(ms)
	iconChanged := icon != t.icon
	t.icon = icon
	t.mu.Unlock()
	t.tell(notes)
	_ = t.conn.Emit(menuPath, menuIfce, "LayoutUpdated", "ui", rev, int32(0))
	if iconChanged {
		_ = t.conn.Emit(itemPath, sniIface, "NewIcon", "")
	}
	_ = t.conn.Emit(itemPath, sniIface, "NewToolTip", "")
}

func iconFor(ms []Machine) string {
	icon := "idle"
	for _, m := range ms {
		if m.paused() {
			return "paused"
		}
		if m.running() {
			icon = "running"
		}
	}
	return icon
}

func tooltip(ms []Machine) string {
	run := 0
	for _, m := range ms {
		if m.running() {
			run++
		}
	}
	return fmt.Sprintf("%d environments, %d running", len(ms), run)
}

// do runs `vmgen VERB NAME` in the background (shell, logs, add and dash open a terminal window instead); while it runs the machine shows what is happening.
func (t *Tray) do(verb, name string) {
	switch verb {
	case "shell", "logs", "add", "dash":
		go t.inTerminal(verb, name)
		return
	}
	t.mu.Lock()
	if t.busy[name] != "" {
		t.mu.Unlock()
		return
	}
	t.busy[name] = map[string]string{"start": "starting", "stop": "stopping", "code": "opening", "zed": "opening"}[verb]
	t.mu.Unlock()
	t.refreshSoon()
	go func() {
		cmd := exec.Command(t.exe, verb, name)
		cmd.Env = desktopEnv() // code and zed open a window
		out, err := cmd.CombinedOutput()
		t.mu.Lock()
		delete(t.busy, name)
		t.mu.Unlock()
		if err != nil {
			t.notify("vmgen "+verb+" "+name+" failed", lastLine(string(out), err))
		}
		t.refreshSoon()
	}()
}

func (t *Tray) refreshSoon() {
	t.mu.Lock()
	t.machines = nil // force the next refresh to rebuild
	t.mu.Unlock()
	go t.refresh()
}

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

func (t *Tray) tell(notes []note) {
	for _, n := range notes {
		if n.Urgent {
			go t.notifyUrgency(n.Summary, n.Body, 2)
		} else {
			go t.notifyUrgency(n.Summary, n.Body, 1)
		}
	}
}

func (t *Tray) notify(summary, body string) { t.notifyUrgency(summary, body, 1) }

// notifyUrgency sends a desktop notification (urgency 0 low, 1 normal, 2 critical: stays until closed).
func (t *Tray) notifyUrgency(summary, body string, urgency byte) {
	timeout := int32(8000)
	if urgency == 2 {
		timeout = 0
	}
	_, _ = t.conn.Call("org.freedesktop.Notifications", "/org/freedesktop/Notifications", "org.freedesktop.Notifications",
		"Notify", "susssasa{sv}i", "vmgen", uint32(0), "", summary, body, []string{},
		map[string]dbus.Variant{"urgency": {Sig: "y", Val: urgency}}, timeout)
}

const introspect = `<node><interface name="org.freedesktop.DBus.Properties"/><interface name="` + sniIface + `"/><interface name="` + menuIfce + `"/></node>`

func (t *Tray) itemProps() map[string]dbus.Variant {
	t.mu.Lock()
	icon, ms := t.icon, t.machines
	t.mu.Unlock()
	c := colorIdle
	switch icon {
	case "running":
		c = colorRunning
	case "paused":
		c = colorPaused
	}
	pix := []any{dbus.Struct{int32(22), int32(22), pixmap(22, c)}, dbus.Struct{int32(48), int32(48), pixmap(48, c)}}
	s := func(v string) dbus.Variant { return dbus.Variant{Sig: "s", Val: v} }
	return map[string]dbus.Variant{
		"Category":          s("ApplicationStatus"),
		"Id":                s("vmgen"),
		"Title":             s("vmgen"),
		"Status":            s("Active"),
		"WindowId":          {Sig: "u", Val: uint32(0)},
		"IconName":          s(""),
		"IconPixmap":        {Sig: "a(iiay)", Val: pix},
		"OverlayIconName":   s(""),
		"AttentionIconName": s(""),
		"ToolTip":           {Sig: "(sa(iiay)ss)", Val: dbus.Struct{"", []any{}, "vmgen", tooltip(ms)}},
		"ItemIsMenu":        {Sig: "b", Val: false},
		"Menu":              {Sig: "o", Val: dbus.ObjectPath(menuPath)},
	}
}

func menuProps() map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"Version":       {Sig: "u", Val: uint32(3)},
		"TextDirection": {Sig: "s", Val: "ltr"},
		"Status":        {Sig: "s", Val: "normal"},
		"IconThemePath": {Sig: "as", Val: []string{}},
	}
}

// properties answers org.freedesktop.DBus.Properties for a property set.
func properties(all map[string]dbus.Variant, iface, ours, member string, args []any) (string, []any, *dbus.Error) {
	bad := &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownProperty", Text: "no such property"}
	switch member {
	case "Get":
		if len(args) == 2 {
			if i, _ := args[0].(string); i == ours {
				if n, _ := args[1].(string); true {
					if v, ok := all[n]; ok {
						return "v", []any{v}, nil
					}
				}
			}
		}
		return "", nil, bad
	case "GetAll":
		if len(args) == 1 {
			if i, _ := args[0].(string); i == ours {
				return "a{sv}", []any{all}, nil
			}
		}
		return "a{sv}", []any{map[string]dbus.Variant{}}, nil
	}
	return "", nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.PropertyReadOnly", Text: "read only"}
}

func (t *Tray) handleItem(iface, member string, args []any) (string, []any, *dbus.Error) {
	switch iface {
	case propsIf:
		return properties(t.itemProps(), iface, sniIface, member, args)
	case "org.freedesktop.DBus.Introspectable":
		return "s", []any{introspect}, nil
	case sniIface:
		if member == "Activate" {
			go t.toggleWindow() // a click: the dashboard window; the menu is on the other button (ContextMenu)
		}
		return "", nil, nil // ContextMenu, SecondaryActivate, Scroll: the bar shows the menu itself
	}
	return "", nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownInterface", Text: iface}
}

func (t *Tray) handleMenu(iface, member string, args []any) (string, []any, *dbus.Error) {
	switch iface {
	case propsIf:
		return properties(menuProps(), iface, menuIfce, member, args)
	case "org.freedesktop.DBus.Introspectable":
		return "s", []any{introspect}, nil
	case menuIfce:
	default:
		return "", nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownInterface", Text: iface}
	}
	t.mu.Lock()
	menu, rev := t.menu, t.revision
	t.mu.Unlock()
	switch member {
	case "GetLayout": // parentId, recursionDepth, propertyNames
		id, _ := args[0].(int32)
		n := menu.find(id)
		if n == nil {
			return "", nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.InvalidArgs", Text: "no such menu item"}
		}
		return "u(ia{sv}av)", []any{rev, n.layout()}, nil
	case "GetGroupProperties": // ids, propertyNames
		var all []*node
		menu.flatten(&all)
		ids, _ := args[0].([]any)
		want, _ := args[1].([]any)
		out := []any{}
		for _, n := range all {
			take := len(ids) == 0
			for _, i := range ids {
				if i == n.id {
					take = true
				}
			}
			if take {
				out = append(out, dbus.Struct{n.id, filterProps(n.props(), want)})
			}
		}
		return "a(ia{sv})", []any{out}, nil
	case "GetProperty":
		id, _ := args[0].(int32)
		name, _ := args[1].(string)
		if n := menu.find(id); n != nil {
			if v, ok := n.props()[name]; ok {
				return "v", []any{v}, nil
			}
		}
		return "", nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.InvalidArgs", Text: "no such property"}
	case "Event": // id, eventId, data, timestamp
		id, _ := args[0].(int32)
		if ev, _ := args[1].(string); ev == "clicked" {
			if n := menu.find(id); n != nil && n.act != nil && !n.disabled {
				go n.act()
			}
		}
		return "", nil, nil
	case "EventGroup":
		if evs, ok := args[0].([]any); ok {
			for _, e := range evs {
				if s, ok := e.(dbus.Struct); ok && len(s) >= 2 {
					if id, _ := s[0].(int32); true {
						if ev, _ := s[1].(string); ev == "clicked" {
							if n := menu.find(id); n != nil && n.act != nil && !n.disabled {
								go n.act()
							}
						}
					}
				}
			}
		}
		return "ai", []any{[]int32{}}, nil
	case "AboutToShow":
		return "b", []any{false}, nil
	case "AboutToShowGroup":
		return "aiai", []any{[]int32{}, []int32{}}, nil
	}
	return "", nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownMethod", Text: member}
}
