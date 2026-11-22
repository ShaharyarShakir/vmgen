package cli

import (
	"fmt"
	"strings"
	"time"

	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

// Snapshots of a service's data (for a database: the whole data folder). On the btrfs hub they are
// reflink copies, so they are instant and cost almost nothing until the data changes.

func svcPick(sp *space.Space, args []string, usage string) (svc string, rest []string, err error) {
	if len(args) == 0 {
		if pairs := space.SvcPairs(sp); len(pairs) == 1 {
			return pairs[0][0], nil, nil
		}
		return "", nil, ui.Die("usage: %s", usage)
	}
	if !containsWord(sp.Services, args[0]) {
		return "", nil, ui.Die("%s is not part of %s (services: %s)", args[0], sp.Name, sp.Services)
	}
	return args[0], args[1:], nil
}

func svcSnapshotCmd(base string, sp *space.Space, args []string) error {
	usage := fmt.Sprintf("vmgen space svc %s snapshot SERVICE [NAME]", sp.Name)
	svc, rest, err := svcPick(sp, args, usage)
	if err != nil {
		return err
	}
	tag := time.Now().Format("20060102-150405")
	if len(rest) > 0 {
		tag = rest[0]
	}
	sc, err := space.SnapshotScript(svcEngine(), svcContainer(sp.Name, svc), sp.Name, svc, tag)
	if err != nil {
		return ui.Die("%v", err)
	}
	if out, err := hubScript(base, sp.Hub, sc); err != nil {
		return ui.Die("snapshot failed: %s", firstNonEmptyLine(out, err.Error()))
	}
	ui.OK("snapshot %s of %s in %s (restore: vmgen space svc %s restore %s %s)", tag, svc, sp.Name, sp.Name, svc, tag)
	return nil
}

func svcSnapshotsCmd(base string, sp *space.Space, args []string) error {
	svc, _, err := svcPick(sp, args, fmt.Sprintf("vmgen space svc %s snapshots SERVICE", sp.Name))
	if err != nil {
		return err
	}
	sc, err := space.ListSnapshotsScript(sp.Name, svc)
	if err != nil {
		return ui.Die("%v", err)
	}
	out, err := hubScript(base, sp.Hub, sc)
	if err != nil {
		return ui.Die("%v", err)
	}
	if strings.TrimSpace(out) == "" {
		ui.Info("no snapshots of %s in %s yet (vmgen space svc %s snapshot %s)", svc, sp.Name, sp.Name, svc)
		return nil
	}
	fmt.Println(out)
	return nil
}

func svcRestoreCmd(base string, sp *space.Space, args []string) error {
	svc, rest, err := svcPick(sp, args, fmt.Sprintf("vmgen space svc %s restore SERVICE NAME", sp.Name))
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return ui.Die("usage: vmgen space svc %s restore %s NAME (see: vmgen space svc %s snapshots %s)", sp.Name, svc, sp.Name, svc)
	}
	sc, err := space.RestoreScript(svcEngine(), svcContainer(sp.Name, svc), sp.Name, svc, rest[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	if hm, e := registry.Load(base, sp.Hub); e != nil || hm == nil {
		return ui.Die("cannot find hub %s", sp.Hub)
	}
	if out, err := hubScript(base, sp.Hub, sc); err != nil {
		return ui.Die("restore failed (your current data is unchanged): %s", firstNonEmptyLine(out, err.Error()))
	}
	ui.OK("%s of %s is back to snapshot %s", svc, sp.Name, rest[0])
	return nil
}

func svcSnapshotRmCmd(base string, sp *space.Space, args []string) error {
	svc, rest, err := svcPick(sp, args, fmt.Sprintf("vmgen space svc %s snapshot-rm SERVICE NAME", sp.Name))
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return ui.Die("usage: vmgen space svc %s snapshot-rm %s NAME", sp.Name, svc)
	}
	sc, err := space.RemoveSnapshotScript(sp.Name, svc, rest[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	if out, err := hubScript(base, sp.Hub, sc); err != nil {
		return ui.Die("%s", firstNonEmptyLine(out, err.Error()))
	}
	ui.OK("snapshot %s removed", rest[0])
	return nil
}

// warmServices pulls the images of the services (so the first "space svc add" does not download them) and
// prepares ready-made data folders for the databases that have them. Used by "vmgen space warm --svc ...".
func warmServices(base, hubName, svcs string) error {
	list := strings.Fields(svcs)
	if len(list) == 0 {
		return nil
	}
	if err := svcEnsureEngine(base, hubName); err != nil {
		return err
	}
	for _, name := range list {
		d, ok := space.SvcLookup(name)
		if !ok {
			ui.Warn("unknown service %s (available: %s)", name, strings.Join(space.SvcList, " "))
			continue
		}
		ui.Info("pulling %s", d.Image)
		if out, err := hubSudoRun(base, hubName, svcEngine(), "pull", "-q", d.Image); err != nil {
			ui.Warn("could not pull %s: %s", d.Image, firstNonEmptyLine(out, err.Error()))
			continue
		}
		if d.Template != "" {
			ui.Info("preparing a ready-made %s data folder (no initdb on first start)", name)
			if err := svcTemplate(base, hubName, d); err != nil {
				ui.Warn("%v", err)
				continue
			}
		}
		ui.OK("%s is ready", name)
	}
	return nil
}
