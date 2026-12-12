package dash

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// These tests feed the model made-up state. They do not prove that a command it starts succeeds, nor how
// a real terminal draws or reports clicks.

func testModel(t *testing.T) *model {
	t.Helper()
	m := newModel(t.TempDir(), "/bin/echo")
	m.snap = snapshot{
		envs: []row{{name: "alpha", cells: []string{"alpha", "stopped", "-", "node", "/p"}},
			{name: "beta", running: true, cells: []string{"beta", "running", "300M", "rust", "/q"}}},
		installed: map[string]string{"node": "22"},
	}
	m.tools = [][2]string{{"foundry", "aqua:foundry-rs/foundry"}, {"node", "core:node"}, {"zig", "core:zig"}}
	m.cpu, m.mem = []float64{0.1, 0.9}, []float64{0.5}
	return m
}

func press(m *model, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "right":
			msg = tea.KeyMsg{Type: tea.KeyRight}
		}
		m.Update(msg)
	}
}

func TestViewFillsTheTerminalExactly(t *testing.T) {
	m := testModel(t)
	for _, size := range [][2]int{{70, 18}, {120, 32}, {220, 60}} {
		m.w, m.h = size[0], size[1]
		for page := range pageNames {
			for _, withForm := range []bool{false, true} {
				m.page, m.form = page, nil
				if withForm {
					m.form = newEnvForm(nil)
				}
				lines := strings.Split(m.View(), "\n")
				if len(lines) != m.h {
					t.Fatalf("%v page %d form %v: %d lines", size, page, withForm, len(lines))
				}
				for i, l := range lines {
					if w := ansi.StringWidth(l); w != m.w && !(withForm && m.h < 24) {
						t.Fatalf("%v page %d form %v line %d: %d cells", size, page, withForm, i, w)
					}
				}
			}
		}
	}
}

func TestEnvFormBuildsTheCommand(t *testing.T) {
	f := newEnvForm([]string{"foundry", "node"})
	f.fields[0].value = ""
	if _, wrong := f.args(f); wrong == "" {
		t.Fatal("accepted an empty folder")
	}
	f.fields[0].value = "--all"
	if _, wrong := f.args(f); wrong == "" {
		t.Fatal("accepted a folder that reads as a flag")
	}
	f.fields[0].value = "/p/My_Web"
	f.fields[4].value = "3000"
	got, wrong := f.args(f)
	want := []string{"new", "my-web", "/p/My_Web", "-m", "2048", "--with", "foundry,node", "-p", "3000"}
	if wrong != "" || !slices.Equal(got, want) {
		t.Fatalf("empty name: got %v %q", got, wrong)
	}
	f.fields[1].value = "web"
	if got, _ := f.args(f); got[1] != "web" {
		t.Fatalf("typed name ignored: %v", got)
	}
	f.fields[1].value = "Web!"
	if _, wrong := f.args(f); wrong == "" {
		t.Fatal("accepted a bad name")
	}
}

func TestDeleteAsksFirst(t *testing.T) {
	m := testModel(t)
	press(m, "2", "d")
	if m.confirm == nil || len(m.jobs) != 0 {
		t.Fatal("delete did not wait for an answer")
	}
	press(m, "n")
	if m.confirm != nil || len(m.jobs) != 0 {
		t.Fatal("no should do nothing")
	}
	press(m, "d", "y")
	if len(m.jobs) != 1 || m.jobs[0].title != "vmgen rm -y alpha" {
		t.Fatalf("jobs %+v", m.jobs)
	}
}

func TestToolSearchAndPick(t *testing.T) {
	m := testModel(t)
	press(m, "3")
	if got := m.toolRows()[0][0]; got != "node" {
		t.Fatalf("installed tool should come first, got %s", got)
	}
	press(m, "/", "f", "o", "u", "enter", " ")
	if !m.picked["foundry"] {
		t.Fatalf("picked %v", m.picked)
	}
}

func TestClickSelectsARow(t *testing.T) {
	m := testModel(t)
	m.w, m.h, m.page = 120, 32, pageEnvs
	m.View()
	m.Update(tea.MouseMsg{X: 30, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.cursor[pageEnvs] != 1 {
		t.Fatalf("cursor %d", m.cursor[pageEnvs])
	}
}
