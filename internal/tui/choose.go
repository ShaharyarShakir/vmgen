package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type chooseItem struct {
	raw         string
	key         string
	description string
}

type chooseModel struct {
	header    string
	items     []chooseItem
	cursor    int
	choice    string
	done      bool
	cancelled bool
	filter    string
	filtered  []int
}

func (m chooseModel) Init() tea.Cmd { return nil }

func (m *chooseModel) updateFilter() {
	m.filtered = nil
	q := strings.ToLower(strings.TrimSpace(m.filter))
	for i, it := range m.items {
		if q == "" || strings.Contains(strings.ToLower(it.raw), q) {
			m.filtered = append(m.filtered, i)
		}
	}
	if m.cursor >= len(m.filtered) {
		if len(m.filtered) > 0 {
			m.cursor = len(m.filtered) - 1
		} else {
			m.cursor = 0
		}
	}
}

func (m chooseModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch {
		case k.Type == tea.KeyEnter || k.String() == "enter":
			if len(m.filtered) > 0 && m.cursor >= 0 && m.cursor < len(m.filtered) {
				m.choice = m.items[m.filtered[m.cursor]].raw
			}
			m.done = true
			return m, tea.Quit

		case k.Type == tea.KeyCtrlC:
			m.cancelled = true
			m.done = true
			return m, tea.Quit

		case k.Type == tea.KeyEsc || k.String() == "esc":
			if m.filter != "" {
				m.filter = ""
				m.updateFilter()
			} else {
				m.cancelled = true
				m.done = true
				return m, tea.Quit
			}

		case k.Type == tea.KeyUp || k.String() == "up" || (m.filter == "" && k.String() == "k") || k.Type == tea.KeyShiftTab:
			if len(m.filtered) > 0 {
				m.cursor = (m.cursor - 1 + len(m.filtered)) % len(m.filtered)
			}

		case k.Type == tea.KeyDown || k.String() == "down" || (m.filter == "" && k.String() == "j") || k.Type == tea.KeyTab:
			if len(m.filtered) > 0 {
				m.cursor = (m.cursor + 1) % len(m.filtered)
			}

		case k.Type == tea.KeyBackspace || k.Type == tea.KeyDelete:
			if len(m.filter) > 0 {
				m.filter = m.filter[:len(m.filter)-1]
				m.updateFilter()
			}

		case m.filter == "" && len(k.String()) == 1 && k.String()[0] >= '1' && k.String()[0] <= '9':
			idx := int(k.String()[0] - '1')
			if idx < len(m.filtered) {
				m.cursor = idx
			}

		case k.String() == "/" && m.filter == "":
			m.filter = ""
			m.updateFilter()

		case len(k.Runes) > 0:
			r := k.Runes[0]
			if r >= 32 && r <= 126 {
				m.filter += string(r)
				m.updateFilter()
			}
		}
	}
	return m, nil
}

func (m chooseModel) View() string {
	if m.done {
		if m.choice != "" {
			return lipgloss.NewStyle().Foreground(accent).Render("› "+m.choice) + "\n"
		}
		return ""
	}

	var b strings.Builder
	headerStr := lipgloss.NewStyle().Bold(true).Foreground(accent).Render(m.header)
	b.WriteString(headerStr)
	if m.filter != "" {
		b.WriteString(" " + lipgloss.NewStyle().Foreground(muted).Render(fmt.Sprintf("[filter: %s]", m.filter)))
	}
	b.WriteString("\n\n")

	if len(m.filtered) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(muted).Render("  (no matching options)") + "\n")
		return b.String()
	}

	maxKey := 0
	for _, idx := range m.filtered {
		it := m.items[idx]
		if it.description != "" && len(it.key) > maxKey {
			maxKey = len(it.key)
		}
	}

	maxVisible := 14
	start := 0
	if m.cursor >= maxVisible {
		start = m.cursor - maxVisible + 1
	}
	end := start + maxVisible
	if end > len(m.filtered) {
		end = len(m.filtered)
	}

	if start > 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(muted).Render("  ↑ ...") + "\n")
	}

	for i := start; i < end; i++ {
		idx := m.filtered[i]
		it := m.items[idx]
		selected := i == m.cursor

		cursorStr := "  "
		if selected {
			cursorStr = lipgloss.NewStyle().Foreground(accent).Bold(true).Render("› ")
		}

		var line string
		if it.description != "" {
			pad := maxKey - len(it.key)
			if pad < 0 {
				pad = 0
			}
			keyPart := it.key
			if selected {
				keyPart = lipgloss.NewStyle().Bold(true).Foreground(accent).Render(keyPart)
			}
			descPart := lipgloss.NewStyle().Foreground(muted).Render(it.description)
			line = fmt.Sprintf("%s%s%s  %s", cursorStr, keyPart, strings.Repeat(" ", pad), descPart)
		} else {
			text := it.raw
			if selected {
				text = lipgloss.NewStyle().Bold(true).Foreground(accent).Render(text)
			}
			line = fmt.Sprintf("%s%s", cursorStr, text)
		}

		b.WriteString(line + "\n")
	}

	if end < len(m.filtered) {
		b.WriteString(lipgloss.NewStyle().Foreground(muted).Render(fmt.Sprintf("  ↓ ... (%d more)", len(m.filtered)-end)) + "\n")
	}

	return b.String()
}

// Choose lists the options (type to filter; arrows or j/k to move; numbers 1-9 to jump; enter picks; esc cancels).
func (UI) Choose(header string, options []string) string {
	if len(options) == 0 {
		return ""
	}

	items := make([]chooseItem, len(options))
	for i, o := range options {
		raw := o
		key := o
		desc := ""
		if parts := strings.SplitN(o, "\t", 2); len(parts) == 2 {
			key = parts[0]
			desc = parts[1]
		}
		items[i] = chooseItem{
			raw:         raw,
			key:         key,
			description: desc,
		}
	}

	m := chooseModel{
		header: header,
		items:  items,
	}
	m.updateFilter()

	final, err := run(m)
	if err != nil {
		return ""
	}
	res := final.(chooseModel)
	if res.cancelled {
		return ""
	}
	return res.choice
}
