package dash

import (
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vmgen/internal/envs"
	"vmgen/internal/space"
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

func newSpaceForm(picked []string) *form {
	profiles := []string{"none"}
	for _, p := range space.Profiles() {
		profiles = append(profiles, p.Name)
	}
	toggle := func(label, hint string) field {
		return field{label: label, value: "no", hint: hint, kind: fieldToggle}
	}
	return &form{
		title: "New space",
		fields: []field{
			{label: "Folder", hint: "project folder to open inside the space"},
			{label: "Name", hint: "empty: the folder's name"},
			{label: "Distro", value: "fedora", kind: fieldChoice, choices: []string{"fedora", "ubuntu:24.04", "debian:13", "arch"}},
			{label: "Profile", value: "none", kind: fieldChoice, choices: profiles},
			{label: "Tools", value: strings.Join(picked, ","), hint: "comma separated; or pick them on the Toolchains page"},
			toggle("SSH", "for VS Code Remote and Zed"),
			toggle("Editor", "code-server in the browser"),
			toggle("Extras", "ripgrep, fzf, neovim, gcc, make"),
		},
		args: spaceArgs,
	}
}

func spaceArgs(f *form) ([]string, string) {
	folder := f.get("Folder")
	if folder == "" || strings.HasPrefix(folder, "-") {
		return nil, "give a project folder"
	}
	if strings.HasPrefix(folder, "~/") {
		folder = filepath.Join(homeDir(), folder[2:])
	}
	args := []string{"space", "new", folder, "-y", "-d", f.get("Distro")}
	if n := f.get("Name"); n != "" {
		args = append(args, "-n", n)
	}
	if p := f.get("Profile"); p != "none" {
		args = append(args, "--profile", p)
	}
	if t := f.get("Tools"); t != "" {
		args = append(args, "-t", t)
	}
	for label, flag := range map[string]string{"SSH": "--ssh", "Editor": "--editor", "Extras": "--extras"} {
		if f.get(label) == "yes" {
			args = append(args, flag)
		}
	}
	return args, ""
}

func newEnvForm(base string) *form {
	var names []string
	for _, l := range envs.Known(base) {
		names = append(names, l[0])
	}
	return &form{
		title: "New environment",
		fields: []field{
			{label: "Name", hint: "small letters, digits and -"},
			{label: "Folder", hint: "project folder, shown at /workspace"},
			{label: "Layers", hint: strings.Join(names, ", ") + ", apt:X, mise:X"},
			{label: "Ports", hint: "to reach from this computer, e.g. 8545"},
			{label: "RAM", value: "2048", kind: fieldChoice, choices: []string{"1024", "2048", "4096"}, hint: "MiB"},
		},
		args: func(f *form) ([]string, string) {
			name, folder, layers := f.get("Name"), f.get("Folder"), strings.ReplaceAll(f.get("Layers"), " ", "")
			if name == "" || strings.HasPrefix(name, "-") {
				return nil, "give a name"
			}
			if folder == "" || strings.HasPrefix(folder, "-") {
				return nil, "give a project folder"
			}
			if layers == "" {
				return nil, "give at least one layer"
			}
			if strings.HasPrefix(folder, "~/") {
				folder = filepath.Join(homeDir(), folder[2:])
			}
			args := []string{"env", "new", name, folder, "-l", layers, "-m", f.get("RAM")}
			if p := strings.ReplaceAll(f.get("Ports"), " ", ""); p != "" {
				args = append(args, "-p", p)
			}
			return args, ""
		},
	}
}

func newMVMForm() *form {
	return &form{
		title: "New microVM",
		fields: []field{
			{label: "Name", hint: "letters, digits and -"},
			{label: "Image", value: "alpine", kind: fieldChoice, choices: []string{"alpine", "ubuntu", "debian", "fedora"}},
			{label: "RAM", value: "512M", kind: fieldChoice, choices: []string{"512M", "1G", "2G", "4G"}},
		},
		args: func(f *form) ([]string, string) {
			if n := f.get("Name"); n == "" || strings.HasPrefix(n, "-") {
				return nil, "give a name"
			}
			return []string{"mvm", "create", f.get("Name"), "-i", f.get("Image"), "-r", f.get("RAM"), "--start"}, ""
		},
	}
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
