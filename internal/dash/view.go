package dash

import (
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	accent = lipgloss.AdaptiveColor{Light: "#5b3fd9", Dark: "#a48cff"}
	muted  = lipgloss.AdaptiveColor{Light: "#6b6b75", Dark: "#7c7c8a"}
	good   = lipgloss.AdaptiveColor{Light: "#1a7f37", Dark: "#5fd787"}
	warn   = lipgloss.AdaptiveColor{Light: "#b35900", Dark: "#ffb454"}
	bad    = lipgloss.AdaptiveColor{Light: "#c0262d", Dark: "#ff6b6b"}

	cAccent = lipgloss.NewStyle().Foreground(accent)
	cMuted  = lipgloss.NewStyle().Foreground(muted)
	cGood   = lipgloss.NewStyle().Foreground(good)
	cBad    = lipgloss.NewStyle().Foreground(bad)
	cTitle  = lipgloss.NewStyle().Foreground(accent).Bold(true)
	cSel    = lipgloss.NewStyle().Background(accent).Foreground(lipgloss.AdaptiveColor{Light: "#ffffff", Dark: "#14121c"}).Bold(true)
)

const sideW = 20

func homeDir() string { h, _ := os.UserHomeDir(); return h }

// fit makes s exactly w cells wide.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// box draws a rounded panel of exactly w by h cells.
func box(title string, w, h int, lines []string) []string {
	if w < 4 || h < 2 {
		return make([]string, max(h, 0))
	}
	t := ansi.Truncate(title, w-6, "…")
	out := []string{cMuted.Render("╭─ ") + cTitle.Render(t) + cMuted.Render(" "+strings.Repeat("─", max(0, w-5-ansi.StringWidth(t)))+"╮")}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, cMuted.Render("│")+" "+fit(l, w-4)+" "+cMuted.Render("│"))
	}
	return append(out, cMuted.Render("╰"+strings.Repeat("─", w-2)+"╯"))
}

// graph draws the history as vertical bars, w wide and h tall, newest on the right.
func graph(hist []float64, w, h int, style lipgloss.Style) []string {
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	if len(hist) > w {
		hist = hist[len(hist)-w:]
	}
	out := make([]string, h)
	for row := 0; row < h; row++ {
		var b strings.Builder
		b.WriteString(strings.Repeat(" ", max(0, w-len(hist))))
		for _, v := range hist {
			level := int(v*float64(h*8)+0.5) - (h-1-row)*8
			if row == h-1 {
				level = max(level, 1)
			}
			b.WriteRune(blocks[max(0, min(level, 8))])
		}
		out[row] = style.Render(b.String())
	}
	return out
}

func meter(frac float64, w int) string {
	n := int(max(0, min(frac, 1))*float64(w) + 0.5)
	style := cGood
	if frac > 0.9 {
		style = cBad
	} else if frac > 0.75 {
		style = lipgloss.NewStyle().Foreground(warn)
	}
	return style.Render(strings.Repeat("━", n)) + cMuted.Render(strings.Repeat("─", w-n))
}

func last(h []float64) float64 {
	if len(h) == 0 {
		return 0
	}
	return h[len(h)-1]
}

func gib(mib uint64) string { return fmt.Sprintf("%.1fG", float64(mib)/1024) }

func (m *model) click(x0, x1, y int, do func() tea.Cmd) {
	m.hits = append(m.hits, hit{x0, x1, y, do})
}

func (m *model) View() string {
	m.hits = m.hits[:0]
	if m.w < 70 || m.h < 18 {
		return fmt.Sprintf("vmgen needs a terminal of at least 70x18 (this is %dx%d). q quits.", m.w, m.h)
	}
	bodyH, mainW := m.h-3, m.w-sideW

	diskUsed := 0.0
	if m.cur.diskSize > 0 {
		diskUsed = 1 - float64(m.cur.diskFree)/float64(m.cur.diskSize)
	}
	head := " " + cSel.Render(" vmgen ") + "   CPU " + meter(last(m.cpu), 10) + fmt.Sprintf(" %3.0f%%", last(m.cpu)*100) +
		"   RAM " + meter(last(m.mem), 10) + " " + gib(m.cur.memUsed) + "/" + gib(m.cur.memTotal) +
		"   Disk " + meter(diskUsed, 10) + " " + gib(m.cur.diskFree) + " free"

	counts := []int{0, len(m.snap.envs), len(m.snap.spaces), len(m.snap.vms), len(m.snap.mvms), len(m.snap.installed), 0}
	for _, j := range m.jobs {
		if !j.done {
			counts[pageActivity]++
		}
	}
	side := make([]string, bodyH)
	for i := range side {
		side[i] = strings.Repeat(" ", sideW)
	}
	for i, name := range pageNames {
		y := 1 + i*2
		if y >= bodyH {
			break
		}
		n := ""
		if counts[i] > 0 {
			n = fmt.Sprint(counts[i])
		}
		label := fit(fmt.Sprintf(" %d %s", i+1, name), sideW-5) + fmt.Sprintf("%3s ", n)
		if i == m.page {
			label = cSel.Render(label)
		}
		side[y] = fit(label, sideW)
		m.click(0, sideW, y+1, func() tea.Cmd {
			if m.form != nil || m.confirm != nil {
				return nil
			}
			return m.goTo(i)
		})
	}

	var main []string
	switch {
	case m.form != nil:
		main = m.viewForm(mainW, bodyH)
	case m.page == pageOverview:
		main = m.viewOverview(mainW, bodyH)
	case m.page == pageTools:
		main = m.viewTools(mainW, bodyH)
	case m.page == pageActivity:
		main = m.viewActivity(mainW, bodyH)
	default:
		main = m.viewTable(mainW, bodyH)
	}

	lines := []string{fit(head, m.w)}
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
	} else if status == "" && m.loading {
		status = cMuted.Render("refreshing…")
	}
	lines = append(lines, fit(" "+status, m.w))

	foot, x := " ", 1
	buttons := append(m.buttons(), button{"q", "quit"})
	if m.form != nil {
		buttons = []button{{"↑↓", "move"}, {"←→", "change"}, {"enter", "next / create"}, {"esc", "cancel"}}
	}
	for _, b := range buttons {
		text := cSel.Render(" "+b.key+" ") + " " + b.label + "  "
		w := ansi.StringWidth(text)
		if m.form == nil && m.confirm == nil {
			key := b.key
			m.click(x, x+w-2, m.h-1, func() tea.Cmd {
				if key == "q" {
					return tea.Quit
				}
				if key == "space" {
					key = " "
				}
				return m.act(key)
			})
		}
		foot += text
		x += w
	}
	return strings.Join(append(lines, fit(foot, m.w)), "\n")
}

func (m *model) viewOverview(w, h int) []string {
	half := w / 2
	gh := max(3, min(8, h/3))
	cpu := box(fmt.Sprintf("CPU %.0f%%", last(m.cpu)*100), half, gh+2, graph(m.cpu, half-4, gh, cAccent))
	mem := box("Memory "+gib(m.cur.memUsed)+" of "+gib(m.cur.memTotal), w-half, gh+2, graph(m.mem, w-half-4, gh, cGood))
	var out []string
	for i := range cpu {
		out = append(out, cpu[i]+mem[i])
	}

	var running []string
	for p, rows := range [][]row{m.snap.envs, m.snap.spaces, m.snap.vms, m.snap.mvms} {
		for _, r := range rows {
			if r.running {
				running = append(running, cGood.Render("● ")+fit(r.name, 24)+cMuted.Render(pageNames[pageEnvs+p]))
			}
		}
	}
	if len(running) == 0 {
		running = []string{cMuted.Render("Nothing is running. Press 2, then c, to make an environment.")}
	}
	left := box("Running", half, h-len(out), running)
	var store []string
	for _, u := range m.storage {
		store = append(store, fit(u.name, 14)+fmt.Sprintf("%7s ", gib(u.mib))+meter(float64(u.mib)/float64(max(m.storage[0].mib, 1)), max(0, w-half-27)))
	}
	if m.storage == nil {
		store = []string{cMuted.Render("measuring…")}
	}
	right := box("vmgen storage", w-half, h-len(out), store)
	for i := range left {
		out = append(out, left[i]+right[i])
	}
	return out
}

// window returns the first visible index so that the cursor stays on screen.
func (m *model) window(n, visible int) int {
	p := m.page
	if m.cursor[p] < m.scroll[p] {
		m.scroll[p] = m.cursor[p]
	}
	if m.cursor[p] >= m.scroll[p]+visible {
		m.scroll[p] = m.cursor[p] - visible + 1
	}
	m.scroll[p] = max(0, min(m.scroll[p], n-visible))
	return m.scroll[p]
}

var tableHead = map[int][]string{
	pageEnvs:   {"NAME", "STATE", "MEMORY", "LAYERS", "FOLDER"},
	pageSpaces: {"NAME", "STATE", "DISTRO", "TOOLS", "FOLDER"},
	pageVMs:    {"NAME", "STATE", "MEMORY", "SSH PORT", "USER"},
	pageMVMs:   {"NAME", "STATE", "MEMORY", "RAM", "IMAGE"},
}

// rowClicks makes the visible rows of a list selectable; top is the screen line of the first one.
func (m *model) rowClicks(first, n, top int) {
	for i := 0; i < n; i++ {
		idx := first + i
		m.click(sideW, m.w, top+i, func() tea.Cmd { m.cursor[m.page] = idx; return nil })
	}
}

func (m *model) viewTable(w, h int) []string {
	rows := m.rows()
	detailH := min(10, h/2)
	listH := h - detailH
	visible := listH - 3
	cols := []int{22, 10, 14, 18}
	if w < 90 {
		cols = []int{18, 9, 10, 12}
	}
	line := func(cells []string) string {
		s := ""
		for i, c := range cells {
			if i < len(cols) {
				c = fit(c, cols[i]-1) + " "
			}
			s += c
		}
		return s
	}
	lines := []string{cMuted.Render("  " + line(tableHead[m.page]))}
	first := m.window(len(rows), visible)
	for i := first; i < len(rows) && i < first+visible; i++ {
		r := rows[i]
		dot := cMuted.Render("○ ")
		if r.running {
			dot = cGood.Render("● ")
		}
		if i == m.cursor[m.page] {
			lines = append(lines, cSel.Render(fit("▸ "+line(r.cells), w-4)))
		} else {
			lines = append(lines, dot+line(r.cells))
		}
	}
	if len(rows) == 0 {
		lines = append(lines, cMuted.Render("  Nothing here yet. Press c to create one."))
	}
	// header line, panel border, then the column titles
	m.rowClicks(first, min(visible, len(rows)-first), 3)

	var detail []string
	title := "Details"
	if r, ok := m.selected(); ok {
		title = r.name
		for _, kv := range r.detail {
			detail = append(detail, cMuted.Render(fit(kv[0], 14))+kv[1])
		}
	}
	return append(box(pageNames[m.page], w, listH, lines), box(title, w, detailH, detail)...)
}

func (m *model) viewTools(w, h int) []string {
	list := m.toolRows()
	visible := h - 4
	search := cMuted.Render("press / to search " + fmt.Sprint(len(m.tools)) + " toolchains")
	if m.typing {
		search = cAccent.Render("search: ") + m.filter + "█"
	} else if m.filter != "" {
		search = cAccent.Render("search: ") + m.filter + cMuted.Render("  (esc clears)")
	}
	lines := []string{search, cMuted.Render("    " + fit("TOOL", 28) + fit("INSTALLED", 20) + "SOURCE")}
	first := m.window(len(list), visible)
	for i := first; i < len(list) && i < first+visible; i++ {
		name := list[i][0]
		mark := "[ ] "
		if m.picked[name] {
			mark = "[x] "
		}
		text := mark + fit(name, 28) + fit(m.snap.installed[name], 20) + list[i][1]
		if i == m.cursor[pageTools] {
			text = cSel.Render(fit(text, w-4))
		} else if m.snap.installed[name] != "" {
			text = cGood.Render(text)
		}
		lines = append(lines, text)
	}
	if m.tools == nil {
		lines = append(lines, cMuted.Render("    loading the catalogue…"))
	}
	m.rowClicks(first, min(visible, len(list)-first), 4)
	title := fmt.Sprintf("Toolchains: %d match, %d picked", len(list), len(m.picked))
	return box(title, w, h, lines)
}

func (m *model) viewActivity(w, h int) []string {
	if len(m.jobs) == 0 {
		return box("Activity", w, h, []string{cMuted.Render("What you start from here shows its output on this page.")})
	}
	listH := min(len(m.jobs), 5) + 2
	first := m.window(len(m.jobs), listH-2)
	var list []string
	for i := first; i < len(m.jobs) && i < first+listH-2; i++ {
		j := m.jobs[i]
		state := cAccent.Render("◐ running ")
		if j.done && j.err != nil {
			state = cBad.Render("✗ failed  ")
		} else if j.done {
			state = cGood.Render("✓ done    ")
		}
		title := j.title
		if i == m.cursor[pageActivity] {
			title = cSel.Render(title)
		}
		list = append(list, state+title)
	}
	m.rowClicks(first, len(list), 2)
	j := m.jobs[max(0, min(m.cursor[pageActivity], len(m.jobs)-1))]
	out := j.lines
	if j.done && j.err != nil {
		out = append(append([]string{}, out...), cBad.Render(j.err.Error()))
	}
	if n := h - listH - 2; len(out) > n && n >= 0 {
		out = out[len(out)-n:]
	}
	return append(box("Activity", w, listH, list), box("Output", w, h-listH, out)...)
}

func (m *model) viewForm(w, h int) []string {
	f := m.form
	lines := []string{""}
	for i := range f.fields {
		fl := &f.fields[i]
		val := fl.value
		switch fl.kind {
		case fieldChoice:
			val = "‹ " + val + " ›"
		case fieldToggle:
			if val == "yes" {
				val = "[x]"
			} else {
				val = "[ ]"
			}
		}
		label := fit(fl.label, 10)
		if i == f.cursor {
			label = cSel.Render(label)
			if fl.kind == fieldText {
				val += "█"
			}
		}
		y := 2 + len(lines)
		m.click(sideW, m.w, y, func() tea.Cmd {
			f.cursor = i
			f.fields[i].change(1)
			return nil
		})
		lines = append(lines, "  "+label+"  "+fit(val, max(24, w/2-14))+" "+cMuted.Render(fl.hint), "")
	}
	create := "[ Create ]"
	if f.cursor == len(f.fields) {
		create = cSel.Render(create)
	}
	m.click(sideW, m.w, 2+len(lines), func() tea.Cmd { return m.submit() })
	lines = append(lines, "  "+create, "", "  "+cBad.Render(f.err))
	return box(f.title, w, h, lines)
}
