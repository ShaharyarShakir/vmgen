package tui

import (
	"os"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type inputModel struct {
	header    string
	ti        textinput.Model
	def       string
	done      bool
	cancelled bool
}

func (m inputModel) Init() tea.Cmd { return textinput.Blink }

func (m inputModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.done = true
			return m, tea.Quit
		case "ctrl+c", "esc":
			m.cancelled = true
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

func (m inputModel) View() string {
	h := lipgloss.NewStyle().Foreground(accent).Bold(true).Render(m.header)
	if m.done {
		return h + " " + m.ti.Value() + "\n"
	}
	return h + "\n" + m.ti.View() + "\n"
}

// Input asks for a line (a blank answer gives def; esc or ctrl+c exits with status 130).
func (UI) Input(header, def string) string {
	ti := textinput.New()
	ti.SetValue(def)
	ti.CursorEnd()
	ti.Prompt = "› "
	ti.Width = 60
	ti.Focus()
	final, err := run(inputModel{header: header, ti: ti, def: def})
	if err != nil {
		os.Exit(130)
	}
	m := final.(inputModel)
	if m.cancelled {
		os.Exit(130)
	}
	if v := m.ti.Value(); v != "" {
		return v
	}
	return def
}
