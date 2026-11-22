package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type confirmModel struct {
	q    string
	yes  bool
	done bool
}

func (m confirmModel) Init() tea.Cmd { return nil }

func (m confirmModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "y", "Y":
			m.yes, m.done = true, true
			return m, tea.Quit
		case "n", "N", "esc", "ctrl+c", "q":
			m.yes, m.done = false, true
			return m, tea.Quit
		case "left", "h":
			m.yes = true
		case "right", "l":
			m.yes = false
		case "tab":
			m.yes = !m.yes
		case "enter":
			m.done = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m confirmModel) View() string {
	on := lipgloss.NewStyle().Background(accent).Foreground(onAcc).Padding(0, 2)
	off := lipgloss.NewStyle().Foreground(muted).Padding(0, 2)
	yes, no := off.Render("Yes"), on.Render("No")
	if m.yes {
		yes, no = on.Render("Yes"), off.Render("No")
	}
	q := lipgloss.NewStyle().Bold(true).Render(m.q)
	if m.done {
		ans := "No"
		if m.yes {
			ans = "Yes"
		}
		return q + " " + lipgloss.NewStyle().Foreground(accent).Render(ans) + "\n"
	}
	return q + "\n\n" + yes + " " + no + "\n"
}

// Confirm asks yes/no (y/n, arrows, tab, enter; default No).
func (UI) Confirm(question string) bool {
	final, err := run(confirmModel{q: question})
	if err != nil {
		return false
	}
	return final.(confirmModel).yes
}
