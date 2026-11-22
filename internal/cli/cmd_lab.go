package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/box"
	"vmgen/internal/k8s"
	"vmgen/internal/lab"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// The machine commands a lab uses; tests swap them for fakes.
var (
	labCreateVM   = cmdCreate
	labStartVM    = cmdStart
	labStopVM     = cmdStop
	labRmVM       = cmdRm
	labSwitch     = k8s.EnsureSwitch
	labSwitchDown = k8s.StopSwitch
)

const labUsage = `usage: vmgen lab ls
       vmgen lab kinds
       vmgen lab create cyber NAME [--attacker kali|parrot|fedora-security] [--targets juice-shop,dvwa,...] [--network private|simple] [-r RAM] [-c CPUS] [-s DISK]
       vmgen lab targets                  what practice targets exist
       vmgen lab info|start|stop NAME
       vmgen lab rm [-y] NAME`

// cmdLab is the practice-lab area: vmgen lab ...
func cmdLab(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "ls", "list":
		return labList()
	case "kinds":
		for _, k := range lab.Kinds {
			soon := ""
			if !k.Ready {
				soon = "  (coming soon)"
			}
			fmt.Printf("%-11s %s%s\n", k.ID, k.Title, soon)
		}
		return nil
	case "targets":
		for _, t := range lab.Targets {
			fmt.Printf("%-16s %-12s %s\n", t.ID, t.Level, t.Title)
			if t.Warn != "" {
				fmt.Printf("%-16s %-12s ! %s\n", "", "", t.Warn)
			}
		}
		return nil
	case "create", "new":
		return labCreate(args)
	case "info", "show":
		return withLab(args, labInfo)
	case "start", "up":
		return withLab(args, labStart)
	case "stop", "down":
		return withLab(args, labStop)
	case "rm", "delete":
		return labRm(args)
	case "-h", "--help", "help":
		fmt.Println(labUsage)
		return nil
	}
	return ui.Die("%s", labUsage)
}

func withLab(args []string, f func(base string, l *lab.Lab) error) error {
	if len(args) == 0 {
		return ui.Die("which lab? (vmgen lab ls)")
	}
	base := registry.Base()
	l, err := lab.Load(base, args[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	return f(base, l)
}

func labList() error {
	base := registry.Base()
	names := lab.Names(base)
	if len(names) == 0 {
		fmt.Println("no labs yet (vmgen lab create cyber NAME)")
		return nil
	}
	fmt.Println("LAB|KIND|ATTACKER|TARGETS")
	for _, n := range names {
		if l, err := lab.Load(base, n); err == nil {
			fmt.Printf("%s|%s|%s|%s\n", l.Name, l.Kind, l.Attacker, strings.Join(l.Targets, ","))
		}
	}
	return nil
}

func labCreate(args []string) error {
	if len(args) == 0 {
		return ui.Die("%s", labUsage)
	}
	kind, args := args[0], args[1:]
	k, ok := lab.KindByID(kind)
	if !ok {
		return ui.Die("unknown lab kind '%s' (vmgen lab kinds)", kind)
	}
	if !k.Ready {
		return ui.Die("the %s lab is not built yet; the cybersecurity lab is", k.Title)
	}
	name, attackerID, targetsArg, network := "", "kali", "", "private"
	ram, cpus, size := "", "2", ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", ui.Die("%s needs a value", a)
			}
			i++
			return args[i], nil
		}
		var err error
		switch a {
		case "--attacker":
			attackerID, err = next()
		case "--targets", "--target":
			targetsArg, err = next()
		case "--network":
			network, err = next()
		case "-r", "--ram":
			ram, err = next()
		case "-c", "--cpus":
			cpus, err = next()
		case "-s", "--size":
			size, err = next()
		default:
			if strings.HasPrefix(a, "-") || name != "" {
				return ui.Die("unexpected argument '%s'\n%s", a, labUsage)
			}
			name = a
		}
		if err != nil {
			return err
		}
	}
	base := registry.Base()
	if !lab.ValidName(name) {
		return ui.Die("lab name: lowercase letters, digits and hyphens, up to 25 (for example: sec)")
	}
	if lab.Exists(base, name) {
		return ui.Die("lab '%s' already exists (vmgen lab ls)", name)
	}
	at, ok := lab.AttackerByID(attackerID)
	if !ok {
		return ui.Die("unknown attacker '%s': use kali, parrot or fedora-security", attackerID)
	}
	targets, err := lab.ParseTargets(targetsArg)
	if err != nil {
		return ui.Die("%v (vmgen lab targets)", err)
	}
	if network != "private" && network != "simple" {
		return ui.Die("--network: private (own virtual network, the default) or simple (targets as containers on this computer)")
	}
	if ram == "" {
		ram = at.RAM
	}
	if size == "" {
		size = at.Size
	}
	l := &lab.Lab{Name: name, Kind: kind, Attacker: attackerID, Targets: targets, Net: network}
	if len(targets) == 0 {
		l.Net = "simple" // nothing to connect the attacker to
	}
	if l.Private() {
		if l.Idx, err = lab.FreeIndex(base); err != nil {
			return ui.Die("%v", err)
		}
	}
	if registry.NameError(base, l.AttackerVM()) != "" {
		return ui.Die("%s", registry.NameError(base, l.AttackerVM()))
	}
	needContainers := false
	for _, id := range targets {
		t, _ := lab.TargetByID(id)
		if !t.VM {
			needContainers = !l.Private()
		} else if registry.NameError(base, l.TargetVM(id)) != "" {
			return ui.Die("%s", registry.NameError(base, l.TargetVM(id)))
		}
	}
	if l.Private() && l.HasContainers() && registry.NameError(base, l.TargetsVM()) != "" {
		return ui.Die("%s", registry.NameError(base, l.TargetsVM()))
	}
	eng := ""
	if needContainers {
		if eng, err = box.Engine(); err != nil {
			return ui.Die("practice targets run as containers: %v", err)
		}
	}
	if need := lab.RAMNeededMB(attackerID, targets, l.Private()); need > 0 {
		ui.Info("this lab asks for about %.1f GB of memory while it runs", float64(need)/1024)
		if mem := hostMemMB(); mem > 0 && need > mem*3/4 {
			ui.Warn("that is more than three quarters of this computer's %.1f GB: leave out a target or lower -r", float64(mem)/1024)
		}
	}
	if l.Ports, err = lab.AllocPorts(base, targets, l.Private()); err != nil {
		return ui.Die("%v", err)
	}
	if err := l.Save(base); err != nil {
		return ui.Die("could not save the lab: %v", err)
	}
	fail := func(f string, a ...any) error {
		return ui.Die(f+" (partly built: vmgen lab rm -y %s)", append(a, name)...)
	}

	// the attacker machine
	ui.Info("creating the attacker machine %s (%s)", l.AttackerVM(), at.Title)
	cargs := []string{"-n", l.AttackerVM(), "-d", at.Image, "-r", ram, "-c", cpus, "-s", size, "-y"}
	if l.Private() {
		if err := os.MkdirAll(lab.Dir(base, name), 0o755); err != nil {
			return fail("%v", err)
		}
		if err := labSwitch(lab.Dir(base, name)); err != nil {
			return fail("%v", err)
		}
		cargs = append(cargs, "--nic", fmt.Sprintf("%s/sw.sock,%s", lab.Dir(base, name), l.AttackerMAC()))
	}
	if !at.Installer {
		script := filepath.Join(lab.Dir(base, name), "attacker-setup.sh")
		body := lab.FedoraScript
		if l.Private() {
			body = l.FedoraScriptPrivate()
		}
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			return fail("%v", err)
		}
		cargs = append(cargs, "-S", script)
	}
	if err := labCreateVM(cargs); err != nil {
		return fail("could not create the attacker: %v", err)
	}

	// the targets
	if l.Private() && l.HasContainers() {
		ui.Info("creating %s, the machine that runs the practice targets (the first boot installs docker and pulls their images: allow a few minutes)", l.TargetsVM())
		script := filepath.Join(lab.Dir(base, name), "targets-setup.sh")
		if err := os.WriteFile(script, []byte(l.TargetsScript()), 0o755); err != nil {
			return fail("%v", err)
		}
		cont := 0
		for _, id := range targets {
			if t, _ := lab.TargetByID(id); !t.VM {
				cont += t.MemMB
			}
		}
		targs := []string{"-n", l.TargetsVM(), "-d", "ubuntu:24.04", "-r", strconv.Itoa(lab.TargetsVMRAMGB(cont)) + "G", "-c", "2", "-s", "20G", "-S", script,
			"--nic", fmt.Sprintf("%s/sw.sock,%s", lab.Dir(base, name), l.TargetsMAC()), "-y"}
		for _, f := range l.Forwards() {
			targs = append(targs, "-f", f)
		}
		if err := labCreateVM(targs); err != nil {
			return fail("could not create the targets machine: %v", err)
		}
	}
	for _, id := range targets {
		t, _ := lab.TargetByID(id)
		if t.VM {
			ui.Info("creating %s", t.Title)
			vargs := []string{"-n", l.TargetVM(id), "-d", t.Image, "-r", strconv.Itoa(t.MemMB) + "M", "-c", "2", "-y"}
			if l.Private() {
				vargs = append(vargs, "--nic", fmt.Sprintf("%s/sw.sock,%s", lab.Dir(base, name), l.VMTargetMAC(id)))
			}
			if err := labCreateVM(vargs); err != nil {
				return fail("could not create %s: %v", t.Title, err)
			}
			continue
		}
		if l.Private() {
			continue // runs inside the targets machine
		}
		ui.Info("starting %s (the first time this downloads its image)", t.Title)
		_ = exec.Command(eng, "rm", "-f", l.Container(id)).Run()
		c := exec.Command(eng, l.RunArgs(t)...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return fail("could not start %s", t.Title)
		}
	}
	labInfo(base, l)
	return nil
}

// hostMemMB is this computer's memory in MB, or 0 if unknown.
func hostMemMB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				kb, _ := strconv.Atoi(f[1])
				return kb / 1024
			}
		}
	}
	return 0
}

func labInfo(base string, l *lab.Lab) error {
	at, _ := lab.AttackerByID(l.Attacker)
	astate, tstates := lab.States(base, l)
	netword := "targets run as containers on this computer"
	if l.Private() {
		netword = fmt.Sprintf("private network 10.88.%d.0/24", l.Idx)
	}
	fmt.Printf("lab %s (%s, %s)\n", l.Name, l.Kind, netword)
	fmt.Printf("  attacker  %s  %s  [%s]\n", l.AttackerVM(), at.Title, astate)
	if at.Installer {
		fmt.Printf("            first time only: open the machine's Console (vmgen serve, then Machines) and run the installer, then: vmgen eject %s\n", l.AttackerVM())
	}
	if l.Private() {
		if at.Installer {
			fmt.Printf("            then give it its address on the lab network (run this inside it):\n              %s\n", l.AttackerNetCmd())
		} else {
			fmt.Printf("            address on the lab network: %s (set up automatically)\n", l.AttackerIP())
		}
	}
	for _, id := range l.Targets {
		t, _ := lab.TargetByID(id)
		addr := ""
		if l.Private() {
			addr = "  " + l.TargetIP(id)
		}
		fmt.Printf("  target    %s%s  [%s]\n", t.Title, addr, tstates[id])
		for _, p := range t.Ports {
			hp := l.HostPort(id, p.Container)
			switch {
			case l.Private() && hp > 0:
				fmt.Printf("            %-18s from the attacker: %-18s on this computer: %s\n", p.Note, fmt.Sprintf("%s:%d", l.TargetIP(id), p.Container), lab.FromHost(hp))
			case l.Private():
				fmt.Printf("            %-18s from the attacker: %s:%d\n", p.Note, l.TargetIP(id), p.Container)
			case hp > 0:
				fmt.Printf("            %-18s on this computer: %-18s from the attacker: %s\n", p.Note, lab.FromHost(hp), lab.FromAttacker(hp))
			}
		}
		if t.VM && l.Private() {
			fmt.Printf("            after installing Windows, give it the address %s/24 (no gateway needed)\n", l.TargetIP(id))
		}
		if t.Start != "" {
			fmt.Printf("            start here: %s\n", t.Start)
		}
	}
	if len(l.Targets) == 0 {
		fmt.Println("  no targets yet: make a new lab with --targets (vmgen lab targets)")
	}
	if l.Private() {
		fmt.Println("  The targets are only reachable from the attacker and from this computer's web links; nothing is open to your network.")
	} else {
		fmt.Println("  Only attack machines in your own lab. Targets are published on this computer only (127.0.0.1).")
	}
	return nil
}

// labVMs are the machines of a lab, attacker first.
func labVMs(l *lab.Lab) []string {
	vms := []string{l.AttackerVM()}
	if l.Private() && l.HasContainers() {
		vms = append(vms, l.TargetsVM())
	}
	return append(vms, vmTargets(l)...)
}

func labStart(base string, l *lab.Lab) error {
	if l.Private() {
		if err := labSwitch(lab.Dir(base, l.Name)); err != nil {
			return ui.Die("%v", err)
		}
		// targets first, so they are up when the attacker is
		vms := labVMs(l)
		for i := len(vms) - 1; i >= 0; i-- {
			if err := labStartVM([]string{vms[i]}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := labStartVM([]string{l.AttackerVM()}); err != nil {
		return err
	}
	eng, _ := box.Engine()
	for _, id := range l.Targets {
		t, _ := lab.TargetByID(id)
		if t.VM {
			if err := labStartVM([]string{l.TargetVM(id)}); err != nil {
				return err
			}
			continue
		}
		if eng == "" {
			return ui.Die("no container engine to start %s", t.Title)
		}
		if out, err := exec.Command(eng, "start", l.Container(id)).CombinedOutput(); err != nil {
			return ui.Die("could not start %s: %s", t.Title, strings.TrimSpace(string(out)))
		}
		ui.OK("%s started", t.Title)
	}
	return nil
}

func labStop(base string, l *lab.Lab) error {
	if l.Private() {
		for _, vm := range labVMs(l) {
			_ = labStopVM([]string{vm})
		}
		labSwitchDown(lab.Dir(base, l.Name))
		return nil
	}
	eng, _ := box.Engine()
	for _, id := range l.Targets {
		t, _ := lab.TargetByID(id)
		if t.VM {
			_ = labStopVM([]string{l.TargetVM(id)})
		} else if eng != "" {
			_ = exec.Command(eng, "stop", "-t", "5", l.Container(id)).Run()
			ui.OK("%s stopped", t.Title)
		}
	}
	return labStopVM([]string{l.AttackerVM()})
}

func labRm(args []string) error {
	yes := false
	var rest []string
	for _, a := range args {
		if a == "-y" || a == "--yes" {
			yes = true
		} else {
			rest = append(rest, a)
		}
	}
	if len(rest) == 0 {
		return ui.Die("which lab? (vmgen lab ls)")
	}
	base := registry.Base()
	name := rest[0]
	l, err := lab.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}
	if !yes {
		fmt.Printf("This deletes the lab %s: its attacker machine, its VM targets and its containers.\n", name)
		fmt.Print("Type the lab name to confirm: ")
		var got string
		fmt.Scanln(&got)
		if got != name {
			return ui.Die("cancelled")
		}
	}
	if eng, err := box.Engine(); err == nil && !l.Private() {
		for _, id := range l.Targets {
			if t, _ := lab.TargetByID(id); !t.VM {
				_ = exec.Command(eng, "rm", "-f", l.Container(id)).Run()
			}
		}
	}
	for _, vm := range labVMs(l) {
		if _, err := registry.Load(base, vm); err == nil {
			_ = labStopVM([]string{vm})
			time.Sleep(500 * time.Millisecond)
			if err := labRmVM([]string{"-y", vm}); err != nil {
				return err
			}
		}
	}
	labSwitchDown(lab.Dir(base, name))
	if err := os.RemoveAll(lab.Dir(base, name)); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("lab %s removed", name)
	return nil
}

func vmTargets(l *lab.Lab) []string {
	var out []string
	for _, id := range l.Targets {
		if t, _ := lab.TargetByID(id); t.VM {
			out = append(out, l.TargetVM(id))
		}
	}
	return out
}
