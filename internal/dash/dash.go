package dash

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"vmgen/internal/registry"
)

// Pages, in sidebar order.
const (
	pageOverview = iota
	pageEnvs
	pageSpaces
	pageVMs
	pageMVMs
	pageTools
	pageActivity
)

var pageNames = []string{"Overview", "Environments", "Spaces", "VMs", "MicroVMs", "Toolchains", "Activity"}

type job struct {
	title string
	lines []string
	done  bool
	err   error
	ch    chan tea.Msg
}

type (
	tickMsg      time.Time
	snapMsg      snapshot
	catalogueMsg [][2]string
	lineMsg      struct {
		j    *job
		text string
	}
	endMsg struct {
		j   *job
		err error
	}
	execMsg    struct{ err error }
	storageMsg []usage
)

// button is an action offered for the current page: a key, and a clickable label in the footer.
type button struct{ key, label string }

type hit struct {
	x0, x1, y int
	do        func() tea.Cmd
}

type model struct {
	base, exe string
	w, h      int
	page      int
	cursor    [7]int
	scroll    [7]int
	snap      snapshot
	loading   bool
	tools     [][2]string
	filter    string
	typing    bool // typing in the toolchain search
	picked    map[string]bool

	storage   []usage
	cur, prev sample
	cpu, mem  []float64

	jobs    []*job
	form    *form
	confirm *confirm
	status  string
	hits    []hit
}

type confirm struct {
	question string
	yes      func() tea.Cmd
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
	return &model{base: base, exe: exe, w: 100, h: 30, picked: map[string]bool{}}
}

func (m *model) Init() tea.Cmd {
	m.cur = readSample(m.base)
	m.loading = true
	base := m.base
	return tea.Batch(tick(), m.refresh(), func() tea.Msg { return storageMsg(storage(base)) }, func() tea.Msg { return catalogueMsg(catalogue(m.base)) })
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) refresh() tea.Cmd {
	base := m.base
	return func() tea.Msg { return snapMsg(collect(base)) }
}

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// clean makes command output safe to draw: no escape sequences, and only the last frame of a progress line.
func clean(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	if i := strings.LastIndex(strings.TrimRight(s, "\r"), "\r"); i >= 0 {
		s = s[i+1:]
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
}

// start runs "vmgen args..." and streams its output into the Activity page.
func (m *model) start(args ...string) tea.Cmd {
	j := &job{title: "vmgen " + strings.Join(args, " "), ch: make(chan tea.Msg, 64)}
	m.jobs = append(m.jobs, j)
	m.page = pageActivity
	m.cursor[pageActivity] = len(m.jobs) - 1
	cmd := exec.Command(m.exe, args...)
	cmd.Env = append(os.Environ(), "VMGEN_PLAIN=1")
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		j.done, j.err = true, err
		return nil
	}
	read := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			j.ch <- lineMsg{j, clean(sc.Text())}
		}
		_, _ = io.Copy(io.Discard, r) // a line too long for the scanner must not block the command
		close(read)
	}()
	go func() {
		err := cmd.Wait()
		w.Close()
		<-read
		j.ch <- endMsg{j, err}
	}()
	return wait(j)
}

func wait(j *job) tea.Cmd { return func() tea.Msg { return <-j.ch } }

// attach hands the terminal to an interactive command (a shell) and comes back afterwards.
func (m *model) attach(args ...string) tea.Cmd {
	return tea.ExecProcess(exec.Command(m.exe, args...), func(err error) tea.Msg { return execMsg{err} })
}

func (m *model) rows() []row {
	switch m.page {
	case pageEnvs:
		return m.snap.envs
	case pageSpaces:
		return m.snap.spaces
	case pageVMs:
		return m.snap.vms
	case pageMVMs:
		return m.snap.mvms
	}
	return nil
}

// toolRows is the catalogue narrowed by the search, installed tools first.
func (m *model) toolRows() [][2]string {
	q := strings.ToLower(m.filter)
	var out [][2]string
	for _, t := range m.tools {
		if q == "" || strings.Contains(t[0], q) || strings.Contains(strings.ToLower(t[1]), q) {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := m.snap.installed[out[i][0]] != "", m.snap.installed[out[j][0]] != ""
		if a != b {
			return a
		}
		if q != "" {
			return strings.HasPrefix(out[i][0], q) && !strings.HasPrefix(out[j][0], q)
		}
		return false
	})
	return out
}

func (m *model) count() int {
	switch m.page {
	case pageTools:
		return len(m.toolRows())
	case pageActivity:
		return len(m.jobs)
	}
	return len(m.rows())
}

func (m *model) selected() (row, bool) {
	rows := m.rows()
	if i := m.cursor[m.page]; i >= 0 && i < len(rows) {
		return rows[i], true
	}
	return row{}, false
}

func (m *model) move(d int) {
	m.cursor[m.page] = max(0, min(m.cursor[m.page]+d, m.count()-1))
}

func (m *model) buttons() []button {
	switch m.page {
	case pageEnvs:
		return []button{{"enter", "shell"}, {"c", "new"}, {"d", "delete"}}
	case pageSpaces:
		return []button{{"enter", "shell"}, {"c", "new"}, {"s", "start/stop"}, {"e", "editor url"}, {"d", "delete"}}
	case pageVMs:
		return []button{{"enter", "ssh"}, {"c", "new"}, {"s", "start/stop"}, {"i", "info"}, {"d", "delete"}}
	case pageMVMs:
		return []button{{"enter", "ssh"}, {"c", "new"}, {"s", "start/stop"}, {"l", "console log"}, {"d", "delete"}}
	case pageTools:
		return []button{{"/", "search"}, {"space", "pick"}, {"enter", "install"}, {"n", "new space with picked"}, {"x", "remove"}}
	}
	return []button{{"c", "new space"}, {"r", "refresh"}}
}

// act does what a key or footer button means on the current page.
func (m *model) act(key string) tea.Cmd {
	r, ok := m.selected()
	switch key {
	case "r":
		m.loading = true
		return m.refresh()
	case "c", "n":
		switch m.page {
		case pageEnvs:
			m.form = newEnvForm(m.base)
		case pageVMs:
			return m.attach("create")
		case pageMVMs:
			m.form = newMVMForm()
		default:
			m.form = newSpaceForm(m.pickedList())
		}
		return nil
	}
	if m.page == pageTools {
		return m.toolAct(key)
	}
	if !ok {
		return nil
	}
	var pre []string
	switch m.page {
	case pageEnvs:
		pre = []string{"env"}
	case pageSpaces:
		pre = []string{"space"}
	case pageMVMs:
		pre = []string{"mvm"}
	case pageVMs:
	default:
		return nil
	}
	args := func(verb string, extra ...string) []string {
		return append(append(append([]string{}, pre...), verb, r.name), extra...)
	}
	switch key {
	case "enter":
		verb := "ssh"
		if m.page == pageSpaces || m.page == pageEnvs {
			verb = "shell"
		}
		return m.attach(args(verb)...)
	case "s":
		if m.page == pageEnvs {
			return nil // it runs only while its shell is open
		}
		if r.running {
			return m.start(args("stop")...)
		}
		return m.start(args("start")...)
	case "d":
		m.confirm = &confirm{"Delete " + r.name + " and its data?", func() tea.Cmd { return m.start(args("rm", "-y")...) }}
	case "e":
		if m.page == pageSpaces {
			return m.start(args("url")...)
		}
	case "i":
		if m.page == pageVMs {
			return m.start(args("info")...)
		}
	case "l":
		if m.page == pageMVMs {
			return m.start("mvm", "console", r.name)
		}
	}
	return nil
}

func (m *model) pickedList() []string {
	var list []string
	for t := range m.picked {
		list = append(list, t)
	}
	sort.Strings(list)
	return list
}

func (m *model) toolAct(key string) tea.Cmd {
	list := m.toolRows()
	i := m.cursor[pageTools]
	if i < 0 || i >= len(list) {
		return nil
	}
	name := list[i][0]
	switch key {
	case "/":
		m.typing = true
	case " ", "space":
		if m.picked[name] {
			delete(m.picked, name)
		} else {
			m.picked[name] = true
		}
	case "enter":
		names := m.pickedList()
		if len(names) == 0 {
			names = []string{name}
		}
		return m.start(append([]string{"tools", "add"}, names...)...)
	case "x":
		if m.snap.installed[name] != "" {
			m.confirm = &confirm{"Remove " + name + " from the shared store?", func() tea.Cmd { return m.start("tools", "rm", name) }}
		}
	}
	return nil
}

func (m *model) goTo(page int) tea.Cmd {
	m.page, m.typing = page, false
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
		if !m.loading && time.Time(msg).Second()%5 == 0 {
			m.loading = true
			cmds = append(cmds, m.refresh())
		}
		return m, tea.Batch(cmds...)
	case snapMsg:
		m.snap, m.loading = snapshot(msg), false
		for p := pageEnvs; p <= pageMVMs; p++ {
			n := len([][]row{m.snap.envs, m.snap.spaces, m.snap.vms, m.snap.mvms}[p-pageEnvs])
			m.cursor[p] = max(0, min(m.cursor[p], n-1))
		}
	case catalogueMsg:
		m.tools = msg
	case storageMsg:
		m.storage = msg
	case lineMsg:
		msg.j.lines = append(msg.j.lines, msg.text)
		if len(msg.j.lines) > 2000 {
			msg.j.lines = msg.j.lines[len(msg.j.lines)-2000:]
		}
		return m, wait(msg.j)
	case endMsg:
		msg.j.done, msg.j.err = true, msg.err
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

func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.move(-3)
	case tea.MouseButtonWheelDown:
		m.move(3)
	case tea.MouseButtonLeft:
		for _, h := range m.hits {
			if msg.Y == h.y && msg.X >= h.x0 && msg.X < h.x1 {
				return h.do()
			}
		}
	}
	return nil
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	s := k.String()
	if s == "ctrl+c" {
		return tea.Quit
	}
	if m.confirm != nil {
		c := m.confirm
		m.confirm = nil
		if s == "y" || s == "Y" {
			return c.yes()
		}
		return nil
	}
	if m.form != nil {
		return m.formKey(k)
	}
	if m.typing {
		switch k.Type {
		case tea.KeyEsc:
			m.typing, m.filter = false, ""
		case tea.KeyEnter:
			m.typing = false
		case tea.KeyBackspace:
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		case tea.KeyRunes:
			m.filter += string(k.Runes)
		case tea.KeyUp:
			m.move(-1)
		case tea.KeyDown:
			m.move(1)
		}
		m.move(0)
		return nil
	}
	switch s {
	case "q":
		return tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-10)
	case "pgdown":
		m.move(10)
	case "tab", "right":
		return m.goTo((m.page + 1) % len(pageNames))
	case "shift+tab", "left":
		return m.goTo((m.page + len(pageNames) - 1) % len(pageNames))
	case "1", "2", "3", "4", "5", "6", "7":
		return m.goTo(int(s[0] - '1'))
	case "esc":
		m.filter, m.status = "", ""
	default:
		return m.act(s)
	}
	return nil
}

func push(h []float64, v float64) []float64 {
	h = append(h, max(0, min(v, 1)))
	if len(h) > 240 {
		h = h[len(h)-240:]
	}
	return h
}
