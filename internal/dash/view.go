package dash

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const sideW = 22

func (m *model) click(x0, x1, y int, do func() tea.Cmd) {
	m.hits = append(m.hits, hit{x0, x1, y, do})
}

// covered reports whether something else has the keyboard, so clicks on the list and tabs are ignored.
func (m *model) covered() bool {
	return m.chooser != nil || m.picker != nil || m.form != nil || m.confirm != nil || m.help || m.jobOpen
}

var helpLines = []string{
	"↑ ↓        choose a machine",
	"← → 1-5    choose a tab",
	"a  or  /   add presets, services, tools or Debian packages",
	"x          remove",
	"enter      shell inside (starts the machine)",
	"s          start or stop",
	"o  z       open in VS Code or Zed (pick the folder)",
	"p          snapshot",
	"u          make it follow a changed vmgen.yaml",
	"d          delete",
	"n          new machine",
	"e          output of the last command",
	"q          quit",
	"",
	"In the search: type, space ticks, enter continues, esc goes back.",
}

func (m *model) View() string {
	m.hits = m.hits[:0]
	if m.w < 70 || m.h < 18 {
		return fmt.Sprintf("vmgen needs a terminal of at least 70x18 (this is %dx%d). ctrl+c quits.", m.w, m.h)
	}
	bodyH, mainW := m.h-3, m.w-sideW

	diskUsed := 0.0
	if m.cur.diskSize > 0 {
		diskUsed = 1 - float64(m.cur.diskFree)/float64(m.cur.diskSize)
	}
	head := " " + cSel.Render(" vmgen ") + "   CPU " + meter(last(m.cpu), 8) + fmt.Sprintf(" %3.0f%%", last(m.cpu)*100) +
		"   RAM " + meter(last(m.mem), 8) + " " + gib(m.cur.memUsed) + "/" + gib(m.cur.memTotal) +
		"   Disk " + meter(diskUsed, 8) + " " + gib(m.cur.diskFree) + " free"

	lines := []string{fit(head, m.w)}
	side := m.viewSide(bodyH)

	// a command's output takes the bottom of the right side while it runs, and stays when it failed
	var panel []string
	topH := bodyH
	if j := m.shownJob(); j != nil && !m.jobOpen {
		n := max(5, min(9, bodyH/3))
		topH = bodyH - n
		panel = m.viewJob(j, mainW, n)
	}
	var main []string
	switch {
	case m.help:
		main = box("Keys (any key closes)", mainW, topH, helpLines)
	case m.chooser != nil:
		main = m.viewChooser(mainW, topH, 1)
	case m.picker != nil:
		main = m.viewPicker(mainW, topH, 1)
	case m.form != nil:
		main = m.viewForm(mainW, topH)
	case m.jobOpen && len(m.jobs) > 0:
		main = m.viewJob(m.jobs[len(m.jobs)-1], mainW, topH)
	case m.sel == m.hostRow():
		main = m.viewHost(mainW, topH)
	case m.sel == m.newRow():
		main = box("New machine", mainW, topH, []string{"",
			"  A machine is a small Linux VM for one project folder.", "",
			"  Press " + cSel.Render(" enter ") + " to make one."})
	default:
		main = m.viewMachine(mainW, topH)
	}
	main = append(main, panel...)

	for i := 0; i < bodyH; i++ {
		l := ""
		if i < len(main) {
			l = main[i]
		}
		lines = append(lines, side[i]+fit(l, mainW))
	}

	status := m.status
	if m.confirm != nil {
		status = cBad.Bold(true).Render(m.confirm.question + "  y / n")
	} else if status == "" {
		status = m.lastDone()
	}
	lines = append(lines, fit(" "+status, m.w), fit(m.viewFoot(), m.w))
	return strings.Join(lines, "\n")
}

func (m *model) lastDone() string {
	if len(m.jobs) == 0 {
		return ""
	}
	if j := m.jobs[len(m.jobs)-1]; j.done && j.err == nil {
		return cGood.Render("✓ ") + cMuted.Render(j.title)
	}
	return ""
}

func (m *model) viewSide(h int) []string {
	n := m.hostRow() + 1
	// "new machine" and "this computer" are part of the list; a blank line sets them apart
	m.sideScroll = window(m.sel, m.sideScroll, n, h-2)
	out := []string{fit(" "+cMuted.Render("MACHINES"), sideW)}
	for i := m.sideScroll; i < n && len(out) < h; i++ {
		if i == m.newRow() {
			out = append(out, strings.Repeat(" ", sideW))
		}
		var mark, label string
		switch i {
		case m.newRow():
			mark, label = "+", "new machine"
		case m.hostRow():
			mark, label = "≡", "this computer"
		default:
			r := m.snap.envs[i]
			label = r.env.Name
			switch {
			case m.busy(label):
				mark = cAccent.Render("◐")
			case r.state == "running":
				mark = cGood.Render("●")
			case r.running:
				mark = cBad.Render("!")
			default:
				mark = cMuted.Render("○")
			}
		}
		text := " " + mark + " " + fit(label, sideW-5)
		if i == m.sel {
			text = cSel.Render(" " + ansi.Strip(mark) + " " + fit(label, sideW-5))
		}
		idx := i
		m.click(0, sideW, 1+len(out), func() tea.Cmd {
			if !m.covered() {
				m.selectRow(idx)
			}
			return nil
		})
		out = append(out, fit(text, sideW))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", sideW))
	}
	return out[:h]
}

func (m *model) viewMachine(w, h int) []string {
	r, ok := m.selected()
	if !ok {
		return box("vmgen", w, h, []string{cMuted.Render("loading…")})
	}
	m.tab = max(0, min(m.tab, len(tabs)-1))
	// the tab bar is the first line inside the box: screen line 2
	bar, x := "", sideW+2
	for i, t := range tabs {
		label := " " + t.name + " "
		if i == m.tab {
			bar += cSel.Render(label)
		} else {
			bar += cMuted.Render(label)
		}
		bar += " "
		idx := i
		m.click(x, x+len(label), 2, func() tea.Cmd {
			if !m.covered() {
				m.tab, m.scroll = idx, 0
			}
			return nil
		})
		x += len(label) + 1
	}
	t := tabs[m.tab]
	text := t.lines(m, r)
	visible := max(1, h-4)
	m.scroll = max(0, min(m.scroll, len(text)-visible))
	if t.tail {
		end := len(text) - m.scroll
		text = text[max(0, end-visible):end]
	} else {
		text = text[min(m.scroll, len(text)):]
	}
	return box(r.env.Name+" · "+r.state, w, h, append([]string{bar, ""}, text...))
}

func (m *model) viewJob(j *job, w, h int) []string {
	mark := "◐ "
	if j.done && j.err != nil {
		mark = "✗ failed: "
	} else if j.done {
		mark = "✓ "
	}
	out := j.lines
	if j.done && j.err != nil {
		out = append(append([]string{}, out...), cBad.Render(j.err.Error()+"  (esc closes)"))
	}
	visible := max(0, h-2)
	up := 0
	if m.jobOpen {
		m.scroll = max(0, min(m.scroll, len(out)-visible))
		up = m.scroll
	}
	end := len(out) - up
	return box(mark+j.title, w, h, out[max(0, end-visible):end])
}

// viewHost is this computer: its load, what vmgen keeps on disk, and the shared tools.
func (m *model) viewHost(w, h int) []string {
	half := w / 2
	gh := max(2, min(5, h/4))
	cpu := box(fmt.Sprintf("CPU %.0f%%", last(m.cpu)*100), half, gh+2, graph(m.cpu, half-4, gh, cAccent))
	mem := box("Memory "+gib(m.cur.memUsed)+" of "+gib(m.cur.memTotal), w-half, gh+2, graph(m.mem, w-half-4, gh, cGood))
	var out []string
	for i := range cpu {
		out = append(out, cpu[i]+mem[i])
	}
	var names, tools []string
	for n := range m.snap.installed {
		names = append(names, n)
	}
	for _, n := range unique(names) {
		tools = append(tools, fit(n, 16)+cMuted.Render(m.snap.installed[n]))
	}
	if len(tools) == 0 {
		tools = []string{cMuted.Render("empty")}
	}
	var store []string
	for _, u := range m.storage {
		store = append(store, fit(u.name, 10)+fmt.Sprintf("%7s ", gib(u.mib))+
			meter(float64(u.mib)/float64(max(m.storage[0].mib, 1)), max(0, w-half-23)))
	}
	if m.storage == nil {
		store = []string{cMuted.Render("measuring…")}
	}
	left := box("Shared tools", half, h-len(out), tools)
	right := box("vmgen on disk", w-half, h-len(out), store)
	for i := range left {
		out = append(out, left[i]+right[i])
	}
	return out
}

// viewFoot shows the keys that work now; each is a button. What does not fit is left to "?".
func (m *model) viewFoot() string {
	buttons := m.buttons()
	width := func(b button) int { return ansi.StringWidth(b.key) + ansi.StringWidth(b.label) + 5 }
	total := 1
	for _, b := range buttons {
		total += width(b)
	}
	// drop from the middle of the list, keeping the first ones and the last two (help, quit)
	for total > m.w+2 && len(buttons) > 3 {
		i := len(buttons) - 3
		total -= width(buttons[i])
		buttons = append(buttons[:i:i], buttons[i+1:]...)
	}
	foot, x := " ", 1
	for _, b := range buttons {
		text := cSel.Render(" "+b.key+" ") + " " + b.label + "  "
		w := ansi.StringWidth(text)
		if !m.covered() {
			key := b.key
			m.click(x, x+w-2, m.h-1, func() tea.Cmd { return m.act(key) })
		}
		foot += text
		x += w
	}
	return foot
}
