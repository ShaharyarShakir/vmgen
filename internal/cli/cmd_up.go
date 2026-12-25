package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"vmgen/internal/detect"
	"vmgen/internal/envs"
	"vmgen/internal/folders"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdUp, "up") }

const upUsage = `usage: vmgen up [FOLDER] [-y] [--git] [--repo] [--trust] [--code | --zed | --no-shell]

  Everything a project needs, in one command. The first time it finds out what the project uses, shows the plan,
  writes vmgen.yaml, makes the machine and opens a shell in it. After that it starts the machine, brings it up
  to date with a changed vmgen.yaml, and opens a shell.

  It reads package.json, go.mod, Cargo.toml, pyproject.toml and the like, version files, the compose file (for
  databases) and devcontainer.json. A vmgen.yaml that is there is used as it is.

  -y, --yes     do not ask about the plan (needed in scripts)
  --git         your git settings, and your ssh agent while you are connected
  --repo        for a Git worktree: share its repository too, so git works inside (vmgen new --help). Without
                it you are asked when the machine is made; -y alone leaves it out
  --trust       say yes to what the project asks of this computer (vmgen apply --help)
  --code, --zed open that editor instead of a shell
  --no-shell    only get it running`

type upOptions struct {
	folder                string
	yes, git, trust, stay bool
	repo                  bool
	editor                string
}

func parseUp(args []string) (upOptions, error) {
	o := upOptions{}
	for _, a := range args {
		switch a {
		case "-y", "--yes":
			o.yes = true
		case "--git":
			o.git = true
		case "--repo":
			o.repo = true
		case "--trust":
			o.trust = true
		case "--no-shell":
			o.stay = true
		case "--code", "--zed":
			o.editor = a[2:]
		default:
			if strings.HasPrefix(a, "-") || o.folder != "" {
				return o, ui.Die("%s", upUsage)
			}
			o.folder = a
		}
	}
	return o, nil
}

func cmdUp(args []string) error {
	o, err := parseUp(args)
	if err != nil {
		return err
	}
	if o.folder == "" {
		o.folder = "."
		if !envs.Usable(envs.ProjectRoot(".")) { // the home folder: search for a project
			if o.folder, err = pickProject(); err != nil {
				return err
			}
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		o.folder = folders.Expand(h, o.folder)
	}
	folder := envs.ProjectRoot(o.folder)
	if !envs.Usable(folder) {
		return ui.Die("%s cannot be a project folder (see: vmgen up --help)", folder)
	}
	base := registry.Base()
	var e *envs.Env
	for _, x := range envs.List(base) {
		if x.Folder == folder && !x.Try {
			e = x
		}
	}
	if e == nil {
		e, err = upNew(base, folder, o)
	} else {
		err = upOld(base, e, o)
	}
	if err != nil {
		return err
	}
	switch {
	case o.editor == "code":
		return cmdCode([]string{e.Name, folder})
	case o.editor == "zed":
		return cmdZed([]string{e.Name, folder})
	case o.stay || !atTerminal():
		return nil
	}
	return cmdShell([]string{e.Name})
}

// upOld starts a machine that is there and makes it follow a vmgen.yaml that changed.
func upOld(base string, e *envs.Env, o upOptions) error {
	if o.git && !e.Git {
		on := true
		if _, err := envs.Update(base, e, envs.Change{Git: &on}, os.Stdout); err != nil {
			return ui.Die("%v", err)
		}
	}
	if o.repo && e.Repo == "" {
		need, err := envs.Update(base, e, envs.Change{Repo: true}, os.Stdout)
		if err != nil {
			return ui.Die("%v", err)
		}
		if need {
			ui.Info("git works inside from the next start (vmgen stop %s, then vmgen up)", e.Name)
		}
	}
	if e.FileChanged() {
		p, err := envs.ReadProject(e.Folder)
		if err != nil {
			return ui.Die("%v", err)
		}
		if p != nil {
			if err := consent(p, e, o.trust); err != nil {
				return err
			}
			ui.Info("%s changed: bringing %s up to date", envs.ProjectFile, e.Name)
			need, err := envs.Apply(base, e, p, os.Stdout)
			if err != nil {
				return ui.Die("%v", err)
			}
			restart := need && canPick() && prompt.Confirm("Restart it now, for the new ports, memory, CPUs or GPU?")
			if err := finishChange(base, e, need, restart); err != nil {
				return err
			}
		}
	}
	if err := envs.Start(base, e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	// setup that failed the last time is due again
	if err := envs.RunSetup(base, e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	return nil
}

// upNew shows the plan and makes the machine.
func upNew(base, folder string, o upOptions) (*envs.Env, error) {
	name := freeName(base, folder)
	if name == "" {
		return nil, ui.Die("cannot make a name from %s; use: vmgen new NAME %s", folder, folder)
	}
	p, err := envs.ReadProject(folder)
	if err != nil {
		return nil, ui.Die("%v", err)
	}
	found := &detect.Found{}
	if p == nil {
		if found, err = detect.Folder(folder); err != nil {
			return nil, ui.Die("%v", err)
		}
		if err := found.Project.Check(); err != nil {
			return nil, ui.Die("what was found does not fit together: %v (write %s by hand)", err, envs.ProjectFile)
		}
	}
	fmt.Print(planText(name, folder, p, found))
	if !o.yes {
		if !atTerminal() {
			return nil, ui.Die("nothing was made; add -y to go ahead without a question")
		}
		const make, edit = "Make it", "Edit vmgen.yaml first"
		switch prompt.Choose("Go ahead?", []string{make, edit, "Cancel"}) {
		case make:
		case edit:
			if p == nil {
				if err := envs.WriteProject(folder, &found.Project, comments(found)); err != nil {
					return nil, ui.Die("%v", err)
				}
			}
			if err := editFile(filepath.Join(folder, envs.ProjectFile)); err != nil {
				return nil, ui.Die("%v; %s is there, so change it and run vmgen up again", err, envs.ProjectFile)
			}
			if p, err = envs.ReadProject(folder); err != nil {
				return nil, ui.Die("%v", err)
			}
		default:
			return nil, cancelled()
		}
	}
	args := []string{name, folder}
	if o.git {
		args = append(args, "--git")
	}
	if o.trust {
		args = append(args, "--trust")
	}
	if o.repo {
		args = append(args, "--repo")
	} else if o.yes {
		if envs.WorktreeOutside(folder) {
			ui.Info("this is a Git worktree, so git will not work inside: its repository is elsewhere (vmgen set %s --repo shares it)", name)
		}
		args = append(args, "--no-repo")
	}
	if p == nil {
		// asked before anything is written, so a no leaves the project as it was
		if err := consent(&found.Project, nil, o.trust); err != nil {
			return nil, err
		}
		if !o.trust {
			args = append(args, "--trust")
		}
		if err := envs.WriteProject(folder, &found.Project, comments(found)); err != nil {
			return nil, ui.Die("%v", err)
		}
	}
	if err := cmdNew(args); err != nil {
		return nil, err
	}
	e, err := envs.Load(base, name)
	if err != nil {
		return nil, ui.Die("%v", err)
	}
	return e, nil
}

// freeName is the folder's name, with a number when another project's machine has it.
func freeName(base, folder string) string {
	name := envs.NameFor(folder)
	if name == "" {
		return ""
	}
	taken := func(n string) bool { _, err := envs.Load(base, n); return err == nil }
	for i, n := 2, name; ; i++ {
		if !taken(n) {
			return n
		}
		s := fmt.Sprintf("-%d", i)
		n = strings.TrimRight(name[:min(len(name), 31-len(s))], "-") + s
	}
}

func planText(name, folder string, p *envs.Project, f *detect.Found) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nA machine %q for %s\n\n", name, folder)
	rows := f.Why
	if p != nil {
		fmt.Fprintf(&b, "  as %s says:\n", envs.ProjectFile)
		row := func(k string, v []string) {
			if len(v) > 0 {
				rows = append(rows, [2]string{k, strings.Join(v, " ")})
			}
		}
		row("with", p.With)
		row("apt", p.Apt)
		row("services", p.Services)
		for _, s := range p.Setup {
			row("setup", []string{s})
		}
		for _, s := range p.Start {
			row("start", []string{s})
		}
		row("extensions", p.Extensions)
	}
	w := 0
	for _, r := range rows {
		if len(r[0]) <= 40 { // a long command does not push the others apart
			w = max(w, len(r[0]))
		}
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-*s  %s\n", w, clean(r[0]), clean(r[1]))
	}
	if len(rows) == 0 {
		b.WriteString("  nothing special found: Debian 13 with git and build tools\n")
	}
	if len(f.Notes) > 0 {
		b.WriteString("\nGood to know:\n")
		for _, n := range f.Notes {
			fmt.Fprintf(&b, "  - %s\n", clean(n))
		}
	}
	return b.String() + "\n"
}

// clean keeps a stranger's text from moving the cursor or hiding a line of the plan.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return ';'
		}
		if r < 32 || r >= 127 && r < 160 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return '?'
		}
		return r
	}, s)
}

func comments(f *detect.Found) []string {
	var out []string
	for _, w := range f.Why {
		if !strings.ContainsAny(w[0], " \n") {
			out = append(out, clean(w[0]+": from "+w[1]))
		}
	}
	for _, n := range f.Notes {
		out = append(out, clean("note: "+n))
	}
	return out
}

func editFile(path string) error {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	argv := strings.Fields(ed)
	if len(argv) == 0 {
		p := firstOnPath("nano", "vim", "vi")
		if p == "" {
			return fmt.Errorf("no editor: set $EDITOR")
		}
		argv = []string{p}
	}
	c := exec.Command(argv[0], slices.Concat(argv[1:], []string{path})...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}
