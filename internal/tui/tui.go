// Package tui is vmgen's terminal UI, built on Bubble Tea: menus with filtering, confirmations, text input, a spinner and a framed
// summary. It implements prompt.Prompter; everything draws on stderr so a command's stdout stays clean for scripts.
package tui

import (
	"fmt"
	"os"
	"vmgen/internal/theme"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// UI is the Bubble Tea implementation of prompt.Prompter.
type UI struct{}

// New returns the terminal UI. It does not ask the terminal for its background colour (that query stalls for seconds in terminals
// and multiplexers that never answer); dark is assumed unless VMGEN_THEME=light.
func New() UI {
	lipgloss.SetHasDarkBackground(os.Getenv("VMGEN_THEME") != "light")
	return UI{}
}

var (
	accent = lipgloss.Color(theme.C(theme.Current.Accent))
	muted  = lipgloss.Color(theme.C(theme.Current.Muted))
	good   = lipgloss.Color(theme.C(theme.Current.Good))
	onAcc  = lipgloss.Color(theme.C(theme.Current.OnAccent))
)

// run shows one model inline (no alternate screen) and returns its final state.
func run(m tea.Model) (tea.Model, error) {
	return tea.NewProgram(m, tea.WithOutput(os.Stderr), tea.WithInput(os.Stdin)).Run()
}

// Box prints text in a rounded frame.
func (UI) Box(text string) {
	fmt.Println(lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 2).Margin(1, 0).Render(text))
}

var errInterrupted = fmt.Errorf("interrupted")
