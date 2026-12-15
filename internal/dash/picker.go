package dash

// The picker is the one search: presets, services, tools and Debian packages together. It collects ticks,
// shows what will happen, and hands them on. It is made fresh each time, so nothing of an earlier search is
// left in it.

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vmgen/internal/catalog"
	"vmgen/internal/envs"
)

type (
	toolsMsg struct {
		items []catalog.Item
		err   error
	}
	packagesMsg struct {
		items []catalog.Item
		err   error
	}
)

type picker struct {
	title, verb string // verb is on the confirm screen: "add to x", "remove from x"
	fixed       []catalog.Item
	search      bool // look through everything; otherwise only narrow fixed
	note        string
	have        map[string]bool

	query  string
	fresh  bool // the next letter starts a new search (after a tick)
	picks  []catalog.Item
	cursor int
	scroll int
	asking bool // the ticked things are shown, waiting for enter

	done func([]catalog.Item) tea.Cmd
}

const maxShown = 200

// load fetches what the search looks through, the first time it is needed.
func (m *model) load() tea.Cmd {
	if m.asked {
		return nil
	}
	m.asked, m.loadErr = true, ""
	base := m.base
	return tea.Batch(
		func() tea.Msg { items, err := catalog.Tools(base); return toolsMsg{items, err} },
		func() tea.Msg { items, err := catalog.Packages(base); return packagesMsg{items, err} })
}

func (m *model) noteLoad(err error) {
	if err != nil {
		m.loadErr = err.Error()
		m.asked = false // try again at the next search
	}
}

// openAdd searches for things to add to a machine.
func (m *model) openAdd(r row) tea.Cmd {
	name := r.env.Name
	have := map[string]bool{}
	for _, v := range r.env.Sets {
		have[catalog.Preset+":"+v], have[catalog.Tool+":"+v] = true, true
	}
	for _, v := range r.env.Services {
		have[catalog.Service+":"+v] = true
	}
	for _, v := range r.env.Packages {
		have[catalog.Package+":"+v] = true
	}
	m.picker = &picker{title: "Add to " + name, verb: "go into " + name, fixed: catalog.Ready(), search: true, have: have,
		done: func(items []catalog.Item) tea.Cmd {
			return m.start(name, append([]string{"set", name}, catalog.Args(items)...)...)
		}}
	return m.load()
}

// openRemove lists what "vmgen set --without" can take out of a machine.
func (m *model) openRemove(r row) tea.Cmd {
	name := r.env.Name
	var items []catalog.Item
	for _, v := range r.env.Services {
		items = append(items, catalog.Item{Kind: catalog.Service, Name: v, About: envs.Services[v].About})
	}
	for _, v := range r.env.Sets {
		kind, about := catalog.Tool, ""
		if s, ok := envs.Sets[v]; ok {
			kind, about = catalog.Preset, s.About
		}
		items = append(items, catalog.Item{Kind: kind, Name: v, About: about})
	}
	if len(items) == 0 {
		m.status = name + " has nothing that can be removed"
		return nil
	}
	m.picker = &picker{title: "Remove from " + name, verb: "be removed from " + name, fixed: items,
		note: "Debian packages stay installed.",
		done: func(picks []catalog.Item) tea.Cmd {
			var names []string
			for _, i := range picks {
				names = append(names, i.Name)
			}
			return m.start(name, "set", name, "--without", strings.Join(names, ","))
		}}
	return nil
}

// openStoreRemove lists the tools in the shared store.
func (m *model) openStoreRemove() tea.Cmd {
	var names []string
	for n := range m.snap.installed {
		names = append(names, n)
	}
	var items []catalog.Item
	for _, n := range unique(names) {
		items = append(items, catalog.Item{Kind: catalog.Tool, Name: n, About: m.snap.installed[n]})
	}
	if len(items) == 0 {
		m.status = "the shared store is empty"
		return nil
	}
	m.picker = &picker{title: "Remove from the shared tool store", verb: "be removed from the store", fixed: items,
		note: "A machine that uses one gets it again when it changes.",
		done: func(picks []catalog.Item) tea.Cmd {
			args := []string{"tools", "rm"}
			for _, i := range picks {
				args = append(args, i.Name)
			}
			return m.start("store", args...)
		}}
	return nil
}

// shown is the list under the search line.
func (m *model) shown() []catalog.Item {
	p := m.picker
	if strings.TrimSpace(p.query) == "" {
		return p.fixed
	}
	all := p.fixed
	if p.search {
		all = slices.Concat(p.fixed, m.tools, m.packages)
	}
	return catalog.Find(all, p.query, maxShown)
}

func (p *picker) picked(i catalog.Item) int {
	return slices.IndexFunc(p.picks, func(x catalog.Item) bool { return x.Kind == i.Kind && x.Name == i.Name })
}

func (p *picker) move(d int) { p.cursor = max(0, p.cursor+d) }

func (p *picker) buttons() []button {
	if p.asking {
		return []button{{"enter", "confirm"}, {"esc", "back"}}
	}
	return []button{{"type", "to search"}, {"↑↓", "move"}, {"space", "tick"}, {"enter", "continue"}, {"esc", "close"}}
}

// toggle ticks or unticks the item under the cursor.
func (m *model) toggle() {
	p, list := m.picker, m.shown()
	if p.cursor < 0 || p.cursor >= len(list) {
		return
	}
	if i := p.picked(list[p.cursor]); i >= 0 {
		p.picks = slices.Delete(p.picks, i, i+1)
	} else {
		p.picks = append(p.picks, list[p.cursor])
	}
	p.fresh = p.query != ""
}

func (m *model) pickerKey(k tea.KeyMsg) tea.Cmd {
	p := m.picker
	if p.asking {
		switch k.String() {
		case "enter", "y":
			m.picker = nil
			return p.done(p.picks)
		case "esc", "n", "backspace":
			p.asking = false
		}
		return nil
	}
	switch k.Type {
	case tea.KeyEsc:
		if p.query == "" {
			m.picker = nil
			return nil
		}
		p.query, p.cursor, p.fresh = "", 0, false
	case tea.KeyUp:
		p.move(-1)
	case tea.KeyDown:
		p.move(1)
	case tea.KeyPgUp:
		p.move(-10)
	case tea.KeyPgDown:
		p.move(10)
	case tea.KeySpace:
		m.toggle()
	case tea.KeyTab:
		m.toggle()
		p.move(1)
	case tea.KeyEnter:
		if len(p.picks) == 0 {
			m.toggle()
		}
		p.asking = len(p.picks) > 0
	case tea.KeyBackspace:
		if p.fresh {
			p.query, p.fresh = "", false
		} else if r := []rune(p.query); len(r) > 0 {
			p.query = string(r[:len(r)-1])
		}
		p.cursor = 0
	case tea.KeyCtrlU:
		p.query, p.cursor, p.fresh = "", 0, false
	case tea.KeyRunes:
		if k.String() == " " {
			m.toggle()
			break
		}
		if p.fresh {
			p.query, p.fresh = "", false
		}
		p.query += clean(string(k.Runes))
		p.cursor = 0
	}
	p.cursor = max(0, min(p.cursor, len(m.shown())-1))
	return nil
}

// viewPicker draws the picker; top is the screen line of the box.
func (m *model) viewPicker(w, h, top int) []string {
	p := m.picker
	if p.asking {
		lines := []string{"", "  These will " + cTitle.Render(p.verb) + ":", ""}
		for i, item := range p.picks {
			if room := h - 9; i == room && len(p.picks) > room+1 {
				lines = append(lines, fmt.Sprintf("    and %d more", len(p.picks)-i))
				break
			}
			lines = append(lines, "    "+fit(item.Name, 28)+cMuted.Render(item.Kind))
		}
		if p.note != "" {
			lines = append(lines, "", "  "+cMuted.Render(p.note))
		}
		lines = append(lines, "", "  "+cSel.Render(" enter ")+" confirm    "+cSel.Render(" esc ")+" back")
		return box(p.title, w, h, lines)
	}
	list := m.shown()
	p.cursor = max(0, min(p.cursor, len(list)-1))

	lines := []string{cAccent.Render("search: ") + p.query + "█"}
	var names []string
	for _, i := range p.picks {
		names = append(names, i.Name)
	}
	if len(names) > 0 {
		lines = append(lines, cGood.Render(fmt.Sprintf("ticked %d: ", len(names)))+strings.Join(names, ", "))
	}
	switch {
	case !p.search:
	case m.loadErr != "":
		lines = append(lines, cBad.Render(m.loadErr))
	case m.tools == nil || m.packages == nil:
		lines = append(lines, cMuted.Render("loading the tool and Debian package lists…"))
	case p.query == "":
		lines = append(lines, cMuted.Render(fmt.Sprintf("ready-made below; typing also searches %d tools, %d Debian packages",
			len(m.tools), len(m.packages))))
	}
	lines = append(lines, "")

	visible := max(1, h-2-len(lines))
	p.scroll = window(p.cursor, p.scroll, len(list), visible)
	for i := p.scroll; i < len(list) && i < p.scroll+visible; i++ {
		item := list[i]
		mark := "[ ] "
		if p.picked(item) >= 0 {
			mark = "[x] "
		}
		about := item.About
		if p.have[item.Kind+":"+item.Name] {
			about = "✓ added · " + about
		}
		text := mark + fit(item.Name, 24) + " " + fit(item.Kind, 8) + " "
		if i == p.cursor {
			text = cSel.Render(fit(text+about, w-4))
		} else {
			text += cMuted.Render(about)
		}
		idx := i
		m.click(sideW, m.w, top+1+len(lines), func() tea.Cmd { p.cursor = idx; m.toggle(); return nil })
		lines = append(lines, text)
	}
	if len(list) == 0 {
		lines = append(lines, cMuted.Render("    nothing matches"))
	}
	return box(p.title, w, h, lines)
}
