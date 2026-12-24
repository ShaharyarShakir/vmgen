package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdReset, "reset") }

const resetUsage = `usage: vmgen reset [-y] [--keep-downloads]
  Removes every environment (stopped first) and everything vmgen keeps in $VMGEN_HOME: the base disks, the
  Debian image, the tool store and the download cache, so the next vmgen new starts from nothing.
  Stays: your project folders (also their vmgen.yaml and vmgen.lock) and your own preset and service files
  in $VMGEN_HOME/presets and $VMGEN_HOME/services.
  --keep-downloads   keep the tool store and the download cache (.tools, .cache): faster to start again
  -y                 do not ask`

// resetKeeps are the entries of $VMGEN_HOME that are the owner's own files, not vmgen's.
var resetKeeps = []string{"presets", "services"}

// resetTargets are the entries of base that reset removes, and the ones it keeps on purpose.
func resetTargets(base string, keepDownloads bool) (remove, keep []string, err error) {
	ents, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	for _, e := range ents {
		n := e.Name()
		switch {
		case slices.Contains(resetKeeps, n), keepDownloads && (n == ".tools" || n == ".cache"):
			keep = append(keep, n)
		default:
			remove = append(remove, n)
		}
	}
	return remove, keep, nil
}

// safeBase refuses folders reset must never empty: nothing, the root, or a home folder itself.
func safeBase(base, home string) error {
	b := filepath.Clean(base)
	if base == "" || b == "/" || b == filepath.Clean(home) || filepath.Dir(b) == b {
		return fmt.Errorf("%q is not a folder vmgen would keep its files in", base)
	}
	return nil
}

func cmdReset(args []string) error {
	yes, keepDownloads := false, false
	for _, a := range args {
		switch a {
		case "-y", "--yes":
			yes = true
		case "--keep-downloads":
			keepDownloads = true
		default:
			return ui.Die("%s", resetUsage)
		}
	}
	base := registry.Base()
	home, _ := os.UserHomeDir()
	if err := safeBase(base, home); err != nil {
		return ui.Die("%v", err)
	}
	remove, keep, err := resetTargets(base, keepDownloads)
	if err != nil {
		return ui.Die("%v", err)
	}
	machines := envs.List(base)
	if len(machines) == 0 && len(remove) == 0 {
		ui.OK("nothing to reset in %s", base)
		return nil
	}
	var names []string
	for _, e := range machines {
		names = append(names, e.Name)
	}
	ui.Info("this removes from %s: %d environment(s) %s, and %s", base, len(machines), strings.Join(names, ", "), strings.Join(remove, ", "))
	if len(keep) > 0 {
		ui.Info("it keeps: %s, and every project folder", strings.Join(keep, ", "))
	}
	if !yes && !prompt.Confirm("delete all of this and start from scratch?") {
		return nil
	}
	for _, e := range machines {
		if err := envs.Remove(base, e); err != nil {
			return ui.Die("could not remove %s (nothing else was deleted): %v", e.Name, err)
		}
		ui.OK("removed %s", e.Name)
	}
	remove, _, err = resetTargets(base, keepDownloads)
	if err != nil {
		return ui.Die("%v", err)
	}
	for _, n := range remove {
		if err := os.RemoveAll(filepath.Join(base, n)); err != nil {
			return ui.Die("could not remove %s: %v", n, err)
		}
	}
	refreshSSHConfig()
	ui.OK("reset: %s is clean. The next vmgen new builds the base again (about 2 minutes)", base)
	return nil
}
