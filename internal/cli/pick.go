package cli

// Picking instead of typing: a project folder, an environment, a folder inside its project. Only a person at a
// terminal is asked; a script, a pipe and the dashboard's jobs get what they got before.

import (
	"os"
	"slices"

	"vmgen/internal/envs"
	"vmgen/internal/folders"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// canPick reports whether there is a searchable picker: cmd/vmgen installs one for a person at a terminal.
func canPick() bool {
	_, plain := prompt.Default.(prompt.Plain)
	return !plain
}

func cancelled() error { return &ui.Fatal{Code: 130} }

// pickProject is the folder for "vmgen new" when none was given: this folder, or one the person searches for.
func pickProject() (string, error) {
	if !canPick() {
		return ".", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".", nil
	}
	taken := map[string]bool{}
	for _, e := range envs.List(registry.Base()) {
		taken[e.Folder] = true
	}
	free := func(f string) bool { return envs.Usable(f) && !taken[f] }
	list := folders.Projects(home, free)
	if wd, err := os.Getwd(); err == nil {
		if here := envs.ProjectRoot(wd); free(here) {
			list = folders.First(here, list)
		}
	}
	if len(list) == 0 {
		return ".", nil
	}
	labels := make([]string, len(list))
	for i, f := range list {
		labels[i] = folders.Tilde(home, f)
	}
	choice := prompt.FuzzyChoose("Project folder for the new environment  (folders that have one are not listed)", labels)
	if choice == "" {
		return "", cancelled()
	}
	return folders.Expand(home, choice), nil
}

// pickEnv is the environment for a command given no name: the only one, or one the person picks, starting on
// the one whose project this folder is in.
func pickEnv() (*envs.Env, error) {
	list := envs.List(registry.Base())
	if len(list) == 0 {
		return nil, ui.Die("no environments yet. In a project folder: vmgen new . --with node")
	}
	if len(list) == 1 {
		return list[0], nil
	}
	wd, _ := os.Getwd()
	names := make([]string, len(list))
	here, depth := "", 0
	for i, e := range list {
		names[i] = e.Name
		if folders.Inside(e.Folder, wd) && len(e.Folder) > depth { // the innermost project wins
			here, depth = e.Name, len(e.Folder)
		}
	}
	if here != "" {
		names = folders.First(here, names)
	}
	choice := prompt.FuzzyChoose("Environment", names)
	i := slices.IndexFunc(list, func(e *envs.Env) bool { return e.Name == choice })
	if i < 0 {
		return nil, cancelled()
	}
	return list[i], nil
}

// editorTarget is the environment and the folder inside it that "code" and "zed" open, from [NAME] [PATH].
func editorTarget(args []string, usage string) (*envs.Env, string, error) {
	if len(args) > 2 || (len(args) > 0 && (args[0] == "" || args[0][0] == '-')) || (len(args) == 0 && !canPick()) {
		return nil, "", ui.Die("usage: %s", usage)
	}
	var e *envs.Env
	var err error
	if len(args) == 0 {
		e, err = pickEnv()
	} else {
		e, _, err = load(args, usage)
	}
	if err != nil {
		return nil, "", err
	}
	wd, _ := os.Getwd()
	path := ""
	if len(args) == 2 {
		path = args[1]
	} else if len(args) == 1 && looksLikeFolder(args[0]) {
		path = args[0] // "vmgen code ." opens this folder, without asking
	}
	if path != "" {
		folder, ok := folders.Resolve(e.Folder, wd, path)
		if !ok {
			return nil, "", ui.Die("%s is not a folder in %s", path, e.Folder)
		}
		return e, folder, nil
	}
	if !canPick() {
		return e, e.Folder, nil
	}
	choices := folders.Choices(e.Folder, wd)
	if choices == nil {
		return e, e.Folder, nil
	}
	choice := prompt.FuzzyChoose("Folder to open in "+e.Name+"  (. is the whole project)", choices)
	if choice == "" {
		return nil, "", cancelled()
	}
	folder, ok := folders.Resolve(e.Folder, "", choice)
	if !ok {
		return nil, "", ui.Die("%s is not a folder in %s", choice, e.Folder)
	}
	return e, folder, nil
}
