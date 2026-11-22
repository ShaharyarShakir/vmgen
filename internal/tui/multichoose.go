package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type multiChooseItem struct {
	key         string
	description string
	selected    bool
}

type multiChooseModel struct {
	header    string
	items     []multiChooseItem
	cursor    int
	done      bool
	cancelled bool
}

func (m multiChooseModel) Init() tea.Cmd { return nil }

func (m multiChooseModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch {
		case k.Type == tea.KeySpace || k.String() == " " || k.String() == "space" || k.String() == "x" || k.String() == "X":
			if len(m.items) > 0 && m.cursor >= 0 && m.cursor < len(m.items) {
				m.items[m.cursor].selected = !m.items[m.cursor].selected
			}
		case k.Type == tea.KeyUp || k.String() == "up" || k.String() == "k" || k.Type == tea.KeyShiftTab:
			if len(m.items) > 0 {
				m.cursor = (m.cursor - 1 + len(m.items)) % len(m.items)
			}
		case k.Type == tea.KeyDown || k.String() == "down" || k.String() == "j" || k.Type == tea.KeyTab:
			if len(m.items) > 0 {
				m.cursor = (m.cursor + 1) % len(m.items)
			}
		case len(k.String()) == 1 && k.String()[0] >= '1' && k.String()[0] <= '9':
			idx := int(k.String()[0] - '1')
			if idx < len(m.items) {
				m.cursor = idx
				m.items[idx].selected = !m.items[idx].selected
			}
		case k.String() == "a" || k.String() == "A":
			allSelected := true
			for _, it := range m.items {
				if !it.selected {
					allSelected = false
					break
				}
			}
			for i := range m.items {
				m.items[i].selected = !allSelected
			}
		case k.Type == tea.KeyEnter || k.String() == "enter":
			m.done = true
			return m, tea.Quit
		case k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC || k.String() == "esc" || k.String() == "ctrl+c" || k.String() == "q" || k.String() == "Q":
			m.cancelled = true
			m.done = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m multiChooseModel) View() string {
	if m.done {
		if m.cancelled {
			return lipgloss.NewStyle().Foreground(muted).Render("› skipped") + "\n"
		}
		var picked []string
		for _, it := range m.items {
			if it.selected {
				picked = append(picked, it.key)
			}
		}
		if len(picked) == 0 {
			return lipgloss.NewStyle().Foreground(muted).Render("› none selected") + "\n"
		}
		return lipgloss.NewStyle().Foreground(accent).Render("› "+strings.Join(picked, ", ")) + "\n"
	}

	maxKey := 0
	for _, it := range m.items {
		if len(it.key) > maxKey {
			maxKey = len(it.key)
		}
	}

	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(accent).Render(m.header))
	b.WriteString("\n\n")

	for i, it := range m.items {
		cursorStr := "  "
		if m.cursor == i {
			cursorStr = lipgloss.NewStyle().Foreground(accent).Bold(true).Render("› ")
		}

		checkStr := lipgloss.NewStyle().Foreground(muted).Render("[ ] ")
		if it.selected {
			checkStr = lipgloss.NewStyle().Foreground(good).Bold(true).Render("[●] ")
		}

		keyPad := fmt.Sprintf("%-*s", maxKey+2, it.key)
		var keyStr, descStr string
		if m.cursor == i {
			keyStr = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true).Render(keyPad)
			descStr = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Render(it.description)
		} else {
			keyStr = lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(keyPad)
			descStr = lipgloss.NewStyle().Foreground(muted).Render(it.description)
		}

		b.WriteString(cursorStr)
		b.WriteString(checkStr)
		b.WriteString(keyStr)
		if it.description != "" {
			b.WriteString(descStr)
		}
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(lipgloss.NewStyle().Foreground(muted).Render("  ↑/↓ move • space/1-8 toggle • a all • enter confirm • esc skip"))
	b.WriteString("\n")

	return b.String()
}

// MultiChoose prompts the user to select one or more options with checkboxes/radios.
func (UI) MultiChoose(header string, options []string, initialSelected []string) []string {
	if len(options) == 0 {
		return nil
	}
	selMap := make(map[string]bool)
	for _, s := range initialSelected {
		selMap[s] = true
	}

	items := make([]multiChooseItem, len(options))
	for i, o := range options {
		key := o
		desc := ""
		if parts := strings.SplitN(o, "\t", 2); len(parts) == 2 {
			key = parts[0]
			desc = parts[1]
		}
		items[i] = multiChooseItem{
			key:         key,
			description: desc,
			selected:    selMap[key],
		}
	}

	final, err := run(multiChooseModel{
		header: header,
		items:  items,
	})
	if err != nil {
		return initialSelected
	}
	m := final.(multiChooseModel)
	if m.cancelled {
		return nil
	}
	var res []string
	for _, it := range m.items {
		if it.selected {
			res = append(res, it.key)
		}
	}
	return res
}
