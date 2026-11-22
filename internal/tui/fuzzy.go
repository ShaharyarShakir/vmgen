package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/sahilm/fuzzy"
)

type fuzzyItem struct {
	text    string
	matches []int
}

type fuzzyModel struct {
	header    string
	ti        textinput.Model
	options   []string
	filtered  []fuzzyItem
	cursor    int
	choice    string
	cancelled bool
	height    int
}

func (m *fuzzyModel) updateFilter() {
	query := strings.TrimSpace(m.ti.Value())
	if query == "" {
		m.filtered = make([]fuzzyItem, len(m.options))
		for i, o := range m.options {
			m.filtered[i] = fuzzyItem{text: o}
		}
	} else {
		matches := fuzzy.Find(query, m.options)
		m.filtered = make([]fuzzyItem, len(matches))
		for i, match := range matches {
			m.filtered[i] = fuzzyItem{
				text:    match.Str,
				matches: match.MatchedIndexes,
			}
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

func (m fuzzyModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m fuzzyModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			if len(m.filtered) > 0 && m.cursor < len(m.filtered) {
				m.choice = m.filtered[m.cursor].text
			} else if len(m.options) > 0 && m.ti.Value() == "" {
				m.choice = m.options[0]
			}
			return m, tea.Quit

		case "esc", "ctrl+c":
			m.cancelled = true
			return m, tea.Quit

		case "up", "ctrl+p":
			if m.cursor > 0 {
				m.cursor--
			}
			return m, nil

		case "down", "ctrl+n":
			if m.cursor < len(m.filtered)-1 {
				m.cursor++
			}
			return m, nil
		}
	}

	var cmd tea.Cmd
	prevVal := m.ti.Value()
	m.ti, cmd = m.ti.Update(msg)
	if m.ti.Value() != prevVal {
		m.updateFilter()
	}
	return m, cmd
}

func (m fuzzyModel) View() string {
	if m.choice != "" {
		return lipgloss.NewStyle().Foreground(accent).Render("› "+m.choice) + "\n"
	}
	if m.cancelled {
		return ""
	}

	var sb strings.Builder
	h := lipgloss.NewStyle().Foreground(accent).Bold(true).Render(m.header)
	sb.WriteString(h + "\n")
	sb.WriteString(m.ti.View() + "\n\n")

	if len(m.filtered) == 0 {
		sb.WriteString(lipgloss.NewStyle().Foreground(muted).Render("  no matching folders found") + "\n")
	} else {
		maxItems := m.height
		if maxItems <= 0 {
			maxItems = 12
		}

		start := 0
		if m.cursor >= maxItems {
			start = m.cursor - maxItems + 1
		}
		end := start + maxItems
		if end > len(m.filtered) {
			end = len(m.filtered)
		}

		matchStyle := lipgloss.NewStyle().Foreground(accent).Bold(true).Underline(true)
		selectedStyle := lipgloss.NewStyle().Foreground(accent).Bold(true)
		normalStyle := lipgloss.NewStyle()

		for i := start; i < end; i++ {
			item := m.filtered[i]
			isCursor := (i == m.cursor)

			prefix := "  "
			if isCursor {
				prefix = lipgloss.NewStyle().Foreground(accent).Render("› ")
			}

			// Render item text with highlighted matches
			matchSet := make(map[int]bool)
			for _, idx := range item.matches {
				matchSet[idx] = true
			}

			var line strings.Builder
			for runeIdx, r := range []rune(item.text) {
				s := string(r)
				if matchSet[runeIdx] {
					line.WriteString(matchStyle.Render(s))
				} else if isCursor {
					line.WriteString(selectedStyle.Render(s))
				} else {
					line.WriteString(normalStyle.Render(s))
				}
			}

			sb.WriteString(prefix + line.String() + "\n")
		}

		if len(m.filtered) > maxItems {
			sb.WriteString(lipgloss.NewStyle().Foreground(muted).Render(fmt.Sprintf("  [%d/%d items]", m.cursor+1, len(m.filtered))) + "\n")
		}
	}

	sb.WriteString("\n" + lipgloss.NewStyle().Foreground(muted).Render("enter: select · esc: cancel · ↑/↓: move") + "\n")
	return sb.String()
}

// FuzzyChoose provides an interactive fuzzy search picker with live filtering.
func (UI) FuzzyChoose(header string, options []string) string {
	if len(options) == 0 {
		return ""
	}

	ti := textinput.New()
	ti.Prompt = "› "
	ti.Placeholder = "type to search..."
	ti.Focus()

	m := fuzzyModel{
		header:  header,
		ti:      ti,
		options: options,
		height:  12,
	}
	m.updateFilter()

	final, err := run(m)
	if err != nil {
		return ""
	}
	res := final.(fuzzyModel)
	if res.cancelled {
		return ""
	}
	return res.choice
}
