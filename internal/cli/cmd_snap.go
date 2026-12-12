package cli

import (
	"fmt"
	"os"
	"text/tabwriter"

	"vmgen/internal/envs"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() {
	register(cmdSnap, "snap", "snapshot")
	register(cmdSnaps, "snaps", "snapshots")
	register(cmdRestore, "restore")
	register(cmdSnapRm, "snap-rm")
}

// vmgen snap NAME [LABEL]
func cmdSnap(args []string) error {
	e, rest, err := load(args, "vmgen snap NAME [LABEL]")
	if err != nil {
		return err
	}
	if len(rest) > 1 {
		return ui.Die("usage: vmgen snap NAME [LABEL]")
	}
	label := ""
	if len(rest) == 1 {
		label = rest[0]
	}
	name, err := envs.TakeSnapshot(registry.Base(), e, label)
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("saved %s as %q (back to it: vmgen restore %s %s; the project folder is not in it)", e.Name, name, e.Name, name)
	return nil
}

// vmgen snaps NAME
func cmdSnaps(args []string) error {
	e, _, err := load(args, "vmgen snaps NAME")
	if err != nil {
		return err
	}
	list, err := envs.Snapshots(registry.Base(), e)
	if err != nil {
		return ui.Die("%v", err)
	}
	if len(list) == 0 {
		ui.Info("%s has no snapshots. Make one: vmgen snap %s [LABEL]", e.Name, e.Name)
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SNAPSHOT\tTAKEN")
	for _, s := range list {
		fmt.Fprintf(w, "%s\t%s\n", s.Name, s.Date.Format("2006-01-02 15:04:05"))
	}
	return w.Flush()
}

// vmgen restore NAME LABEL [-y]
func cmdRestore(args []string) error {
	yes, args := takeYes(args)
	e, rest, err := load(args, "vmgen restore [-y] NAME LABEL")
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return ui.Die("usage: vmgen restore [-y] NAME LABEL (see: vmgen snaps %s)", e.Name)
	}
	label := rest[0]
	base := registry.Base()
	// check before stopping anything
	if ok, err := envs.HasSnapshot(base, e, label); err != nil {
		return ui.Die("%v", err)
	} else if !ok {
		return ui.Die("%s has no snapshot %q (see: vmgen snaps %s)", e.Name, label, e.Name)
	}
	running := e.PID(base) != 0
	msg := fmt.Sprintf("put %s back to %q? Changes inside since then are lost (the project folder stays)", e.Name, label)
	if running {
		msg = fmt.Sprintf("stop %s and put it back to %q? Changes inside since then are lost (the project folder stays)", e.Name, label)
	}
	if !yes && !prompt.Confirm(msg) {
		return nil
	}
	if running {
		if err := envs.Stop(base, e); err != nil {
			return ui.Die("%v", err)
		}
	}
	if err := envs.RestoreSnapshot(base, e, label); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("%s is back to %q", e.Name, label)
	if running {
		if err := envs.Start(base, e, os.Stdout); err != nil {
			return ui.Die("%v", err)
		}
	}
	return nil
}

// vmgen snap-rm NAME LABEL...
func cmdSnapRm(args []string) error {
	e, rest, err := load(args, "vmgen snap-rm NAME LABEL...")
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return ui.Die("usage: vmgen snap-rm NAME LABEL...")
	}
	for _, l := range rest {
		if err := envs.RemoveSnapshot(registry.Base(), e, l); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("deleted snapshot %q of %s", l, e.Name)
	}
	return nil
}

func takeYes(args []string) (bool, []string) {
	yes := false
	var rest []string
	for _, a := range args {
		if a == "-y" || a == "--yes" {
			yes = true
		} else {
			rest = append(rest, a)
		}
	}
	return yes, rest
}
