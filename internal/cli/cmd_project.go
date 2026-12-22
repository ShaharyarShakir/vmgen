package cli

import (
	"os"
	"slices"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() {
	register(cmdApply, "apply")
	register(cmdSave, "save")
	register(cmdUpgrade, "upgrade")
}

const (
	applyUsage = `usage: vmgen apply [NAME] [--restart] [--trust]

  Makes the environment what its project's vmgen.yaml and vmgen.lock say (NAME: this folder's when left out).
  --restart  also restart it when ports, memory or CPUs changed
  --trust    say yes to what the file asks of this computer (localhost ports, GPU, desktop, microphone, tools from
             outside mise's list); without it you are asked`
	saveUsage = `usage: vmgen save [NAME] [--force]

  Writes the environment to vmgen.yaml and vmgen.lock in its project folder, so others get the same with
  "vmgen new .". --force replaces a vmgen.yaml that is there.`
	upgradeUsage = `usage: vmgen upgrade [NAME] [--restart]

  Takes the newest versions of the environment's tools and services within what was asked for ("node@22" stays
  22), and writes them to the project's vmgen.lock if it has a vmgen.yaml.`
)

// projectArgs reads [NAME] and flags; without a name it is the environment of this folder.
func projectArgs(args []string, usage string, known ...string) (*envs.Env, []string, error) {
	var name, flags []string
	for _, a := range args {
		switch {
		case slices.Contains(known, a):
			flags = append(flags, a)
		case strings.HasPrefix(a, "-") || len(name) > 0:
			return nil, nil, ui.Die("%s", usage)
		default:
			name = append(name, a)
		}
	}
	if len(name) == 0 {
		name = []string{"."}
	}
	e, _, err := load(name, usage)
	return e, flags, err
}

// consent asks about what a project's file wants of this computer.
func consent(p *envs.Project, have *envs.Env, trust bool) error {
	asks, err := p.Asks(have)
	if err != nil {
		return ui.Die("%s: %v", envs.ProjectFile, err)
	}
	if len(asks) == 0 || trust {
		return nil
	}
	ui.Warn("this project's %s wants to:", envs.ProjectFile)
	for _, a := range asks {
		ui.Warn("  - %s", a)
	}
	if !atTerminal() {
		return ui.Die("say yes with --trust, if you trust this project")
	}
	if !prompt.Confirm("Allow this?") {
		return ui.Die("nothing was changed")
	}
	return nil
}

func atTerminal() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

func cmdApply(args []string) error {
	e, flags, err := projectArgs(args, applyUsage, "--restart", "--trust")
	if err != nil {
		return err
	}
	p, err := envs.ReadProject(e.Folder)
	if err != nil {
		return ui.Die("%v", err)
	}
	if p == nil {
		return ui.Die("%s has no %s (vmgen save %s writes one)", e.Folder, envs.ProjectFile, e.Name)
	}
	if err := consent(p, e, slices.Contains(flags, "--trust")); err != nil {
		return err
	}
	base := registry.Base()
	need, err := envs.Apply(base, e, p, os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	return finishChange(base, e, need, slices.Contains(flags, "--restart"))
}

// finishChange restarts if that is needed and wanted, and runs the setup and start commands that are due.
func finishChange(base string, e *envs.Env, need, restart bool) error {
	if need && restart {
		if err := envs.Stop(base, e); err != nil {
			return ui.Die("%v", err)
		}
		if err := envs.Start(base, e, os.Stdout); err != nil {
			return ui.Die("%v", err)
		}
	} else if need {
		ui.Info("ports, memory, CPUs or the GPU change at the next start (vmgen stop %s; vmgen start %s)", e.Name, e.Name)
	}
	refreshSSHConfig()
	if err := envs.RunSetup(base, e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("%s: %s", e.Name, describe(e))
	return nil
}

func cmdSave(args []string) error {
	e, flags, err := projectArgs(args, saveUsage, "--force")
	if err != nil {
		return err
	}
	if err := envs.SaveProject(registry.Base(), e, slices.Contains(flags, "--force"), os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("wrote %s and %s in %s; commit both", envs.ProjectFile, envs.LockFile, e.Folder)
	return nil
}

func cmdUpgrade(args []string) error {
	e, flags, err := projectArgs(args, upgradeUsage, "--restart")
	if err != nil {
		return err
	}
	base := registry.Base()
	need, err := envs.Upgrade(base, e, os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	return finishChange(base, e, need, slices.Contains(flags, "--restart"))
}

// noteFile says when the project's file is newer than the machine.
func noteFile(e *envs.Env) {
	if e.FileChanged() {
		ui.Info("%s is not what %s was made from: vmgen apply %s", envs.ProjectFile, e.Name, e.Name)
	}
}
