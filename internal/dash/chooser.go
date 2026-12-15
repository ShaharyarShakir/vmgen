package dash

// The chooser is a search where one line is picked: the project folder of a new machine, or the folder of a
// project that an editor opens.

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/sahilm/fuzzy"

	"vmgen/internal/envs"
	"vmgen/internal/folders"
)

type projectsMsg struct {
	c    *chooser
	list []string
}

type chooser struct {
	title, note    string
	items          []string // the first one is where the cursor starts
	query          string
	typed          bool // a query that matches nothing is taken as written
	loading        bool
	cursor, scroll int
	done           func(string) tea.Cmd
}

func (c *chooser) shown() []string {
	if strings.TrimSpace(c.query) == "" {
		return c.items
	}
	var out []string
	for _, match := range fuzzy.Find(strings.TrimSpace(c.query), c.items) {
		out = append(out, match.Str)
	}
	return out
}

func (c *chooser) move(d int) { c.cursor = max(0, min(c.cursor+d, len(c.shown())-1)) }

func (c *chooser) choose(i int) tea.Cmd {
	if list := c.shown(); i >= 0 && i < len(list) {
		return c.done(list[i])
	}
	if c.typed && strings.TrimSpace(c.query) != "" {
		return c.done(strings.TrimSpace(c.query))
	}
	return nil
}

func (m *model) chooserKey(k tea.KeyMsg) tea.Cmd {
	c := m.chooser
	switch k.Type {
	case tea.KeyEsc:
		m.chooser = nil
	case tea.KeyEnter:
		if len(c.shown()) == 0 && !(c.typed && c.query != "") {
			return nil // nothing to take yet
		}
		m.chooser = nil
		return c.choose(c.cursor)
	case tea.KeyUp:
		c.move(-1)
	case tea.KeyDown, tea.KeyTab:
		c.move(1)
	case tea.KeyPgUp:
		c.move(-10)
	case tea.KeyPgDown:
		c.move(10)
	case tea.KeyBackspace:
		if r := []rune(c.query); len(r) > 0 {
			c.query = string(r[:len(r)-1])
		}
		c.cursor = 0
	case tea.KeyCtrlU:
		c.query, c.cursor = "", 0
	case tea.KeyRunes, tea.KeySpace:
		c.query += clean(string(k.Runes))
		c.cursor = 0
	}
	return nil
}

// viewChooser draws the chooser; top is the screen line of the box.
func (m *model) viewChooser(w, h, top int) []string {
	c := m.chooser
	note := c.note
	if c.loading {
		note = "looking for your projects…"
	}
	lines := []string{cAccent.Render("search: ") + c.query + "█", cMuted.Render(note), ""}
	list := c.shown()
	c.move(0)
	visible := max(1, h-2-len(lines))
	c.scroll = window(c.cursor, c.scroll, len(list), visible)
	for i := c.scroll; i < len(list) && i < c.scroll+visible; i++ {
		text := "  " + clean(list[i])
		if i == c.cursor {
			text = cSel.Render(fit(text, w-4))
		}
		idx := i
		m.click(sideW, m.w, top+1+len(lines), func() tea.Cmd {
			m.chooser = nil
			return c.choose(idx)
		})
		lines = append(lines, text)
	}
	if len(list) == 0 && !c.loading {
		text := "    nothing matches"
		if c.typed && c.query != "" {
			text = "    nothing matches: enter takes it as written"
		}
		lines = append(lines, cMuted.Render(text))
	}
	return box(c.title, w, h, lines)
}

// openProjects searches the project folders for the new machine; query is what was already typed. The folder
// in the form stays on top, so enter keeps it.
func (m *model) openProjects(query string) tea.Cmd {
	f := m.form
	c := &chooser{title: "Project folder", note: "type letters or a whole path; folders that have a machine are not listed", query: query, typed: true,
		loading: true, done: func(v string) tea.Cmd {
			f.fields[0].value, f.err = v, ""
			f.cursor = 1
			return nil
		}}
	if v := f.fields[0].value; v != "" {
		c.items = []string{v}
	}
	m.chooser = c
	taken := map[string]bool{}
	for _, r := range m.snap.envs {
		taken[r.env.Folder] = true
	}
	return func() tea.Msg {
		home, err := os.UserHomeDir()
		if err != nil {
			return projectsMsg{c: c}
		}
		list := folders.Projects(home, func(f string) bool { return envs.Usable(f) && !taken[f] })
		for i := range list {
			list[i] = folders.Tilde(home, list[i])
		}
		return projectsMsg{c, list}
	}
}

func (m *model) gotProjects(msg projectsMsg) {
	c := msg.c
	c.loading = false
	if len(c.items) > 0 {
		c.items = folders.First(c.items[0], msg.list)
	} else {
		c.items = msg.list
	}
}

// openEditor opens the project in an editor, asking which folder of it when it has any.
func (m *model) openEditor(r row, command, editor string) tea.Cmd {
	name, root := r.env.Name, r.env.Folder
	wd, _ := os.Getwd()
	choices := folders.Choices(root, wd)
	if choices == nil {
		return m.start(name, command, name)
	}
	m.chooser = &chooser{title: "Open " + name + " in " + editor, note: ". is the whole project", items: choices,
		done: func(v string) tea.Cmd {
			folder, ok := folders.Resolve(root, "", v)
			if !ok {
				m.status = v + " is not a folder in " + root
				return nil
			}
			return m.start(name, command, name, folder)
		}}
	return nil
}
