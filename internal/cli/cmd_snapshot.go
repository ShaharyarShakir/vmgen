package cli

import (
	"regexp"
	"strings"
	"time"

	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/snap"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var tagRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// parseVMTag handles "[NAME] [TAG] [-y]".
func parseVMTag(args []string) (pos []string, yes bool, err error) {
	for _, a := range args {
		switch {
		case a == "-y" || a == "--yes":
			yes = true
		case strings.HasPrefix(a, "-"):
			return nil, false, ui.Die("unknown option: %s", a)
		default:
			pos = append(pos, a)
		}
	}
	return
}

func at(p []string, i int) string {
	if i < len(p) {
		return p[i]
	}
	return ""
}

func hasSnap(r runner.Runner, base, vm, tag string) bool {
	for _, s := range snap.List(r, base, vm) {
		if s.Tag == tag {
			return true
		}
	}
	return false
}

func diskOf(base, vm string) string { return base + "/" + vm + "/disk.qcow2" }

// vmgen snapshots [NAME]
func cmdSnapshots(args []string) error {
	base := registry.Base()
	vm, err := pickVM(base, at(args, 0), "any", "use")
	if err != nil {
		return err
	}
	nixenv.Ensure()
	l := snap.List(runner.Real{}, base, vm)
	if len(l) == 0 {
		ui.Info("%s has no snapshots (take one: vmgen snapshot %s)", vm, vm)
		return nil
	}
	rows := [][]string{{"TAG", "TAKEN"}}
	for _, s := range l {
		rows = append(rows, []string{s.Tag, s.Date})
	}
	ui.Table(rows)
	return nil
}

// vmgen snapshot [-y] [NAME] [TAG]
func cmdSnapshot(args []string) error {
	pos, yes, err := parseVMTag(args)
	if err != nil {
		return err
	}
	base := registry.Base()
	vm, err := pickVM(base, at(pos, 0), "any", "use")
	if err != nil {
		return err
	}
	nixenv.Ensure()
	if err := vmrun.EnsureStopped(base, vm, yes); err != nil {
		return err
	}
	tag := at(pos, 1)
	if tag == "" {
		def := "snap-" + time.Now().Format("20060102-150405")
		if ui.IsTerminal() && !yes {
			tag = prompt.Input("Snapshot name", def)
		} else {
			tag = def
		}
	}
	if !tagRE.MatchString(tag) {
		return ui.Die("bad snapshot name '%s' (letters, digits, . _ -)", tag)
	}
	r := runner.Real{}
	if hasSnap(r, base, vm, tag) {
		return ui.Die("snapshot '%s' already exists on %s", tag, vm)
	}
	if err := r.Run("qemu-img", "snapshot", "-c", tag, diskOf(base, vm)); err != nil {
		return ui.Die("snapshot failed")
	}
	ui.OK("snapshot '%s' taken of %s   (restore: vmgen restore %s %s)", tag, vm, vm, tag)
	return nil
}

// snapAction is the shared flow of restore and snapshot-rm.
func snapAction(args []string, verb, flag, usage, header, confirm string, empty func(vm, tag string) string) error {
	pos, yes, err := parseVMTag(args)
	if err != nil {
		return err
	}
	base := registry.Base()
	vm, err := pickVM(base, at(pos, 0), "any", "use")
	if err != nil {
		return err
	}
	nixenv.Ensure()
	if err := vmrun.EnsureStopped(base, vm, yes); err != nil {
		return err
	}
	r := runner.Real{}
	list := snap.List(r, base, vm)
	if len(list) == 0 {
		return ui.Die("%s has no snapshots", vm)
	}
	tag := at(pos, 1)
	if tag == "" {
		if !ui.IsTerminal() {
			return ui.Die("usage: vmgen %s", usage)
		}
		var tags []string
		for _, s := range list {
			tags = append(tags, s.Tag)
		}
		if tag = prompt.Choose(strings.ReplaceAll(header, "%s", vm), tags); tag == "" {
			return &ui.Fatal{Code: 1}
		}
	}
	if !hasSnap(r, base, vm, tag) {
		return ui.Die("%s", empty(vm, tag))
	}
	if !yes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to %s without -y when not on a terminal", verb)
		}
		if !prompt.Confirm(strings.NewReplacer("%v", vm, "%t", tag).Replace(confirm)) {
			ui.Info("cancelled")
			return nil
		}
	}
	if err := r.Run("qemu-img", "snapshot", flag, tag, diskOf(base, vm)); err != nil {
		return ui.Die("%s failed", verb)
	}
	if flag == "-a" {
		ui.OK("%s restored to '%s'", vm, tag)
	} else {
		ui.OK("deleted snapshot '%s' of %s", tag, vm)
	}
	return nil
}

func cmdRestore(args []string) error {
	return snapAction(args, "restore", "-a", "restore NAME TAG", "Restore which snapshot of %s?",
		"Restore %v to '%t'? Everything done since then is lost (the snapshot itself is kept).",
		func(vm, tag string) string {
			return "no snapshot '" + tag + "' on " + vm + " (see: vmgen snapshots " + vm + ")"
		})
}

func cmdSnapshotRm(args []string) error {
	return snapAction(args, "delete", "-d", "snapshot-rm NAME TAG", "Delete which snapshot of %s?",
		"Delete snapshot '%t' of %v?",
		func(vm, tag string) string { return "no snapshot '" + tag + "' on " + vm })
}
