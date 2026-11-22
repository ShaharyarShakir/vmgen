package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/snap"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var (
	cpuRE  = regexp.MustCompile(`^[0-9]+$`)
	ramRE  = regexp.MustCompile(`^[0-9]+[MG]$`)
	sizeRE = regexp.MustCompile(`^[0-9]+[MGT]$`)
	iecRE  = regexp.MustCompile(`^([0-9]+)([KMGT]?)i?B?$`)
)

// iec turns "40G" into bytes (like numfmt --from=iec).
func iec(s string) int64 {
	m := iecRE.FindStringSubmatch(strings.ToUpper(s))
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	for _, u := range []string{"K", "M", "G", "T"} {
		if m[2] == "" {
			break
		}
		n *= 1024
		if m[2] == u {
			break
		}
	}
	return n
}

// vmgen resize [VM] [--cpus N] [--ram 8G] [--disk 40G] [--data 40G] [-y]
func cmdResize(args []string) error {
	var pos []string
	var cpusNew, ramNew, diskNew, dataNew string
	yes := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		take := func() (string, error) {
			if i+1 >= len(args) {
				return "", ui.Die("%s needs a value", a)
			}
			i++
			return args[i], nil
		}
		var err error
		switch a {
		case "--cpus":
			cpusNew, err = take()
		case "--ram":
			ramNew, err = take()
		case "--disk":
			diskNew, err = take()
		case "--data":
			dataNew, err = take()
		case "-y", "--yes":
			yes = true
		case "-h", "--help":
			fmt.Println("usage: vmgen resize NAME [-c CPUS] [-r RAM] [-s DISK] [--data DISK] [-y]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			pos = append(pos, a)
		}
		if err != nil {
			return err
		}
	}
	if cpusNew+ramNew+diskNew+dataNew == "" {
		return ui.Die("usage: vmgen resize [VM] [--cpus N] [--ram 8G] [--disk 40G] [--data 40G] [-y]")
	}
	base := registry.Base()
	vm, err := pickVM(base, at(pos, 0), "any", "use")
	if err != nil {
		return err
	}
	if cpusNew != "" {
		if n, _ := strconv.Atoi(cpusNew); !cpuRE.MatchString(cpusNew) || n < 1 {
			return ui.Die("bad CPU count '%s'", cpusNew)
		}
	}
	if ramNew != "" && !ramRE.MatchString(ramNew) {
		return ui.Die("bad RAM '%s' (e.g. 8G)", ramNew)
	}
	if diskNew != "" && !sizeRE.MatchString(diskNew) {
		return ui.Die("bad disk size '%s' (e.g. 40G)", diskNew)
	}
	if dataNew != "" && !sizeRE.MatchString(dataNew) {
		return ui.Die("bad data disk size '%s' (e.g. 40G)", dataNew)
	}
	m, err := registry.Load(base, vm)
	if err != nil {
		return err
	}
	nixenv.Ensure()
	r := runner.Real{}
	var oldB, newB int64
	if dataNew != "" {
		if m.DataDisk == "" {
			return ui.Die("%s has no data disk (it is added when creating: --data-disk SIZE)", vm)
		}
		dold, dnew := iec(m.DataDisk), iec(dataNew)
		if dnew < dold {
			return ui.Die("a data disk can only grow (%s -> %s is smaller)", m.DataDisk, dataNew)
		}
		if dnew == dold {
			if cpusNew+ramNew+diskNew == "" {
				ui.Info("the data disk is already %s", m.DataDisk)
				return nil
			}
			dataNew = ""
		}
	}
	if diskNew != "" {
		oldB, newB = iec(m.Size), iec(diskNew)
		if newB < oldB {
			return ui.Die("a disk can only grow (%s -> %s is smaller)", m.Size, diskNew)
		}
		if newB == oldB {
			return ui.Die("the disk is already %s", m.Size)
		}
		if len(snap.List(r, base, vm)) > 0 {
			return ui.Die("%s has snapshots; delete them first (a disk with snapshots cannot be resized): vmgen snapshots %s", vm, vm)
		}
	}
	same := func(n, old string) bool { return n == "" || n == old }
	if dataNew == "" && same(cpusNew, m.CPUs) && same(ramNew, m.RAM) && (diskNew == "" || newB <= oldB) {
		ui.Info("%s already has that: nothing to change", vm)
		return nil
	}
	if err := vmrun.EnsureStopped(base, vm, yes); err != nil {
		return err
	}
	if m, err = registry.Load(base, vm); err != nil {
		return err
	}
	if diskNew != "" && newB > oldB {
		if r.Run("qemu-img", "resize", "-q", filepath.Join(base, vm, "disk.qcow2"), diskNew) != nil {
			return ui.Die("disk resize failed")
		}
		m.Size = diskNew
	}
	if dataNew != "" {
		if r.Run("qemu-img", "resize", "-q", filepath.Join(base, vm, "data.qcow2"), dataNew) != nil {
			return ui.Die("data disk resize failed")
		}
		m.DataDisk = dataNew
	}
	if cpusNew != "" {
		m.CPUs = cpusNew
	}
	if ramNew != "" {
		m.RAM = ramNew
	}
	if err := m.Write(base); err != nil {
		return err
	}
	if err := registry.WriteConf(base, m, m.Forwards()); err != nil {
		return err
	}
	extra := ""
	if m.DataDisk != "" {
		extra = " + " + m.DataDisk + " data"
	}
	ui.OK("%s is now %s CPU / %s RAM / %s disk%s  (start it: vmgen start %s)", vm, m.CPUs, m.RAM, m.Size, extra, vm)
	return nil
}

// vmgen _meta NAME key=value   (apply marks a VM as managed by a spec file)
func cmdMetaSet(args []string) error {
	vm, kv := at(args, 0), at(args, 1)
	k, v, ok := strings.Cut(kv, "=")
	if vm == "" || !ok {
		return ui.Die("usage: vmgen _meta NAME key=value")
	}
	base := registry.Base()
	m, err := registry.Load(base, vm)
	if err != nil {
		return err
	}
	switch k {
	case "managed":
		m.Managed = v
	case "spec_hash":
		m.SpecHash = v
	default:
		return ui.Die("_meta: '%s' is not a settable field", k)
	}
	return m.Write(base)
}
