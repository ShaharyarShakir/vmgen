// Package dash is vmgen's full-screen terminal dashboard. It reads state from the same files the commands
// use and changes it only by running the vmgen binary, so both always behave the same.
package dash

// The screen is built around the machines: the list on the left, and the selected one on the right with a
// tab per subject (tabs.go). Things are added and removed through one search (picker.go).

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"vmgen/internal/catalog"
	"vmgen/internal/envs"
	"vmgen/internal/registry"
)

type (
	tickMsg    time.Time
	snapMsg    snapshot
	execMsg    struct{ err error }
	storageMsg []usage
)

// button is an action offered now: a key, and a clickable label in the footer.
type button struct{ key, label string }

type hit struct {
	x0, x1, y int
	do        func() tea.Cmd
}

type confirm struct {
	question string
	yes      func() tea.Cmd
}

type model struct {
	base, exe string
	w, h      int

	sel, sideScroll int // left list: the machines, then "new machine", then "this computer"
	tab, scroll     int // the right side's tab, and how far its text is scrolled

	snap    snapshot
	loading bool
	follow  string // a machine being made: select it once it is in the list

	storage   []usage
	cur, prev sample
	cpu, mem  []float64

	// what the search looks through, loaded when first needed
	tools, packages []catalog.Item
	asked           bool
	loadErr         string

	picker  *picker
	chooser *chooser
	form    *form
	confirm *confirm
	help    bool

	jobs    []*job
	jobOpen bool // the output of the last job fills the right side

	status string
	hits   []hit
}

// Run opens the dashboard and returns when the user quits.
func Run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m := newModel(registry.Base(), exe)
	_, err = tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

func newModel(base, exe string) *model {
	return &model{base: base, exe: exe, w: 100, h: 30}
}

func (m *model) Init() tea.Cmd {
	m.cur = readSample(m.base)
	m.loading = true
	base := m.base
	return tea.Batch(tick(), m.refresh(), func() tea.Msg { return storageMsg(storage(base)) })
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) refresh() tea.Cmd {
	base := m.base
	return func() tea.Msg { return snapMsg(collect(base)) }
}

// The left list has two rows after the machines.
func (m *model) newRow() int  { return len(m.snap.envs) }
func (m *model) hostRow() int { return len(m.snap.envs) + 1 }

// selected is the machine the left list is on.
func (m *model) selected() (row, bool) {
	if m.sel >= 0 && m.sel < len(m.snap.envs) {
		return m.snap.envs[m.sel], true
	}
	return row{}, false
}

func (m *model) selectRow(i int) {
	i = max(0, min(i, m.hostRow()))
	if i != m.sel {
		m.sel, m.scroll, m.status = i, 0, ""
	}
}

// attach hands the terminal to an interactive command (a shell) and comes back afterwards.
func (m *model) attach(args ...string) tea.Cmd {
	return tea.ExecProcess(exec.Command(m.exe, args...), func(err error) tea.Msg { return execMsg{err} })
}

func (m *model) buttons() []button {
	switch {
	case m.chooser != nil:
		return []button{{"type", "to search"}, {"↑↓", "move"}, {"enter", "choose"}, {"esc", "close"}}
	case m.picker != nil:
		return m.picker.buttons()
	case m.form != nil:
		return []button{{"↑↓", "move"}, {"←→", "change"}, {"enter", "next / create"}, {"esc", "cancel"}}
	case m.jobOpen:
		return []button{{"↑↓", "scroll"}, {"esc", "close"}}
	}
	var out []button
	if r, ok := m.selected(); ok {
		start := button{"s", "start"}
		if r.running && r.state == "running" {
			start.label = "stop"
		}
		out = []button{{"a", "add"}, {"x", "remove"}, {"enter", "shell"}, start, {"o", "VS Code"}, {"z", "Zed"},
			{"p", "snapshot"}, {"d", "delete"}}
		if r.changed {
			out = append([]button{{"u", "update"}}, out...)
		}
	} else if m.sel == m.hostRow() {
		out = []button{{"x", "remove a tool"}, {"r", "refresh"}}
	} else {
		out = []button{{"enter", "new machine"}}
	}
	if len(m.jobs) > 0 {
		out = append(out, button{"e", "output"})
	}
	return append(out, button{"?", "help"}, button{"q", "quit"})
}

// act does what a key or a footer button means on the main screen.
func (m *model) act(key string) tea.Cmd {
	r, onMachine := m.selected()
	switch key {
	case "q":
		return tea.Quit
	case "up", "k":
		m.selectRow(m.sel - 1)
	case "down", "j":
		m.selectRow(m.sel + 1)
	case "tab", "right", "l":
		m.tab, m.scroll = (m.tab+1)%len(tabs), 0
	case "shift+tab", "left", "h":
		m.tab, m.scroll = (m.tab+len(tabs)-1)%len(tabs), 0
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if i := int(key[0] - '1'); i < len(tabs) {
			m.tab, m.scroll = i, 0
		}
	case "pgup":
		m.scroll += 10
	case "pgdown":
		m.scroll = max(0, m.scroll-10)
	case "r":
		m.loading = true
		base := m.base
		return tea.Batch(m.refresh(), func() tea.Msg { return storageMsg(storage(base)) })
	case "n":
		m.form = newEnvForm()
	case "?":
		m.help = true
	case "e":
		if len(m.jobs) > 0 {
			m.jobOpen, m.scroll = true, 0
		}
	case "esc":
		m.status = ""
		m.dismissJobs()
	case "enter":
		switch {
		case onMachine:
			return m.attach("shell", r.env.Name)
		case m.sel == m.newRow():
			m.form = newEnvForm()
		}
	case "x":
		if m.sel == m.hostRow() {
			return m.openStoreRemove()
		}
		if onMachine {
			return m.openRemove(r)
		}
	}
	if !onMachine {
		return nil
	}
	name := r.env.Name
	switch key {
	case "a", "/":
		return m.openAdd(r)
	case "s":
		if r.running && r.state == "running" {
			return m.start(name, "stop", name)
		}
		return m.start(name, "start", name)
	case "o":
		return m.openEditor(r, "code", "VS Code")
	case "z":
		return m.openEditor(r, "zed", "Zed")
	case "p":
		return m.start(name, "snap", name)
	case "u":
		if !r.changed {
			m.status = name + " is up to date with its project (no change in vmgen.yaml)"
			return nil
		}
		// it has the terminal, as it may ask something
		return m.attach("up", r.env.Folder, "--no-shell")
	case "d":
		m.confirm = &confirm{"Delete " + name + " and its disk? " + kept(r.env), func() tea.Cmd { return m.start(name, "rm", "-y", name) }}
	}
	return nil
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		m.prev, m.cur = m.cur, readSample(m.base)
		if d := m.cur.cpuTotal - m.prev.cpuTotal; d > 0 {
			m.cpu = push(m.cpu, float64(m.cur.cpuBusy-m.prev.cpuBusy)/float64(d))
		}
		if m.cur.memTotal > 0 {
			m.mem = push(m.mem, float64(m.cur.memUsed)/float64(m.cur.memTotal))
		}
		cmds := []tea.Cmd{tick()}
		if !m.loading && time.Time(msg).Second()%3 == 0 {
			m.loading = true
			cmds = append(cmds, m.refresh())
		}
		return m, tea.Batch(cmds...)
	case snapMsg:
		m.setSnapshot(snapshot(msg))
	case storageMsg:
		m.storage = msg
	case projectsMsg:
		m.gotProjects(msg)
	case toolsMsg:
		m.tools = msg.items
		m.noteLoad(msg.err)
	case packagesMsg:
		m.packages = msg.items
		m.noteLoad(msg.err)
	case lineMsg:
		msg.j.add(msg.text)
		return m, wait(msg.j)
	case endMsg:
		msg.j.done, msg.j.err = true, msg.err
		m.loading = true
		return m, m.refresh()
	case execMsg:
		m.status = ""
		if msg.err != nil {
			m.status = "last command failed: " + msg.err.Error()
		}
		return m, m.refresh()
	case tea.MouseMsg:
		return m, m.mouse(msg)
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

// setSnapshot keeps the same row selected when the list of machines changes under it.
func (m *model) setSnapshot(s snapshot) {
	old, had := m.selected()
	wasHost, wasNew := m.sel == m.hostRow(), m.sel == m.newRow()
	first := len(m.snap.envs) == 0
	m.snap, m.loading = s, false
	switch {
	case had:
		if i := slices.IndexFunc(s.envs, func(r row) bool { return r.env.Name == old.env.Name }); i >= 0 {
			m.sel = i
		} else {
			m.sel = max(0, min(m.sel, len(s.envs)-1)) // it was deleted: stay on a machine
			if len(s.envs) == 0 {
				m.sel = m.newRow()
			}
		}
	case !first && wasHost:
		m.sel = m.hostRow()
	case !first && wasNew:
		m.sel = m.newRow()
	}
	if i := slices.IndexFunc(s.envs, func(r row) bool { return r.env.Name == m.follow }); i >= 0 {
		m.sel, m.follow, m.scroll = i, "", 0
	}
	m.sel = max(0, min(m.sel, m.hostRow()))
}

func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	wheel := 0
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		wheel = -1
	case tea.MouseButtonWheelDown:
		wheel = 1
	case tea.MouseButtonLeft:
		for _, h := range m.hits {
			if msg.Y == h.y && msg.X >= h.x0 && msg.X < h.x1 {
				return h.do()
			}
		}
		return nil
	default:
		return nil
	}
	switch {
	case m.chooser != nil:
		m.chooser.move(3 * wheel)
	case m.picker != nil:
		m.picker.move(3 * wheel)
	case m.jobOpen || (tabs[m.tab].tail):
		m.scroll = max(0, m.scroll-3*wheel) // counted back from the end
	default:
		m.scroll = max(0, m.scroll+3*wheel)
	}
	return nil
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	s := k.String()
	switch {
	case s == "ctrl+c":
		return tea.Quit
	case m.confirm != nil:
		c := m.confirm
		m.confirm = nil
		if s == "y" || s == "Y" {
			return c.yes()
		}
		return nil
	case m.help:
		m.help = false
		return nil
	case m.chooser != nil:
		return m.chooserKey(k)
	case m.picker != nil:
		return m.pickerKey(k)
	case m.form != nil:
		return m.formKey(k)
	case m.jobOpen:
		switch s {
		case "esc", "e", "q":
			m.jobOpen, m.scroll = false, 0
			m.dismissJobs()
		case "up", "k":
			m.scroll++
		case "down", "j":
			m.scroll = max(0, m.scroll-1)
		case "pgup":
			m.scroll += 10
		case "pgdown":
			m.scroll = max(0, m.scroll-10)
		}
		return nil
	}
	return m.act(s)
}

// unique is the values without repeats, sorted.
func unique(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
}

func push(h []float64, v float64) []float64 {
	h = append(h, max(0, min(v, 1)))
	if len(h) > 240 {
		h = h[len(h)-240:]
	}
	return h
}

func dashed(list []string) string {
	if len(list) == 0 {
		return "-"
	}
	return strings.Join(list, " ")
}

// kept says what deleting a machine leaves.
func kept(e envs.Env) string {
	if e.Try {
		return "(the code in it goes too)"
	}
	return "(the folder stays)"
}
