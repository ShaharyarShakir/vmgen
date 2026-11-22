package tui

import (
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type spinDone struct{ err error }

type spinModel struct {
	title string
	sp    spinner.Model
	fn    func() error
	err   error
	done  bool
}

func (m spinModel) Init() tea.Cmd {
	return tea.Batch(m.sp.Tick, func() tea.Msg { return spinDone{m.fn()} })
}

func (m spinModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case spinDone:
		m.err, m.done = msg.err, true
		return m, tea.Quit
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.sp, cmd = m.sp.Update(msg)
	return m, cmd
}

func (m spinModel) View() string {
	if m.done {
		return ""
	}
	return m.sp.View() + " " + m.title + "\n"
}

// Spin shows a spinner while fn runs. Ctrl+C abandons the wait (fn keeps running to completion).
func (UI) Spin(title string, fn func() error) error {
	sp := spinner.New(spinner.WithSpinner(spinner.Dot))
	sp.Style = lipgloss.NewStyle().Foreground(accent)
	final, err := run(spinModel{title: title, sp: sp, fn: fn})
	if err != nil {
		return fn()
	}
	m := final.(spinModel)
	if !m.done {
		return errInterrupted
	}
	return m.err
}
