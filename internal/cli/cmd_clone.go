package cli

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/folders"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdClone, "clone") }

const cloneUsage = `usage: vmgen clone NAME FOLDER [-n NEWNAME] [--git] [--repo]

  A second environment for another folder, such as another Git worktree of the project, with the settings and the
  disk contents of NAME: installed packages, data of the services, your home folder inside. NAME may run meanwhile;
  its disk is copied as it is at one moment. The new one is named after FOLDER, or -n.

  Not copied: the project folder, snapshots, the downloads NAME made into its own cache layer, fixed ports (-p),
  allowed ports (vmgen allow) and git access. It gets its own ssh host key and machine id. The project's setup
  commands run again, as the folder is another one.

  --git   your git settings, and your ssh agent while you are connected
  --repo  FOLDER is a Git worktree: share its repository too, so git works inside (vmgen new --help). At a terminal
          it asks (--no-repo: no)`

func parseClone(args []string) (src, folder string, o envs.CloneOptions, err error) {
	var pos []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--git":
			o.Git = true
		case a == "--repo" || a == "--no-repo":
			o.Repo, o.NoRepo = a == "--repo", a == "--no-repo"
		case (a == "-n" || a == "--name") && i+1 < len(args):
			i++
			o.Name = args[i]
		case strings.HasPrefix(a, "-"):
			return "", "", o, ui.Die("%s", cloneUsage)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 2 {
		return "", "", o, ui.Die("%s", cloneUsage)
	}
	return pos[0], pos[1], o, nil
}

func cmdClone(args []string) error {
	from, folder, o, err := parseClone(args)
	if err != nil {
		return err
	}
	src, _, err := load([]string{from}, cloneUsage)
	if err != nil {
		return err
	}
	if h, err := os.UserHomeDir(); err == nil {
		folder = folders.Expand(h, folder)
	}
	if folder, err = filepath.Abs(folder); err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(folder); err == nil {
		folder = r
	}
	o.Folder = envs.ProjectRoot(folder)
	if o.Folder != folder {
		ui.Info("%s is in the Git repository %s; the environment is for the whole repository", folder, o.Folder)
	}
	if o.Name == "" {
		if o.Name = envs.NameFor(o.Folder); o.Name == "" {
			return ui.Die("cannot make a name from %s; give one with -n", o.Folder)
		}
	}
	if o.Repo, err = shareRepo(o.Folder, o.Repo, o.NoRepo); err != nil {
		return err
	}
	start := time.Now()
	base := registry.Base()
	e, notes, err := envs.Clone(base, src, o, os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	refreshSSHConfig()
	if err := envs.RunSetup(base, e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	for _, n := range notes {
		ui.Info("%s", n)
	}
	warnAgent(e)
	noteFile(e)
	ui.OK("%s is ready in %s, a copy of %s: vmgen shell %s", e.Name, time.Since(start).Round(100*time.Millisecond), src.Name, e.Name)
	return nil
}
