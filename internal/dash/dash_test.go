package dash

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vmgen/internal/catalog"
	"vmgen/internal/envs"
)

// These tests feed the model made-up state. They do not prove that a command it starts succeeds, nor how
// a real terminal draws or reports clicks.

func testModel(t *testing.T) *model {
	t.Helper()
	m := newModel(t.TempDir(), "true") // found on PATH; NixOS has no /bin/true
	m.snap = snapshot{
		envs: []row{
			{env: envs.Env{Name: "alpha", Folder: "/p", Sets: []string{"node"}, Services: []string{"redis"}}, state: "stopped"},
			{env: envs.Env{Name: "beta", Folder: "/q"}, state: "running", running: true, memory: "300M", ports: []string{"3000>3001"}},
		},
		installed: map[string]string{"node": "22"},
	}
	m.asked = true // nothing is fetched
	m.tools = []catalog.Item{{Kind: "tool", Name: "terraform", About: "aqua:hashicorp/terraform"}}
	m.packages = []catalog.Item{{Kind: "package", Name: "ffmpeg", About: "video tools"}, {Kind: "package", Name: "jq", About: "JSON"}}
	m.cpu, m.mem = []float64{0.1, 0.9}, []float64{0.5}
	return m
}

var special = map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "down": tea.KeyDown, "up": tea.KeyUp,
	"right": tea.KeyRight, "space": tea.KeySpace, "backspace": tea.KeyBackspace}

func press(m *model, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if t, ok := special[k]; ok {
			msg = tea.KeyMsg{Type: t}
			if k == "space" {
				msg.Runes = []rune(" ")
			}
		}
		m.Update(msg)
	}
}

func typed(m *model, s string) {
	for _, r := range s {
		press(m, string(r))
	}
}

func lastJob(m *model) string {
	if len(m.jobs) == 0 {
		return ""
	}
	return m.jobs[len(m.jobs)-1].title
}

func TestViewFillsTheTerminalExactly(t *testing.T) {
	states := map[string]func(*model){
		"machine": func(m *model) {}, "new row": func(m *model) { m.sel = m.newRow() },
		"host": func(m *model) { m.sel = m.hostRow() }, "help": func(m *model) { m.help = true },
		"add": func(m *model) { press(m, "a") }, "add searching": func(m *model) { press(m, "a"); typed(m, "ff"); press(m, "space") },
		"asking": func(m *model) { press(m, "a", "enter") }, "form": func(m *model) { press(m, "n") },
		"job": func(m *model) {
			m.jobs = []*job{{machine: "alpha", title: "vmgen x", lines: []string{strings.Repeat("y", 300)}}}
		},
		"choose":   func(m *model) { m.chooser = &chooser{title: "t", items: []string{strings.Repeat("d/", 200), "."}} },
		"job open": func(m *model) { m.jobs = []*job{{title: "vmgen x", done: true}}; m.jobOpen = true },
	}
	for name, set := range states {
		for _, size := range [][2]int{{70, 18}, {120, 32}, {220, 60}} {
			for i := range tabs {
				m := testModel(t)
				m.w, m.h, m.tab = size[0], size[1], i
				set(m)
				lines := strings.Split(m.View(), "\n")
				if len(lines) != m.h {
					t.Fatalf("%s %v tab %d: %d lines", name, size, i, len(lines))
				}
				for n, l := range lines {
					if w := ansi.StringWidth(l); w != m.w {
						t.Fatalf("%s %v tab %d line %d: %d cells", name, size, i, n, w)
					}
				}
			}
		}
	}
}

func TestAddSearchesEverythingAndStartsClean(t *testing.T) {
	m := testModel(t)
	press(m, "a")
	typed(m, "ffmpeg")
	press(m, "space")
	typed(m, "terra") // typing after a tick is a new search
	if m.picker.query != "terra" {
		t.Fatalf("query %q", m.picker.query)
	}
	press(m, "space")
	typed(m, "postgres")
	press(m, "space", "enter")
	if !m.picker.asking || len(m.jobs) != 0 {
		t.Fatal("it must show the ticks before doing anything")
	}
	press(m, "enter")
	want := "vmgen set alpha --with terraform --service postgres --apt ffmpeg"
	if m.picker != nil || lastJob(m) != want {
		t.Fatalf("got %q", lastJob(m))
	}
	m.jobs[0].done = true
	press(m, "a")
	if m.picker.query != "" || len(m.picker.picks) != 0 {
		t.Fatal("the last search and ticks are still there")
	}
}

func TestEnterOnOneResultAddsItAndOneChangeAtATime(t *testing.T) {
	m := testModel(t)
	press(m, "/")
	typed(m, "jq")
	press(m, "enter", "enter")
	if lastJob(m) != "vmgen set alpha --apt jq" {
		t.Fatalf("got %q", lastJob(m))
	}
	press(m, "a")
	typed(m, "jq")
	press(m, "enter", "enter")
	if len(m.jobs) != 1 || !strings.Contains(m.status, "busy") {
		t.Fatal("a second change must wait for the first", m.status)
	}
}

func TestEscLeavesTheSearch(t *testing.T) {
	m := testModel(t)
	press(m, "a")
	typed(m, "jq")
	press(m, "esc")
	if m.picker == nil || m.picker.query != "" {
		t.Fatal("first esc clears the search")
	}
	press(m, "esc")
	if m.picker != nil || len(m.jobs) != 0 {
		t.Fatal("second esc closes")
	}
}

func TestRemove(t *testing.T) {
	m := testModel(t)
	press(m, "x", "space", "down", "space", "enter", "enter")
	if lastJob(m) != "vmgen set alpha --without redis,node" {
		t.Fatalf("got %q", lastJob(m))
	}
}

func TestNewMachineForm(t *testing.T) {
	m := testModel(t)
	press(m, "n")
	f := m.form
	f.fields[0].value = ""
	if _, _, wrong := f.args(); wrong == "" {
		t.Fatal("accepted an empty folder")
	}
	f.fields[0].value = "--all"
	if _, _, wrong := f.args(); wrong == "" {
		t.Fatal("accepted a folder that reads as a flag")
	}
	f.fields[0].value = "/p/My_Web"
	press(m, "down", "down", "enter")
	typed(m, "tauri")
	press(m, "enter", "enter")
	name, got, wrong := f.args()
	want := []string{"new", "my-web", "/p/My_Web", "--with", "tauri"}
	if wrong != "" || name != "my-web" || !slices.Equal(got, want) {
		t.Fatalf("got %v %q", got, wrong)
	}
	f.fields[1].value = "Web!"
	if _, _, wrong := f.args(); wrong == "" {
		t.Fatal("accepted a bad name")
	}
}

func TestANewMachineIsSelectedWhenItAppears(t *testing.T) {
	m := testModel(t)
	m.follow = "gamma"
	m.setSnapshot(snapshot{envs: append(m.snap.envs, row{env: envs.Env{Name: "gamma"}, state: "stopped"})})
	if r, _ := m.selected(); r.env.Name != "gamma" || m.follow != "" {
		t.Fatal("selected", r.env.Name)
	}
}

func TestAfterADeleteAMachineIsStillSelected(t *testing.T) {
	m := testModel(t)
	press(m, "down")
	m.setSnapshot(snapshot{envs: m.snap.envs[:1]})
	if r, ok := m.selected(); !ok || r.env.Name != "alpha" {
		t.Fatal("not on the machine that is left")
	}
}

func TestConsoleEscapesAreNotShown(t *testing.T) {
	if got := clean("\x1b[!p\x1b]104\x07\x1b[32mDebian\x1b[0m \x1b(Bok\r"); got != "Debian ok" {
		t.Fatalf("%q", got)
	}
}

func TestDeleteAsksFirst(t *testing.T) {
	m := testModel(t)
	press(m, "d")
	if m.confirm == nil || len(m.jobs) != 0 {
		t.Fatal("delete did not wait for an answer")
	}
	press(m, "n")
	if m.confirm != nil || len(m.jobs) != 0 {
		t.Fatal("no should do nothing")
	}
	press(m, "d", "y")
	if lastJob(m) != "vmgen rm -y alpha" {
		t.Fatalf("got %q", lastJob(m))
	}
}

func TestTheSameMachineStaysSelected(t *testing.T) {
	m := testModel(t)
	press(m, "down")
	m.setSnapshot(snapshot{envs: []row{m.snap.envs[1]}})
	if r, ok := m.selected(); !ok || r.env.Name != "beta" {
		t.Fatal("selection moved")
	}
}

func TestClickSelectsAMachineAndATab(t *testing.T) {
	m := testModel(t)
	m.w, m.h = 120, 32
	m.View()
	click := func(x, y int) {
		m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		m.View()
	}
	click(3, 3)
	if m.sel != 1 {
		t.Fatalf("selected %d", m.sel)
	}
	click(sideW+2+8, 2) // the second tab
	if tabs[m.tab].name != "Tools" {
		t.Fatalf("tab %d", m.tab)
	}
}

func TestUpdateOnlyWhenTheProjectFileChanged(t *testing.T) {
	m := testModel(t)
	if m.act("u") != nil || m.status == "" {
		t.Fatal("updated a machine that is up to date")
	}
	m.snap.envs[0].changed = true
	if b := m.buttons(); b[0].key != "u" || m.act("u") == nil {
		t.Fatal("no way to update:", b)
	}
}
