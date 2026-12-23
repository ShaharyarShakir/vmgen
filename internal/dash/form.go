package dash

// The new-machine form. What goes into the machine is picked with the same search as for an existing one.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vmgen/internal/catalog"
	"vmgen/internal/envs"
)

const (
	fieldText = iota
	fieldChoice
	fieldAdd    // opens the search
	fieldFolder // typed, or searched among the project folders
)

type field struct {
	label, value, hint string
	kind               int
	choices            []string
}

type form struct {
	fields []field
	picks  []catalog.Item
	cursor int // len(fields) is the Create button
	err    string
}

func (f *form) get(label string) string {
	for _, fl := range f.fields {
		if fl.label == label {
			return strings.TrimSpace(fl.value)
		}
	}
	return ""
}

func newEnvForm() *form {
	return &form{fields: []field{
		{label: "Folder", value: startFolder(), kind: fieldFolder, hint: "enter or type to search your projects"},
		{label: "Name", hint: "empty: from the folder's name"},
		{label: "With", kind: fieldAdd, hint: "enter to search: tauri, rust, postgres…"},
		{label: "RAM", value: "2048", kind: fieldChoice, choices: []string{"1024", "2048", "4096", "8192"}, hint: "MiB at most"},
	}}
}

// startFolder is the folder the dashboard was opened in, as "vmgen new ." would use it,
// unless that is the home folder or /, which vmgen refuses.
func startFolder() string {
	wd, err := os.Getwd()
	if err != nil || wd == "/" || wd == homeDir() {
		return ""
	}
	return tilde(wd)
}

// args is the command the form stands for, or what is wrong with it.
func (f *form) args() (name string, args []string, wrong string) {
	name, folder := f.get("Name"), f.get("Folder")
	if folder == "" || strings.HasPrefix(folder, "-") {
		return "", nil, "give a project folder"
	}
	if strings.HasPrefix(folder, "~/") {
		folder = filepath.Join(homeDir(), folder[2:])
	}
	if !filepath.IsAbs(folder) {
		return "", nil, "give the folder as a full path or ~/..."
	}
	if name == "" {
		if name = envs.NameFor(envs.ProjectRoot(folder)); name == "" {
			return "", nil, "cannot make a name from that folder; type one"
		}
	}
	if !envs.ValidName(name) {
		return "", nil, "name: small letters, digits and -, starting with a letter"
	}
	args = []string{"new", name, folder}
	if ram := f.get("RAM"); ram != "2048" { // the default leaves it to a vmgen.yaml
		args = append(args, "-m", ram)
	}
	return name, append(args, catalog.Args(f.picks)...), ""
}

func (m *model) submit() tea.Cmd {
	name, args, wrong := m.form.args()
	if wrong != "" {
		m.form.err = wrong
		return nil
	}
	m.form, m.follow = nil, name
	return m.start(name, args...)
}

// openFormPicker searches for what the new machine gets.
func (m *model) openFormPicker() tea.Cmd {
	f := m.form
	m.picker = &picker{title: "What goes into the new machine", verb: "go into the new machine", fixed: catalog.Ready(),
		search: true, picks: slices.Clone(f.picks),
		done: func(items []catalog.Item) tea.Cmd {
			f.picks = items
			f.cursor++
			return nil
		}}
	return m.load()
}

func (m *model) formKey(k tea.KeyMsg) tea.Cmd {
	f := m.form
	n := len(f.fields)
	switch k.String() {
	case "esc":
		m.form = nil
		return nil
	case "up", "shift+tab":
		f.cursor = (f.cursor + n) % (n + 1)
		return nil
	case "down", "tab":
		f.cursor = (f.cursor + 1) % (n + 1)
		return nil
	case "enter":
		switch {
		case f.cursor == n:
			return m.submit()
		case f.fields[f.cursor].kind == fieldAdd:
			return m.openFormPicker()
		case f.fields[f.cursor].kind == fieldFolder:
			return m.openProjects("")
		}
		f.cursor++
		return nil
	}
	if f.cursor >= n {
		return nil
	}
	fl := &f.fields[f.cursor]
	switch fl.kind {
	case fieldFolder:
		switch {
		case k.String() == "right":
			return m.openProjects("")
		case k.Type == tea.KeyBackspace || k.Type == tea.KeyCtrlU:
			fl.value = ""
		case k.Type == tea.KeyRunes:
			return m.openProjects(clean(string(k.Runes)))
		}
		f.err = ""
		return nil
	case fieldChoice:
		switch k.String() {
		case "left":
			fl.change(-1)
		case "right", " ":
			fl.change(1)
		}
		return nil
	case fieldAdd:
		if k.String() == " " || k.String() == "right" {
			return m.openFormPicker()
		}
		if k.Type == tea.KeyBackspace || k.Type == tea.KeyCtrlU {
			f.picks = nil
		}
		return nil
	}
	switch k.Type {
	case tea.KeyBackspace:
		if r := []rune(fl.value); len(r) > 0 {
			fl.value = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		fl.value = ""
	case tea.KeyRunes, tea.KeySpace:
		fl.value += clean(string(k.Runes))
	}
	f.err = ""
	return nil
}

// change turns a choice by d steps.
func (fl *field) change(d int) {
	if i := slices.Index(fl.choices, fl.value); i >= 0 {
		fl.value = fl.choices[(i+d+len(fl.choices))%len(fl.choices)]
	}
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
		case fieldAdd:
			var names []string
			for _, p := range f.picks {
				names = append(names, p.Name)
			}
			val = strings.Join(names, ", ")
			if val == "" {
				val = "nothing yet"
			}
		}
		label := fit(fl.label, 8)
		if i == f.cursor {
			label = cSel.Render(label)
			if fl.kind == fieldText || fl.kind == fieldFolder {
				val += "█"
			}
		}
		idx := i
		m.click(sideW, m.w, 2+len(lines), func() tea.Cmd { f.cursor = idx; return nil })
		lines = append(lines, "  "+label+"  "+val, "            "+cMuted.Render(fl.hint))
	}
	create := "[ Create ]"
	if f.cursor == len(f.fields) {
		create = cSel.Render(create)
	}
	m.click(sideW, m.w, 3+len(lines), func() tea.Cmd { return m.submit() })
	lines = append(lines, "", "  "+create, "  "+cBad.Render(f.err))
	return box("New machine", w, h, lines)
}
