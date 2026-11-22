package declare

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"vmgen/internal/box"
	"vmgen/internal/hub"
	"vmgen/internal/mvm"
	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/space"
	"vmgen/internal/vminfo"
)

type VMPlanOps struct {
	Resize     map[string]any `json:"resize,omitempty"`
	ForwardAdd []string       `json:"forward_add,omitempty"`
	ForwardRm  []string       `json:"forward_rm,omitempty"`
	ShareAdd   []ShareSpec    `json:"share_add,omitempty"`
	ShareRm    []string       `json:"share_rm,omitempty"`
	Idle       *int           `json:"idle,omitempty"`
	AutoFwd    *string        `json:"auto_forward,omitempty"`
	Adopt      bool           `json:"adopt,omitempty"`
	Start      bool           `json:"start,omitempty"`
	Stop       bool           `json:"stop,omitempty"`
	NeedsStop  bool           `json:"needs_stop,omitempty"`
	Running    bool           `json:"running,omitempty"`
}

type VMPlan struct {
	Name       string    `json:"name"`
	Action     string    `json:"action"` // create, update, replace, none
	Changes    []string  `json:"changes"`
	Blockers   []string  `json:"blockers"`
	Ops        VMPlanOps `json:"ops"`
	CreateArgs []string  `json:"create_args,omitempty"`
	KeepData   bool      `json:"keep_data,omitempty"`
}

type EnvPlan struct {
	Kind     string     `json:"kind"`
	Name     string     `json:"name"`
	Action   string     `json:"action"`
	Changes  []string   `json:"changes"`
	Cmds     [][]string `json:"cmds"`
	Blockers []string   `json:"blockers"`
}

type SpacePlan struct {
	Name   string     `json:"name"`
	Action string     `json:"action"`
	Cmds   [][]string `json:"cmds"`
	Notes  []string   `json:"notes"`
}

type PlanResult struct {
	Errors    []string    `json:"errors"`
	VMs       []VMPlan    `json:"vms"`
	Envs      []EnvPlan   `json:"envs"`
	Spaces    []SpacePlan `json:"spaces"`
	Prune     []string    `json:"prune"`
	Kept      []string    `json:"kept"`
	Unmanaged []string    `json:"unmanaged"`
	Text      string      `json:"text"`
}

var fpLabels = map[string]string{
	"image": "image/release", "user": "user", "key": "ssh key", "packages": "packages",
	"cockpit": "cockpit", "scripts": "scripts", "env": "script variables",
	"data": "data disk (added or removed)",
}

func parseFingerprint(s string) map[string]string {
	res := make(map[string]string)
	for _, p := range strings.Split(s, ",") {
		if parts := strings.SplitN(p, ":", 2); len(parts) == 2 {
			res[parts[0]] = parts[1]
		}
	}
	return res
}

func makeCreateArgs(s *VMSpec, specPath string) []string {
	a := []string{"-n", s.Name}
	if s.Distro != "" {
		a = append(a, "-d", s.Image)
	} else {
		a = append(a, "-i", s.ImageURL)
	}
	a = append(a, "-c", fmt.Sprint(s.CPUs), "-r", s.RAM, "-s", s.Disk)
	if s.Kind == "cloud" {
		a = append(a, "-u", s.User)
	}
	if s.Key != "" {
		a = append(a, "-k", s.Key)
	}
	if len(s.Packages) > 0 {
		a = append(a, "-e", strings.Join(s.Packages, " "))
	}
	if s.Cockpit {
		a = append(a, "--cockpit")
	}
	if s.DataDisk != "" {
		a = append(a, "--data-disk", s.DataDisk)
	}
	if s.Idle > 0 {
		a = append(a, "--idle", fmt.Sprint(s.Idle))
	}
	if s.AutoForward {
		a = append(a, "--auto-forward")
	}
	for _, f := range s.Forwards {
		a = append(a, "-f", f)
	}
	for _, p := range s.Scripts {
		a = append(a, "--script", p)
	}
	for k, v := range s.Env {
		a = append(a, "--env", fmt.Sprintf("%s=%s", k, v))
	}
	a = append(a, "--managed", specPath, "--spec-hash", s.Fingerprint, "-y")
	return a
}

func planOneVM(s *VMSpec, a *vminfo.Info, specPath string) VMPlan {
	plan := VMPlan{
		Name:     s.Name,
		Action:   "none",
		Changes:  []string{},
		Blockers: []string{},
		Ops:      VMPlanOps{Resize: make(map[string]any)},
	}

	if a == nil {
		plan.Action = "create"
		plan.CreateArgs = makeCreateArgs(s, specPath)
		var bits []string
		bits = append(bits, s.Image)
		resStr := fmt.Sprintf("%d CPU / %s / %s", s.CPUs, s.RAM, s.Disk)
		if s.DataDisk != "" {
			resStr += fmt.Sprintf(" + %s data", s.DataDisk)
		}
		bits = append(bits, resStr)
		if len(s.WantForwards) > 0 {
			bits = append(bits, "forwards "+strings.Join(s.WantForwards, " "))
		}
		if len(s.Scripts) > 0 {
			bits = append(bits, fmt.Sprintf("%d script(s)", len(s.Scripts)))
		}
		if len(s.Shares) > 0 {
			bits = append(bits, fmt.Sprintf("%d shared folder(s)", len(s.Shares)))
		}
		plan.Changes = []string{strings.Join(bits, ", ")}
		plan.Ops = VMPlanOps{Running: s.Running}
		return plan
	}

	if a.Managed != nil && *a.Managed != "" && *a.Managed != specPath {
		plan.Blockers = append(plan.Blockers, fmt.Sprintf("managed by another file (%s); remove it there first or use a different name", *a.Managed))
		return plan
	}

	running := a.State == "running"
	var ch []string

	// Check fingerprint / first-boot settings
	oldFp := parseFingerprint(optStrVal(a.SpecHash))
	if len(oldFp) > 0 {
		if _, ok := oldFp["data"]; !ok {
			oldFp["data"] = Short(false)
		}
		newFp := parseFingerprint(s.Fingerprint)
		var diff []string
		for k, v := range newFp {
			if oldFp[k] != v {
				lbl := fpLabels[k]
				if lbl == "" {
					lbl = k
				}
				diff = append(diff, lbl)
			}
		}
		if len(diff) > 0 {
			sort.Strings(diff)
			plan.Action = "replace"
			plan.Blockers = append(plan.Blockers, "replace")
			createArgs := makeCreateArgs(s, specPath)
			if s.DataDisk != "" {
				createArgs = append(createArgs, "--reuse-data")
			}
			plan.CreateArgs = createArgs
			plan.KeepData = a.DataDisk != nil && *a.DataDisk != ""
			if plan.KeepData {
				plan.Changes = []string{fmt.Sprintf("%s changed (first-boot settings): the VM is rebuilt from its image; the data disk (/data) is kept, the rest of its disk is lost", strings.Join(diff, ", "))}
			} else {
				plan.Changes = []string{fmt.Sprintf("%s changed (first-boot settings): the VM must be recreated, which deletes its data", strings.Join(diff, ", "))}
			}
			plan.Ops = VMPlanOps{Running: s.Running}
			return plan
		}
	}

	if a.Managed == nil || *a.Managed == "" {
		plan.Ops.Adopt = true
		extra := ""
		if len(oldFp) == 0 {
			extra = "; first-boot settings are not checked for VMs made by hand"
		}
		ch = append(ch, "adopt (this VM is now managed by the file)"+extra)
	}

	// Resources: cpus, ram, disk
	actCPUs := 0
	switch v := a.CPUs.(type) {
	case int:
		actCPUs = v
	case float64:
		actCPUs = int(v)
	default:
		actCPUs, _ = strconv.Atoi(fmt.Sprint(v))
	}
	if actCPUs != s.CPUs {
		plan.Ops.Resize["cpus"] = s.CPUs
		ch = append(ch, fmt.Sprintf("cpus %d -> %d", actCPUs, s.CPUs))
	}

	if ToMB(a.RAM) != ToMB(s.RAM) {
		plan.Ops.Resize["ram"] = s.RAM
		ch = append(ch, fmt.Sprintf("ram %s -> %s", a.RAM, s.RAM))
	}

	if ToMB(s.Disk) > ToMB(a.Disk) {
		plan.Ops.Resize["disk"] = s.Disk
		ch = append(ch, fmt.Sprintf("disk %s -> %s", a.Disk, s.Disk))
	} else if ToMB(s.Disk) < ToMB(a.Disk) {
		plan.Blockers = append(plan.Blockers, fmt.Sprintf("disk cannot shrink (now %s, file says %s)", a.Disk, s.Disk))
	}

	// Idle
	actIdle := 0
	if a.IdleMinutes != nil {
		actIdle, _ = strconv.Atoi(fmt.Sprint(a.IdleMinutes))
	}
	if actIdle != s.Idle {
		plan.Ops.Idle = &s.Idle
		idleFrom := "never"
		if actIdle > 0 {
			idleFrom = fmt.Sprint(actIdle)
		}
		idleTo := "never"
		unit := ""
		if s.Idle > 0 {
			idleTo = fmt.Sprint(s.Idle)
			unit = " min"
		}
		ch = append(ch, fmt.Sprintf("idle stop %s -> %s%s", idleFrom, idleTo, unit))
	}

	// Auto forward
	if a.AutoForward != s.AutoForward {
		mode := "off"
		if s.AutoForward {
			mode = "on"
		}
		plan.Ops.AutoFwd = &mode
		ch = append(ch, fmt.Sprintf("auto port forwarding %s", mode))
	}

	// Data disk growth
	if s.DataDisk != "" && a.DataDisk != nil && *a.DataDisk != "" {
		if ToMB(s.DataDisk) > ToMB(*a.DataDisk) {
			plan.Ops.Resize["data"] = s.DataDisk
			ch = append(ch, fmt.Sprintf("data disk %s -> %s", *a.DataDisk, s.DataDisk))
		} else if ToMB(s.DataDisk) < ToMB(*a.DataDisk) {
			plan.Blockers = append(plan.Blockers, fmt.Sprintf("data disk cannot shrink (now %s, file says %s)", *a.DataDisk, s.DataDisk))
		}
	}

	// Forwards
	haveFwds := make(map[string]bool)
	for _, f := range a.Forwards {
		haveFwds[fmt.Sprintf("%d:%d", f.Host, f.Guest)] = true
	}
	wantFwds := make(map[string]bool)
	for _, f := range s.WantForwards {
		wantFwds[f] = true
	}

	for f := range haveFwds {
		if !wantFwds[f] {
			hp := strings.Split(f, ":")[0]
			plan.Ops.ForwardRm = append(plan.Ops.ForwardRm, hp)
			ch = append(ch, fmt.Sprintf("-forward %s", f))
		}
	}
	for _, f := range s.WantForwards {
		if !haveFwds[f] {
			plan.Ops.ForwardAdd = append(plan.Ops.ForwardAdd, f)
			ch = append(ch, fmt.Sprintf("+forward %s", f))
		}
	}

	// Shares
	curShares := make(map[string]vminfo.Share)
	for _, sh := range a.Shares {
		curShares[sh.HostPath] = sh
	}
	keepShares := make(map[string]bool)
	for _, sh := range s.Shares {
		c, exists := curShares[sh.Host]
		if exists && c.ReadOnly == sh.RO && (sh.Guest == "" || c.GuestPath == sh.Guest) {
			keepShares[sh.Host] = true
		}
	}
	for host, c := range curShares {
		if !keepShares[host] {
			plan.Ops.ShareRm = append(plan.Ops.ShareRm, c.Tag)
			ch = append(ch, fmt.Sprintf("-share %s", host))
		}
	}
	for _, sh := range s.Shares {
		if !keepShares[sh.Host] {
			plan.Ops.ShareAdd = append(plan.Ops.ShareAdd, sh)
			desc := fmt.Sprintf("+share %s", sh.Host)
			if sh.Guest != "" {
				desc += fmt.Sprintf(" at %s", sh.Guest)
			}
			if sh.RO {
				desc += " (read only)"
			}
			ch = append(ch, desc)
		}
	}

	restart := len(plan.Ops.Resize) > 0 || len(plan.Ops.ForwardAdd) > 0 || len(plan.Ops.ForwardRm) > 0 || len(plan.Ops.ShareAdd) > 0 || len(plan.Ops.ShareRm) > 0
	if restart && running {
		plan.Ops.NeedsStop = true
		ch = append(ch, "restarts the VM")
	}

	// Power state
	if s.Running && (!running || plan.Ops.NeedsStop) {
		plan.Ops.Start = true
		if !running {
			ch = append(ch, "start")
		}
	}
	if !s.Running && running {
		plan.Ops.Stop = true
		ch = append(ch, "stop")
	}
	if plan.Ops.NeedsStop && !s.Running {
		plan.Ops.Start = false
	}

	if len(ch) > 0 {
		plan.Action = "update"
	}
	plan.Changes = ch
	return plan
}

func optStrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Plan computes the diff between a spec file and actual system state.
func Plan(specPath string, prune bool, only string) (*PlanResult, []string) {
	doc, errs := LoadDoc(specPath)
	if len(errs) > 0 {
		return &PlanResult{Errors: errs}, errs
	}

	base := registry.Base()
	r := runner.Real{}

	// Query actual VMs
	var actualVMs []vminfo.Info
	byName := make(map[string]vminfo.Info)
	for _, n := range registry.Names(base) {
		if m, err := registry.Load(base, n); err == nil {
			info := vminfo.Build(r, base, m)
			actualVMs = append(actualVMs, info)
			byName[n] = info
		}
	}

	declaredVMNames := make(map[string]bool)
	var vmPlans []VMPlan

	var sortedNames []string
	for n := range doc.VM {
		sortedNames = append(sortedNames, n)
	}
	sort.Strings(sortedNames)

	for _, n := range sortedNames {
		s := doc.VM[n]
		if only != "" && s.Name != only {
			continue
		}
		declaredVMNames[s.Name] = true
		var actPtr *vminfo.Info
		if a, ok := byName[s.Name]; ok {
			actPtr = &a
		}
		vmPlans = append(vmPlans, planOneVM(&s, actPtr, specPath))
	}

	var pr, unm []string
	if only == "" {
		for _, a := range actualVMs {
			if declaredVMNames[a.Name] {
				continue
			}
			if a.Managed != nil && *a.Managed == specPath {
				pr = append(pr, a.Name)
			} else {
				unm = append(unm, a.Name)
			}
		}
	}
	sort.Strings(pr)
	sort.Strings(unm)

	// Plan spaces
	spacePlans := planSpaces(doc, base)

	// Plan envs: box, container, machine, mvm
	var envPlans []EnvPlan
	if only == "" {
		envPlans = planEnvs(doc, base)
	}

	prunedList := pr
	var keptList []string
	if !prune {
		keptList = pr
		prunedList = nil
	}

	res := &PlanResult{
		Errors:    []string{},
		VMs:       vmPlans,
		Envs:      envPlans,
		Spaces:    spacePlans,
		Prune:     prunedList,
		Kept:      keptList,
		Unmanaged: unm,
	}

	res.Text = RenderPlan(specPath, vmPlans, pr, unm, prune, envPlans, spacePlans)
	return res, nil
}

func planSpaces(doc *Doc, base string) []SpacePlan {
	var plans []SpacePlan
	actualSpaces := make(map[string]*space.Space)
	for _, n := range space.Names(base) {
		if sp, err := space.Load(base, n); err == nil {
			actualSpaces[n] = sp
		}
	}

	var sortedNames []string
	for n := range doc.Space {
		sortedNames = append(sortedNames, n)
	}
	sort.Strings(sortedNames)

	for _, name := range sortedNames {
		s := doc.Space[name]
		cur := actualSpaces[name]

		if cur == nil {
			cmd := []string{"space", "create", s.Folder, "-n", name, "-d", s.Distro, "--no-spec"}
			if len(s.Tools) > 0 {
				cmd = append(cmd, "-t", strings.Join(s.Tools, ","))
			}
			if len(s.Packages) > 0 {
				cmd = append(cmd, "-p", strings.Join(s.Packages, " "))
			}
			if len(s.Extensions) > 0 {
				cmd = append(cmd, "-x", strings.Join(s.Extensions, ","))
			}
			if len(s.Services) > 0 {
				cmd = append(cmd, "--services", strings.Join(s.Services, ","))
			}
			if len(s.Ports) > 0 {
				cmd = append(cmd, "--ports", strings.Join(s.Ports, ","))
			}
			if s.Display != "" {
				cmd = append(cmd, "--display", s.Display)
			}
			if s.Autostart {
				cmd = append(cmd, "--autostart")
			}
			if s.Dotfiles != "" {
				cmd = append(cmd, "--dotfiles", s.Dotfiles)
			}
			plans = append(plans, SpacePlan{
				Name:   name,
				Action: "create",
				Cmds:   [][]string{cmd},
			})
			continue
		}

		var cmds [][]string
		var notes []string

		curPkgs := strings.Fields(cur.Packages)
		var missingPkgs []string
		for _, p := range s.Packages {
			found := false
			for _, cp := range curPkgs {
				if cp == p {
					found = true
					break
				}
			}
			if !found {
				missingPkgs = append(missingPkgs, p)
			}
		}
		if len(missingPkgs) > 0 {
			cmds = append(cmds, append([]string{"space", "pkg", "add", name}, missingPkgs...))
		}

		curExts := strings.Fields(cur.Extensions)
		var missingExts []string
		for _, e := range s.Extensions {
			found := false
			for _, ce := range curExts {
				if ce == e {
					found = true
					break
				}
			}
			if !found {
				missingExts = append(missingExts, e)
			}
		}
		if len(missingExts) > 0 {
			cmds = append(cmds, append([]string{"space", "ext", "add", name}, missingExts...))
		}

		curPorts := strings.Fields(cur.Ports)
		for _, p := range s.Ports {
			found := false
			for _, cp := range curPorts {
				if cp == p {
					found = true
					break
				}
			}
			if !found {
				cmds = append(cmds, []string{"space", "ports", name, "add", p})
			}
		}

		act := "none"
		if len(cmds) > 0 {
			act = "update"
		}
		plans = append(plans, SpacePlan{
			Name:   name,
			Action: act,
			Cmds:   cmds,
			Notes:  notes,
		})
	}
	return plans
}

func planEnvs(doc *Doc, base string) []EnvPlan {
	var plans []EnvPlan

	// Box
	boxes, _ := box.ListRows("distrobox")
	boxMap := make(map[string]box.ContainerRow)
	for _, b := range boxes {
		boxMap[b.Name] = b
	}
	var boxNames []string
	for n := range doc.Box {
		boxNames = append(boxNames, n)
	}
	sort.Strings(boxNames)
	for _, name := range boxNames {
		s := doc.Box[name]
		if cur, exists := boxMap[name]; !exists {
			cmd := []string{"box", "create", name, "-i", s.Image}
			if s.Init {
				cmd = append(cmd, "--init")
			}
			if s.Isolated {
				cmd = append(cmd, "--isolated")
			}
			if len(s.Packages) > 0 {
				cmd = append(cmd, "--pkg", strings.Join(s.Packages, " "))
			}
			cmds := [][]string{cmd}
			if s.Running != nil && !*s.Running {
				cmds = append(cmds, []string{"box", "stop", name})
			}
			plans = append(plans, EnvPlan{
				Kind:    "box",
				Name:    name,
				Action:  "create",
				Changes: []string{s.Image},
				Cmds:    cmds,
			})
		} else {
			var ch []string
			var cmds [][]string
			if s.Running != nil {
				if *s.Running && cur.State != "running" {
					ch = append(ch, "start")
					cmds = append(cmds, []string{"box", "start", name})
				} else if !*s.Running && cur.State == "running" {
					ch = append(ch, "stop")
					cmds = append(cmds, []string{"box", "stop", name})
				}
			}
			act := "none"
			if len(ch) > 0 {
				act = "update"
			}
			plans = append(plans, EnvPlan{
				Kind:    "box",
				Name:    name,
				Action:  act,
				Changes: ch,
				Cmds:    cmds,
			})
		}
	}

	// Container
	ctrs, _ := box.ListRows("vmgen")
	ctrMap := make(map[string]box.ContainerRow)
	for _, c := range ctrs {
		ctrMap[c.Name] = c
	}
	var ctrNames []string
	for n := range doc.Container {
		ctrNames = append(ctrNames, n)
	}
	sort.Strings(ctrNames)
	for _, name := range ctrNames {
		s := doc.Container[name]
		if cur, exists := ctrMap[name]; !exists {
			cmd := []string{"container", "run", name, s.Image}
			for _, p := range s.Ports {
				cmd = append(cmd, "-p", p)
			}
			for k, v := range s.Env {
				cmd = append(cmd, "-e", fmt.Sprintf("%s=%s", k, v))
			}
			for _, v := range s.Volumes {
				cmd = append(cmd, "-v", v)
			}
			if s.Restart {
				cmd = append(cmd, "--restart")
			}
			cmds := [][]string{cmd}
			if s.Running != nil && !*s.Running {
				cmds = append(cmds, []string{"container", "stop", name})
			}
			plans = append(plans, EnvPlan{
				Kind:    "container",
				Name:    name,
				Action:  "create",
				Changes: []string{s.Image},
				Cmds:    cmds,
			})
		} else {
			var ch []string
			var cmds [][]string
			if s.Running != nil {
				if *s.Running && cur.State != "running" {
					ch = append(ch, "start")
					cmds = append(cmds, []string{"container", "start", name})
				} else if !*s.Running && cur.State == "running" {
					ch = append(ch, "stop")
					cmds = append(cmds, []string{"container", "stop", name})
				}
			}
			act := "none"
			if len(ch) > 0 {
				act = "update"
			}
			plans = append(plans, EnvPlan{
				Kind:    "container",
				Name:    name,
				Action:  act,
				Changes: ch,
				Cmds:    cmds,
			})
		}
	}

	// Machine
	machs, _ := hub.MachineList(base, "hub")
	machMap := make(map[string]hub.Machine)
	for _, m := range machs {
		machMap[m.Name] = m
	}
	var machNames []string
	for n := range doc.Machine {
		machNames = append(machNames, n)
	}
	sort.Strings(machNames)
	for _, name := range machNames {
		s := doc.Machine[name]
		if cur, exists := machMap[name]; !exists {
			cmd := []string{"machine", "create", name, "-d", s.Distro}
			if s.Hub != "" {
				cmd = append(cmd, "--hub", s.Hub)
			}
			if s.User != "" {
				cmd = append(cmd, "-u", s.User)
			}
			if len(s.Packages) > 0 {
				cmd = append(cmd, "-e", strings.Join(s.Packages, " "))
			}
			cmds := [][]string{cmd}
			if s.Running != nil && !*s.Running {
				stopCmd := []string{"machine", "stop", name}
				if s.Hub != "" {
					stopCmd = append(stopCmd, "--hub", s.Hub)
				}
				cmds = append(cmds, stopCmd)
			}
			plans = append(plans, EnvPlan{
				Kind:    "machine",
				Name:    name,
				Action:  "create",
				Changes: []string{s.Distro},
				Cmds:    cmds,
			})
		} else {
			var ch []string
			var cmds [][]string
			hubArgs := []string{}
			if s.Hub != "" {
				hubArgs = append(hubArgs, "--hub", s.Hub)
			}
			if s.Running != nil {
				if *s.Running && cur.State != "running" {
					ch = append(ch, "start")
					cmds = append(cmds, append([]string{"machine", "start", name}, hubArgs...))
				} else if !*s.Running && cur.State == "running" {
					ch = append(ch, "stop")
					cmds = append(cmds, append([]string{"machine", "stop", name}, hubArgs...))
				}
			}
			act := "none"
			if len(ch) > 0 {
				act = "update"
			}
			plans = append(plans, EnvPlan{
				Kind:    "machine",
				Name:    name,
				Action:  act,
				Changes: ch,
				Cmds:    cmds,
			})
		}
	}

	// MVM
	var mvmNames []string
	for n := range doc.MVM {
		mvmNames = append(mvmNames, n)
	}
	sort.Strings(mvmNames)
	for _, name := range mvmNames {
		s := doc.MVM[name]
		if !mvm.Exists(name) {
			cmd := []string{"mvm", "create", name, "-i", s.Image, "-c", fmt.Sprint(s.CPUs), "-r", s.RAM, "-s", s.Disk}
			cmds := [][]string{cmd}
			if s.Running != nil && *s.Running {
				cmds = append(cmds, []string{"mvm", "start", name})
			}
			plans = append(plans, EnvPlan{
				Kind:    "mvm",
				Name:    name,
				Action:  "create",
				Changes: []string{s.Image},
				Cmds:    cmds,
			})
		} else {
			var ch []string
			var cmds [][]string
			st := mvm.State(name)
			if s.Running != nil {
				if *s.Running && st != "running" {
					ch = append(ch, "start")
					cmds = append(cmds, []string{"mvm", "start", name})
				} else if !*s.Running && st == "running" {
					ch = append(ch, "stop")
					cmds = append(cmds, []string{"mvm", "stop", name})
				}
			}
			act := "none"
			if len(ch) > 0 {
				act = "update"
			}
			plans = append(plans, EnvPlan{
				Kind:    "mvm",
				Name:    name,
				Action:  act,
				Changes: ch,
				Cmds:    cmds,
			})
		}
	}

	return plans
}

// RenderPlan builds the human-readable text preview of the plan.
func RenderPlan(specPath string, entries []VMPlan, pr, unm []string, prune bool, eentries []EnvPlan, spaces []SpacePlan) string {
	var lines []string
	lines = append(lines, fmt.Sprintf("vmgen plan for %s", filepath.Base(specPath)))

	counts := map[string]int{"create": 0, "update": 0, "replace": 0, "delete": 0}

	w := 4
	for _, e := range entries {
		if len(e.Name) > w {
			w = len(e.Name)
		}
	}
	for _, x := range pr {
		if len(x) > w {
			w = len(x)
		}
	}
	for _, x := range unm {
		if len(x) > w {
			w = len(x)
		}
	}
	for _, e := range eentries {
		tag := fmt.Sprintf("%s.%s", e.Kind, e.Name)
		if len(tag) > w {
			w = len(tag)
		}
	}
	for _, s := range spaces {
		tag := fmt.Sprintf("space.%s", s.Name)
		if len(tag) > w {
			w = len(tag)
		}
	}

	for _, e := range entries {
		sym := " "
		lbl := "no changes"
		switch e.Action {
		case "create":
			sym = "+"
			lbl = "create"
		case "update":
			sym = "~"
			lbl = "update"
		case "replace":
			sym = "-/+"
			lbl = "REPLACE"
		}
		chStr := ""
		if len(e.Changes) > 0 {
			chStr = ": " + strings.Join(e.Changes, "; ")
		}
		lines = append(lines, fmt.Sprintf("  %-3s %-*s  %s%s", sym, w, e.Name, lbl, chStr))
		for _, b := range e.Blockers {
			if b != "replace" {
				lines = append(lines, fmt.Sprintf("      ! %s", b))
			}
		}
		counts[e.Action]++
	}

	for _, e := range eentries {
		sym := " "
		lbl := "no changes"
		switch e.Action {
		case "create":
			sym = "+"
			lbl = "create"
		case "update":
			sym = "~"
			lbl = "update"
		case "replace":
			sym = "-/+"
			lbl = "REPLACE"
		}
		tag := fmt.Sprintf("%s.%s", e.Kind, e.Name)
		chStr := ""
		if len(e.Changes) > 0 {
			chStr = ": " + strings.Join(e.Changes, "; ")
		}
		lines = append(lines, fmt.Sprintf("  %-3s %-*s  %s%s", sym, w, tag, lbl, chStr))
		counts[e.Action]++
	}

	for _, s := range spaces {
		sym := " "
		lbl := "matches"
		if s.Action == "create" {
			sym = "+"
			lbl = "create"
		} else if s.Action == "update" {
			sym = "~"
			lbl = "update"
		}
		tag := fmt.Sprintf("space.%s", s.Name)
		lines = append(lines, fmt.Sprintf("  %-3s %-*s  %s", sym, w, tag, lbl))
		for _, n := range s.Notes {
			lines = append(lines, fmt.Sprintf("      ! %s", n))
		}
		if s.Action != "none" {
			counts[s.Action]++
		}
	}

	for _, x := range pr {
		sym := "?"
		msg := "not in the file (created by this file; --prune deletes it)"
		if prune {
			sym = "-"
			msg = "delete: not in the file (it was created by this file)"
			counts["delete"]++
		}
		lines = append(lines, fmt.Sprintf("  %-3s %-*s  %s", sym, w, x, msg))
	}

	for _, x := range unm {
		lines = append(lines, fmt.Sprintf("  ?   %-*s  not in the file (made by hand: left alone)", w, x))
	}

	lines = append(lines, fmt.Sprintf("Summary: %d to create, %d to update, %d to replace, %d to delete",
		counts["create"], counts["update"], counts["replace"], counts["delete"]))

	return strings.Join(lines, "\n")
}
