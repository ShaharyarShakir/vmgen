package dash

import (
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vmgen/internal/envs"
)

const (
	fieldText = iota
	fieldChoice
	fieldToggle
)

type field struct {
	label, value, hint string
	kind               int
	choices            []string
}

type form struct {
	title  string
	fields []field
	cursor int // len(fields) is the Create button
	err    string
	args   func(f *form) ([]string, string) // command line, or what is wrong
}

func (f *form) get(label string) string {
	for _, fl := range f.fields {
		if fl.label == label {
			return strings.TrimSpace(fl.value)
		}
	}
	return ""
}

func newEnvForm(picked []string) *form {
	return &form{
		title: "New environment",
		fields: []field{
			{label: "Folder", value: startFolder(), hint: "project folder; the same path inside"},
			{label: "Name", hint: "empty: from the folder's name"},
			{label: "With", value: strings.Join(picked, ","), hint: strings.Join(envs.SetNames(), ", ") + ", or any mise tool"},
			{label: "Debian packages", hint: "extra, comma separated"},
			{label: "Ports", hint: "always forwarded; others follow by themselves"},
			{label: "RAM", value: "2048", kind: fieldChoice, choices: []string{"1024", "2048", "4096", "8192"}, hint: "MiB at most"},
		},
		args: envArgs,
	}
}

// startFolder is the folder the dashboard was opened in, as "vmgen new ." would use it,
// unless that is the home folder or /, which vmgen refuses.
func startFolder() string {
	wd, err := os.Getwd()
	if err != nil || wd == "/" || wd == homeDir() {
		return ""
	}
	if h := homeDir(); h != "" && strings.HasPrefix(wd, h+"/") {
		return "~/" + wd[len(h)+1:]
	}
	return wd
}

func envArgs(f *form) ([]string, string) {
	name, folder := strings.TrimSpace(f.get("Name")), strings.TrimSpace(f.get("Folder"))
	if folder == "" || strings.HasPrefix(folder, "-") {
		return nil, "give a project folder"
	}
	if strings.HasPrefix(folder, "~/") {
		folder = filepath.Join(homeDir(), folder[2:])
	}
	if !filepath.IsAbs(folder) {
		return nil, "give the folder as a full path or ~/..."
	}
	if name == "" {
		if name = envs.NameFor(envs.ProjectRoot(folder)); name == "" {
			return nil, "cannot make a name from that folder; type one"
		}
	}
	if !envs.ValidName(name) {
		return nil, "name: small letters, digits and -, starting with a letter"
	}
	args := []string{"new", name, folder, "-m", f.get("RAM")}
	for _, lf := range [][2]string{{"With", "--with"}, {"Debian packages", "--apt"}, {"Ports", "-p"}} {
		label, flag := lf[0], lf[1]
		if v := strings.ReplaceAll(f.get(label), " ", ""); v != "" {
			if strings.HasPrefix(v, "-") {
				return nil, label + " cannot start with -"
			}
			args = append(args, flag, v)
		}
	}
	return args, ""
}

// change turns a choice or toggle by d steps.
func (fl *field) change(d int) {
	switch fl.kind {
	case fieldToggle:
		if fl.value == "yes" {
			fl.value = "no"
		} else {
			fl.value = "yes"
		}
	case fieldChoice:
		for i, c := range fl.choices {
			if c == fl.value {
				fl.value = fl.choices[(i+d+len(fl.choices))%len(fl.choices)]
				return
			}
		}
	}
}

func (m *model) submit() tea.Cmd {
	args, wrong := m.form.args(m.form)
	if wrong != "" {
		m.form.err = wrong
		return nil
	}
	m.form = nil
	m.picked = map[string]bool{}
	return m.start(args...)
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
		if f.cursor == n {
			return m.submit()
		}
		f.cursor++
		return nil
	}
	if f.cursor >= n {
		return nil
	}
	fl := &f.fields[f.cursor]
	if fl.kind != fieldText {
		switch k.String() {
		case "left":
			fl.change(-1)
		case "right", " ":
			fl.change(1)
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
