package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/hub"
	"vmgen/internal/kernel"
	"vmgen/internal/mcu"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/sshconf"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func cmdSpace(args []string) error {
	if len(args) == 0 {
		return cmdSpaceLs(nil)
	}

	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "ls", "list":
		return cmdSpaceLs(subArgs)
	case "warm":
		// Build the shared base now, so the first real space is as fast as the later ones.
		return cmdSpaceCreate(append([]string{"--base-only", "-y", "-n", "warm"}, subArgs...))
	case "snapshot", "snap", "snapshots", "snaps", "rollback", "snapshot-rm", "snap-rm":
		return cmdSpaceSnap(sub, subArgs)
	case "profiles":
		for _, p := range space.Profiles() {
			fmt.Printf("%-8s %s\n", p.Name, p.Desc)
		}
		return nil
	case "start":
		return cmdSpaceStart(subArgs)
	case "url":
		return cmdSpaceURL(subArgs)
	case "stop":
		return cmdSpaceStop(subArgs)
	case "shell", "ssh", "enter":
		return cmdSpaceShell(subArgs)
	case "rm", "remove", "delete":
		return cmdSpaceRm(subArgs)
	case "tools":
		return cmdSpaceTools(subArgs)
	case "upgrade":
		return cmdSpaceUpgrade(subArgs)
	case "editor":
		return cmdSpaceEditor(subArgs)
	case "pkg":
		return cmdSpacePkg(subArgs)
	case "ext":
		return cmdSpaceExt(subArgs)
	case "ports":
		return cmdSpacePorts(subArgs)
	case "zed":
		return cmdSpaceZed(subArgs)
	case "vscode", "code":
		return cmdSpaceVSCode(subArgs)
	case "open":
		return cmdSpaceOpen(subArgs)
	case "create", "new":
		if len(subArgs) == 0 && ui.IsTerminal() { // no folder, no options: ask
			return cmdSpaceWizard(nil)
		}
		return cmdSpaceCreate(subArgs)
	case "wizard":
		return cmdSpaceWizard(subArgs)
	case "add":
		return cmdSpaceAdd(subArgs)
	default:
		if ok, err := cmdSpacePlus(sub, subArgs); ok {
			return err
		}
		if ok, err := cmdSpaceMore(sub, subArgs); ok {
			return err
		}
		return ui.Die("usage: vmgen space ls|start|stop|shell|ssh|enter|rm|snapshot|snapshots|rollback|warm|profiles|wizard|add|tools|upgrade|editor|pkg|ext|ports|zed|vscode|open|create|agents|git|svc|env|display|kube|gui|backup|backups|restore|resume|rebuild|repair|autostart [NAME]")
	}
}

type spaceJSON struct {
	Name       string `json:"name"`
	Folder     string `json:"folder"`
	Distro     string `json:"distro"`
	Hub        string `json:"hub"`
	Machine    string `json:"machine"`
	Port       int    `json:"port"`
	Tools      string `json:"tools"`
	Packages   string `json:"packages"`
	Extensions string `json:"extensions"`
	State      string `json:"state"`
	Services   string `json:"services"`
	Ports      string `json:"ports"`
	Display    string `json:"display"`
	DPort      int    `json:"dport"`
	Autostart  bool   `json:"autostart"`
	Kube       string `json:"kube"`
	Dotfiles   string `json:"dotfiles"`
}

func cmdSpaceLs(args []string) error {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}

	base := registry.Base()
	names := space.Names(base)

	if jsonOut {
		var list []spaceJSON
		for _, n := range names {
			sp, err := space.Load(base, n)
			if err != nil {
				continue
			}
			st := space.MachineState(base, sp.Hub, sp.Machine)
			list = append(list, spaceJSON{
				Name:       sp.Name,
				Folder:     sp.Folder,
				Distro:     sp.Distro,
				Hub:        sp.Hub,
				Machine:    sp.Machine,
				Port:       sp.PortInt(),
				Tools:      sp.Tools,
				Packages:   sp.Packages,
				Extensions: sp.Extensions,
				State:      st,
				Services:   sp.Services,
				Ports:      sp.Ports,
				Display:    sp.Display,
				DPort:      sp.DPortInt(),
				Autostart:  sp.Autostart == "1",
				Kube:       "",
				Dotfiles:   sp.Dotfiles,
			})
		}
		if list == nil {
			list = []spaceJSON{}
		}
		b, _ := json.MarshalIndent(list, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if len(names) == 0 {
		ui.Info("no spaces yet. Make one: vmgen space create ~/projects/myapp")
		return nil
	}

	var b strings.Builder
	b.WriteString("SPACE\tFOLDER\tDISTRO\tSTATE\tEDITOR\n")
	for _, n := range names {
		sp, err := space.Load(base, n)
		if err != nil {
			continue
		}
		st := space.MachineState(base, sp.Hub, sp.Machine)
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\thttp://127.0.0.1:%s/\n",
			sp.Name, sp.Folder, sp.Distro, st, sp.Port))
	}
	tsvOut(b.String())
	return nil
}

// machineThereScript prints "no" only when the machine's tree is certainly missing.
func machineThereScript(machine string) string {
	return "test -d " + sh.Quote("/var/lib/machines/"+machine) + " && echo yes || echo no"
}

func startSpace(sp *space.Space) (string, error) {
	base := registry.Base()

	// Ensure hub is running
	hubMeta, err := registry.Load(base, sp.Hub)
	if err != nil {
		return "", ui.Die("cannot find hub '%s': %v", sp.Hub, err)
	}
	if !vmrun.Listening(hubMeta) {
		ui.Info("starting hub %s...", sp.Hub)
		if err := vmrun.Start(base, hubMeta); err != nil {
			return "", ui.Die("failed to start hub: %v", err)
		}
	}

	// A record can outlive its machine (the hub was rebuilt). Check before anything writes config for it.
	if check, err := space.HubSudo(base, sp.Hub, false, "sh", "-c", machineThereScript(sp.Machine)); err == nil {
		if out, _ := check.Output(); strings.TrimSpace(string(out)) == "no" {
			return "", ui.Die("%s has no machine on %s (was the hub rebuilt?). Your folder is untouched; recreate it: vmgen space rm %s, then vmgen space new %s -n %s", sp.Name, sp.Hub, sp.Name, sh.Quote(sp.Folder), sp.Name)
		}
	}

	// Ensure /run/vmgen/NAME exists in hub
	cmd, err := space.HubSudo(base, sp.Hub, false, "sh", "-c", space.RunDirScript(sp.Name))
	if err == nil {
		_ = cmd.Run()
	}

	// Start container
	if err := hub.PrepareSpace(base, sp.Hub, sp.Machine); err != nil {
		return "", ui.Die("%v", err)
	}
	cmd, err = space.HubSudo(base, sp.Hub, false, "machinectl", "start", sp.Machine)
	if err == nil {
		cmd.Stderr = os.Stderr
		err = cmd.Run()
	}
	if err != nil {
		return "", ui.Die("the machine of %s did not start: %v", sp.Name, err)
	}

	if !sp.HasEditor() {
		// no browser editor in this space: nothing to wait for or to forward (VS Code and Zed use ssh)
		spaceStartExtras(base, sp)
		return "", nil
	}

	// Wait up to 90 s for the editor port inside the hub. One remote loop that looks twice a second:
	// no ssh connection per check, and the editor is noticed within half a second of coming up.
	ready := false
	if checkCmd, err := space.HubSSH(base, sp.Hub, false, waitPortScript(sp.Machine, sp.Port, 180)); err == nil {
		ready = checkCmd.Run() == nil
	}

	if !ready {
		return "", ui.Die("the editor in %s did not start (look: vmgen space shell %s then systemctl status code-server)", sp.Name, sp.Name)
	}

	// Tunnel editor port to host
	if err := space.EnsureTunnel(base, sp.Hub, sp.PortInt()); err != nil {
		return "", ui.Die("%v", err)
	}

	spaceStartExtras(base, sp)

	return fmt.Sprintf("http://127.0.0.1:%s/?folder=/workspace", sp.Port), nil
}

func cmdSpaceStart(args []string) error {
	base := registry.Base()
	var targets []string
	all := false
	for _, a := range args {
		switch a {
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}

	allSpaces := space.Names(base)
	if len(allSpaces) == 0 {
		return ui.Die("no spaces found (create one: vmgen space create [FOLDER])")
	}

	if all {
		for _, sName := range allSpaces {
			sp, err := space.Load(base, sName)
			if err == nil && space.MachineState(base, sp.Hub, sp.Machine) != "running" {
				targets = append(targets, sName)
			}
		}
		if len(targets) == 0 {
			ui.Info("every space is already running")
			return nil
		}
	} else if len(targets) == 0 {
		var stopped []string
		var opts []string
		for _, sName := range allSpaces {
			sp, err := space.Load(base, sName)
			if err == nil && space.MachineState(base, sp.Hub, sp.Machine) != "running" {
				stopped = append(stopped, sName)
				opts = append(opts, sName+"\t"+sp.Folder)
			}
		}
		if len(stopped) == 0 {
			ui.Info("every space is already running")
			return nil
		}
		if len(stopped) == 1 {
			targets = stopped
		} else {
			if !ui.IsTerminal() {
				return ui.Die("space name is required (stopped: %s)", strings.Join(stopped, ", "))
			}
			picked := prompt.MultiChoose("Select spaces to start (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
			if len(picked) == 0 {
				ui.Info("cancelled")
				return nil
			}
			targets = picked
		}
	}

	for _, spName := range targets {
		sp, err := space.Load(base, spName)
		if err != nil {
			ui.Warn("could not load space %s: %v", spName, err)
			continue
		}
		url, err := startSpace(sp)
		if err != nil {
			ui.Warn("could not start %s: %v", spName, err)
			continue
		}
		if url == "" {
			ui.OK("%s is running (no browser editor: vmgen space vscode %s, vmgen space zed %s, or vmgen space shell %s)", spName, spName, spName, spName)
		} else {
			ui.OK("%s is ready: %s", spName, url)
		}
	}
	return nil
}

func cmdSpaceURL(args []string) error {
	return cmdSpaceStart(args)
}

func cmdSpaceStop(args []string) error {
	base := registry.Base()
	var targets []string
	all := false
	for _, a := range args {
		switch a {
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}

	allSpaces := space.Names(base)
	if len(allSpaces) == 0 {
		return ui.Die("no spaces found")
	}

	if all {
		for _, sName := range allSpaces {
			sp, err := space.Load(base, sName)
			if err == nil && space.MachineState(base, sp.Hub, sp.Machine) == "running" {
				targets = append(targets, sName)
			}
		}
		if len(targets) == 0 {
			ui.Info("no spaces are currently running")
			return nil
		}
	} else if len(targets) == 0 {
		var running []string
		var opts []string
		for _, sName := range allSpaces {
			sp, err := space.Load(base, sName)
			if err == nil && space.MachineState(base, sp.Hub, sp.Machine) == "running" {
				running = append(running, sName)
				opts = append(opts, sName+"\t"+sp.Folder)
			}
		}
		if len(running) == 0 {
			ui.Info("no spaces are currently running")
			return nil
		}
		if len(running) == 1 {
			targets = running
		} else {
			if !ui.IsTerminal() {
				return ui.Die("space name is required (running: %s)", strings.Join(running, ", "))
			}
			picked := prompt.MultiChoose("Select spaces to stop (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
			if len(picked) == 0 {
				ui.Info("cancelled")
				return nil
			}
			targets = picked
		}
	}

	for _, spName := range targets {
		sp, err := space.Load(base, spName)
		if err != nil {
			ui.Warn("could not load space %s: %v", spName, err)
			continue
		}
		cmd, err := space.HubSudo(base, sp.Hub, false, "machinectl", "poweroff", sp.Machine)
		if err != nil {
			ui.Warn("failed to stop %s: %v", spName, err)
			continue
		}
		if err := cmd.Run(); err != nil {
			ui.Warn("failed to stop %s: %v", spName, err)
			continue
		}
		ui.OK("%s is shutting down", spName)
	}
	return nil
}

func cmdSpaceShell(args []string) error {
	base := registry.Base()
	name := ""
	var cmdArgs []string
	if len(args) > 0 {
		if space.Exists(base, args[0]) {
			name = args[0]
			cmdArgs = args[1:]
		} else {
			name = args[0]
		}
	}
	spName, err := resolveSpaceName(base, name, "shell")
	if err != nil {
		return err
	}
	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	// Ensure container is running and its D-Bus system bus is responsive
	if space.MachineState(base, sp.Hub, sp.Machine) != "running" {
		ui.Info("starting %s...", spName)
	}
	if err := hub.WaitMachine(base, sp.Hub, sp.Machine); err != nil {
		return ui.Die("%v", err)
	}
	spaceBridgesUp(base, sp) // the machine may only just have started

	u := hub.MachineUser(base, sp.Hub, sp.Machine)
	if u == "" {
		u = sh.EnvUser()
		if u == "" {
			u = "user"
		}
	}

	ab := ""
	if space.AgentForwardWanted() {
		ab = fmt.Sprintf(`if [ -S "$SSH_AUTH_SOCK" ]; then sudo machinectl bind --mkdir %s "$SSH_AUTH_SOCK" /run/vmgen-agent.sock >/dev/null 2>&1; fi; `, sp.Machine)
	}
	ensureShims := fmt.Sprintf(`sudo machinectl shell root@%s /bin/sh -c %s >/dev/null 2>&1; `, sp.Machine, sh.Quote(fmt.Sprintf(`if [ ! -d /etc/vmgen/shims ] || [ ! -f /etc/profile.d/vmgen-space.sh ]; then %s; fi`, spaceToolShimsScript(sp.Tools))))
	ab += ensureShims
	ae := `[ -S /run/vmgen-agent.sock ] && export SSH_AUTH_SOCK=/run/vmgen-agent.sock; `

	var remoteShellCmd string
	if len(cmdArgs) > 0 {
		quotedArgs := make([]string, len(cmdArgs))
		for i, a := range cmdArgs {
			quotedArgs[i] = sh.Quote(a)
		}
		inner := fmt.Sprintf("[ -d /etc/vmgen/shims ] && export PATH=\"/etc/vmgen/shims:$PATH\"; %scd /workspace 2>/dev/null; exec %s", ae, strings.Join(quotedArgs, " "))
		remoteShellCmd = ab + "sudo " + sh.QuoteAll(space.MachineExec(sp.Machine, u, inner, true))
	} else {
		inner := fmt.Sprintf("%scd /workspace 2>/dev/null || cd ~; Z=$(command -v zsh 2>/dev/null) || Z=/bin/bash; exec \"$Z\" -l", ae)
		remoteShellCmd = fmt.Sprintf("%ssudo machinectl shell %s@%s /bin/sh -lc %s", ab, u, sp.Machine, sh.Quote(inner))
	}

	cmd, err := space.HubSSH(base, sp.Hub, true, remoteShellCmd)
	if err != nil {
		return ui.Die("%v", err)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return exitStatus(cmd.Run())
}

// exitStatus passes a remote command's exit status on as vmgen's own.
func exitStatus(err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() > 0 {
		return &ui.Fatal{Code: ee.ExitCode()}
	}
	return err
}

func cmdSpaceRm(args []string) error {
	base := registry.Base()
	var targets []string
	forceYes := false
	all := false

	for _, a := range args {
		switch a {
		case "-y", "--yes":
			forceYes = true
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}

	allSpaces := space.Names(base)
	if len(allSpaces) == 0 {
		return ui.Die("no spaces found (create one: vmgen space create [FOLDER])")
	}

	if all {
		targets = allSpaces
	} else if len(targets) == 0 {
		if !ui.IsTerminal() {
			return ui.Die("space name is required (available: %s)", strings.Join(allSpaces, ", "))
		}
		var opts []string
		for _, sName := range allSpaces {
			sp, err := space.Load(base, sName)
			if err == nil {
				st := space.MachineState(base, sp.Hub, sp.Machine)
				opts = append(opts, sName+"\t"+sp.Folder+" ("+st+")")
			} else {
				opts = append(opts, sName)
			}
		}
		picked := prompt.MultiChoose("Select spaces to remove (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
		if len(picked) == 0 {
			ui.Info("cancelled")
			return nil
		}
		targets = picked
	}

	for _, t := range targets {
		if !space.Exists(base, t) {
			return ui.Die("no such space '%s' (available: %s)", t, strings.Join(allSpaces, ", "))
		}
	}

	if !forceYes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to delete without -y when not on a terminal")
		}
		msg := fmt.Sprintf("Delete %d space(s) (%s) (their machines; your folders are not touched)?", len(targets), strings.Join(targets, ", "))
		if len(targets) == 1 {
			msg = fmt.Sprintf("Delete space '%s' (its machine; your folder is not touched)?", targets[0])
		}
		if !prompt.Confirm(msg) {
			ui.Info("cancelled")
			return nil
		}
	}

	for _, spName := range targets {
		sp, err := space.Load(base, spName)
		if err != nil {
			ui.Warn("could not load space %s: %v", spName, err)
			continue
		}
		// Stop the machine and remove it in the hub. When that fails the record stays, so the machine is
		// not left behind on the hub disk with nothing pointing at it; retry once the hub is reachable.
		if err := hub.RemoveMachine(base, sp.Hub, sp.Machine); err != nil {
			ui.Warn("space %s kept: %v (retry: vmgen space rm %s)", spName, err, spName)
			continue
		}
		// the service containers restart by themselves and would keep their ports; their data (and snapshots)
		// stay in the hub, so a space created again under this name finds its database
		for _, p := range space.SvcPairs(sp) {
			_, _ = hubSudoRun(base, sp.Hub, svcEngine(), "rm", "-f", svcContainer(sp.Name, p[0]))
		}
		if c, e := space.HubSudo(base, sp.Hub, false, "rm", "-rf", "/run/vmgen/"+sp.Name); e == nil && spaceNameOK(sp.Name) {
			_ = c.Run()
		}
		gone := sp.Ports + " " + sp.SSHPort + " " + sp.DPort
		for _, p := range space.SvcPairs(sp) {
			gone += " " + p[1]
		}
		space.StopTunnels(sp.PortInt(), gone)
		folder := sp.Folder
		if err := sp.Remove(base); err != nil {
			ui.Warn("failed to remove space %s: %v", spName, err)
			continue
		}
		ui.OK("space %s removed (your folder %s is untouched)", spName, folder)
	}

	_ = cmdSSHConfig([]string{"--write"})
	return nil
}

func cmdSpaceTools(args []string) error {
	for _, t := range space.SpaceToolsList {
		debPkgs := space.ToolPackages("deb", t)
		rpmPkgs := space.ToolPackages("rpm", t)
		archPkgs := space.ToolPackages("arch", t)
		fmt.Printf("%-7s deb: %s | fedora: %s | arch: %s\n", t, debPkgs, rpmPkgs, archPkgs)
	}
	return nil
}

func cmdSpaceUpgrade(args []string) error {
	base := registry.Base()
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	spName, err := resolveSpaceName(base, name, "upgrade")
	if err != nil {
		return err
	}
	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	var upCmd string
	switch sp.DistroFamily() {
	case "deb":
		upCmd = "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y -qq"
	case "arch":
		upCmd = "pacman -Syu --noconfirm"
	default:
		upCmd = "dnf upgrade -y -q"
	}

	ui.Info("upgrading packages in %s...", spName)
	cmd, err := space.HubSudo(base, sp.Hub, false, space.MachineExec(sp.Machine, "root", upCmd, false)...)
	if err != nil {
		return ui.Die("%v", err)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return ui.Die("upgrade failed: %v", err)
	}

	ui.OK("%s is up to date", spName)
	return nil
}

func cmdSpaceEditor(args []string) error {
	base := registry.Base()
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	spName, err := resolveSpaceName(base, name, "editor")
	if err != nil {
		return err
	}
	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	mode := "reinstall"
	if len(args) > 1 {
		mode = args[1]
	}
	switch mode {
	case "off":
		_, _ = spaceRoot(base, sp, "systemctl disable --now code-server.service 2>/dev/null; true", false)
		spaceBridgeDown(base, sp, sp.PortInt())
		sp.Editor = ""
		if err := sp.Save(base); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("the browser editor is off in %s (the program stays installed; turn it on again: vmgen space editor %s on)", spName, spName)
		return nil
	case "on", "reinstall":
	default:
		return ui.Die("usage: vmgen space editor NAME [on|off|reinstall]")
	}
	u := hub.MachineUser(base, sp.Hub, sp.Machine)
	if u == "" {
		u = spaceUser()
	}
	if !usernameRegex.MatchString(u) {
		return ui.Die("the user name %q is not a plain Linux user name", u)
	}
	if _, err := startMachineOnly(sp); err != nil {
		return err
	}
	ui.Info("installing the browser editor (code-server) in %s...", spName)
	script := "set -e\n" + strings.NewReplacer("__USER__", u, "__PORT__", sp.Port, "__CSINSTALL__", hub.CodeServerInstall, "__CACHE_UNIT__", toolchain.CacheUnitLines(),
		"__SETTINGS__", base64.StdEncoding.EncodeToString([]byte(editorSettingsJSON)), "__EXTS__", extensionInstalls(u, sp.Extensions)).Replace(editorInstallPart+editorUnitPart) +
		"systemctl daemon-reload 2>/dev/null || true\nsystemctl enable --now code-server.service 2>/dev/null || systemctl restart code-server.service\n"
	if _, err := spaceRoot(base, sp, script, true); err != nil {
		return ui.Die("failed to install the editor: %v", err)
	}
	sp.Editor = "code-server"
	if err := sp.Save(base); err != nil {
		return ui.Die("%v", err)
	}
	spaceBridgesUp(base, sp)
	spaceForwardOne(base, sp, sp.PortInt())
	ui.OK("the browser editor is on in %s: vmgen space open %s", spName, spName)
	return nil
}

// startMachineOnly makes sure the hub and the machine run, without waiting for or forwarding an editor.
func startMachineOnly(sp *space.Space) (string, error) {
	copy := *sp
	copy.Editor = ""
	return startSpace(&copy)
}

func cmdSpacePkg(args []string) error {
	if len(args) < 1 {
		return ui.Die("usage: vmgen space pkg add NAME PKG...")
	}
	act := args[0]
	if act != "add" {
		return ui.Die("usage: vmgen space pkg add NAME PKG...")
	}
	if len(args) < 2 {
		return ui.Die("usage: vmgen space pkg add NAME PKG...")
	}

	base := registry.Base()
	spName, err := resolveSpaceName(base, args[1], "pkg")
	if err != nil {
		return err
	}
	pkgs := args[2:]
	if len(pkgs) == 0 {
		return ui.Die("usage: vmgen space pkg add %s PKG...", spName)
	}

	for _, p := range pkgs {
		if !sh.PkgWord(p) {
			return ui.Die("bad package name: '%s'", p)
		}
	}

	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	var installCmd string
	pkgList := strings.Join(pkgs, " ")
	switch sp.DistroFamily() {
	case "deb":
		installCmd = fmt.Sprintf("apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq %s", pkgList)
	case "arch":
		installCmd = fmt.Sprintf("pacman -Sy --noconfirm --needed %s", pkgList)
	default:
		installCmd = fmt.Sprintf("dnf install -y -q %s", pkgList)
	}

	ui.Info("installing %s in %s...", pkgList, spName)
	cmd, err := space.HubSudo(base, sp.Hub, false, space.MachineExec(sp.Machine, "root", installCmd, false)...)
	if err != nil {
		return ui.Die("%v", err)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return ui.Die("installing failed: %v", err)
	}

	// Merge packages
	cur := strings.Fields(sp.Packages)
	for _, p := range pkgs {
		found := false
		for _, c := range cur {
			if c == p {
				found = true
				break
			}
		}
		if !found {
			cur = append(cur, p)
		}
	}
	sp.Packages = strings.Join(cur, " ")
	_ = sp.Save(base)

	ui.OK("installed in %s: %s", spName, pkgList)
	return nil
}

func cmdSpaceExt(args []string) error {
	if len(args) < 1 {
		return ui.Die("usage: vmgen space ext add NAME EXTENSION-ID...")
	}
	act := args[0]
	if act != "add" {
		return ui.Die("usage: vmgen space ext add NAME EXTENSION-ID...")
	}
	if len(args) < 2 {
		return ui.Die("usage: vmgen space ext add NAME EXTENSION-ID...")
	}

	base := registry.Base()
	spName, err := resolveSpaceName(base, args[1], "ext")
	if err != nil {
		return err
	}
	exts := args[2:]
	if len(exts) == 0 {
		return ui.Die("usage: vmgen space ext add %s EXTENSION-ID...", spName)
	}

	for _, x := range exts {
		if !sh.ExtID(x) {
			return ui.Die("bad extension id '%s'", x)
		}
	}

	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	u := sh.EnvUser()
	if u == "" {
		u = "user"
	}

	for _, x := range exts {
		cmdStr := fmt.Sprintf("runuser -l %s -c '/home/%s/.local/bin/code-server --install-extension %s'", u, u, x)
		cmd, err := space.HubSudo(base, sp.Hub, false, space.MachineExec(sp.Machine, "root", cmdStr, false)...)
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return ui.Die("could not install %s: %v", x, err)
		}
	}

	// Merge extensions
	cur := strings.Fields(sp.Extensions)
	for _, x := range exts {
		found := false
		for _, c := range cur {
			if c == x {
				found = true
				break
			}
		}
		if !found {
			cur = append(cur, x)
		}
	}
	sp.Extensions = strings.Join(cur, " ")
	_ = sp.Save(base)

	ui.OK("installed in %s: %s (reload the VS Code tab)", spName, strings.Join(exts, " "))
	return nil
}

func cmdSpacePorts(args []string) error {
	base := registry.Base()
	if len(args) == 0 {
		return ui.Die("usage: vmgen space ports NAME [ls | add PORT | rm PORT]")
	}
	name := args[0]
	spName, err := resolveSpaceName(base, name, "ports")
	if err != nil {
		return err
	}
	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	sub := "ls"
	var subArgs []string
	if len(args) > 1 {
		sub = args[1]
		subArgs = args[2:]
	}

	switch sub {
	case "ls", "list":
		var b strings.Builder
		b.WriteString("PORT\tTYPE\tSTATUS\tURL\n")
		b.WriteString(fmt.Sprintf("%s\teditor\t%s\thttp://127.0.0.1:%s/\n",
			sp.Port, portStatus(sp.PortInt()), sp.Port))
		for _, pStr := range strings.Fields(sp.Ports) {
			if p, e := strconv.Atoi(pStr); e == nil {
				b.WriteString(fmt.Sprintf("%d\tforward\t%s\thttp://127.0.0.1:%d/\n",
					p, portStatus(p), p))
			}
		}
		tsvOut(b.String())
		return nil
	case "add":
		if len(subArgs) == 0 {
			return ui.Die("usage: vmgen space ports %s add PORT", spName)
		}
		p, err := strconv.Atoi(subArgs[0])
		if err != nil || p < 1 || p > 65535 {
			return ui.Die("bad port: %s", subArgs[0])
		}
		cur := strings.Fields(sp.Ports)
		pStr := strconv.Itoa(p)
		found := false
		for _, c := range cur {
			if c == pStr {
				found = true
				break
			}
		}
		if !found {
			cur = append(cur, pStr)
			sp.Ports = strings.Join(cur, " ")
			_ = sp.Save(base)
		}
		spaceBridgesUp(base, sp)
		_ = space.EnsureTunnel(base, sp.Hub, p)
		ui.OK("port %d of %s is forwarded: http://127.0.0.1:%d/", p, spName, p)
		return nil
	case "rm", "remove":
		if len(subArgs) == 0 {
			return ui.Die("usage: vmgen space ports %s rm PORT", spName)
		}
		pStr := subArgs[0]
		var cur []string
		for _, c := range strings.Fields(sp.Ports) {
			if c != pStr {
				cur = append(cur, c)
			}
		}
		sp.Ports = strings.Join(cur, " ")
		_ = sp.Save(base)
		if n, err := strconv.Atoi(pStr); err == nil {
			spaceBridgeDown(base, sp, n)
		}
		ui.OK("port %s no longer kept for %s", pStr, spName)
		return nil
	default:
		return ui.Die("unknown ports subcommand '%s'", sub)
	}
}

func portStatus(p int) string {
	if registry.Listening(p) {
		return "open"
	}
	return "closed"
}

func cmdSpaceZed(args []string) error {
	var name, subpath string
	var printOnly, setup, forcePick bool

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--print":
			printOnly = true
		case "--setup":
			setup = true
		case "-p", "--pick":
			forcePick = true
		case "-h", "--help":
			fmt.Println("usage: vmgen space zed [NAME] [PATH] [--pick] [--setup] [--print]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else if subpath == "" {
				subpath = a
			} else {
				return ui.Die("unexpected argument: %s", a)
			}
		}
		i++
	}

	base := registry.Base()
	if name != "" && !space.Exists(base, name) && subpath == "" {
		if pwd, err := os.Getwd(); err == nil && pwd != "" {
			if sp := space.ByFolder(base, pwd); sp != nil {
				subpath = name
				name = sp.Name
			}
		}
	}
	spName, err := resolveSpaceName(base, name, "zed")
	if err != nil {
		return err
	}

	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	chosenSubpath, err := selectSpaceSubpath(sp, "Zed", subpath, forcePick, printOnly)
	if err != nil {
		return err
	}

	var zedBin string
	if !printOnly {
		zedBin = findZedBinary()
		if zedBin == "" {
			return ui.Die("Zed was not found. Install it (NixOS: zed-editor, providing 'zeditor'), or set VMGEN_ZED. Use --print to show the address instead.")
		}
	}

	// Prepare SSH & port forward in the background using bash helper
	if err := prepareSpaceSSH(sp.Name, setup); err != nil {
		return ui.Die("failed to prepare space %s for Zed: %v", sp.Name, err)
	}

	targetPath := space.TargetWorkspacePath(chosenSubpath)
	targetURI := fmt.Sprintf("ssh://space-%s%s", sp.Name, targetPath)

	if printOnly {
		fmt.Println(targetURI)
		return nil
	}

	cmd := exec.Command(zedBin, targetURI)
	if err := cmd.Start(); err != nil {
		return ui.Die("failed to launch Zed: %v", err)
	}

	ui.OK("opening %s in Zed: %s", sp.Name, targetURI)
	return nil
}

func cmdSpaceVSCode(args []string) error {
	var name, subpath string
	var printOnly, forcePick bool

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--print":
			printOnly = true
		case "-p", "--pick":
			forcePick = true
		case "-h", "--help":
			fmt.Println("usage: vmgen space vscode [NAME] [PATH] [--pick] [--print]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else if subpath == "" {
				subpath = a
			} else {
				return ui.Die("unexpected argument: %s", a)
			}
		}
		i++
	}

	base := registry.Base()
	if name != "" && !space.Exists(base, name) && subpath == "" {
		if pwd, err := os.Getwd(); err == nil && pwd != "" {
			if sp := space.ByFolder(base, pwd); sp != nil {
				subpath = name
				name = sp.Name
			}
		}
	}
	spName, err := resolveSpaceName(base, name, "vscode")
	if err != nil {
		return err
	}

	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	chosenSubpath, err := selectSpaceSubpath(sp, "VS Code", subpath, forcePick, printOnly)
	if err != nil {
		return err
	}

	codeBin, err := exec.LookPath("code")
	if err != nil {
		if c, err2 := exec.LookPath("codium"); err2 == nil {
			codeBin = c
		} else {
			return ui.Die("VS Code ('code' or 'codium') was not found in PATH.")
		}
	}

	// Ensure SSH server & SSH host configuration exist
	if err := prepareSpaceSSH(sp.Name, false); err != nil {
		return ui.Die("failed to prepare space %s for SSH connection: %v", sp.Name, err)
	}

	targetPath := space.TargetWorkspacePath(chosenSubpath)
	remoteArg := fmt.Sprintf("ssh-remote+space-%s", sp.Name)

	if printOnly {
		fmt.Printf("%s --remote %s %s\n", codeBin, remoteArg, targetPath)
		return nil
	}

	cmd := exec.Command(codeBin, "--remote", remoteArg, targetPath)
	if err := cmd.Start(); err != nil {
		return ui.Die("failed to launch VS Code: %v", err)
	}

	ui.OK("opening %s in VS Code: %s", sp.Name, targetPath)
	return nil
}

func cmdSpaceOpen(args []string) error {
	var name, subpath string
	var forcePick, printOnly bool

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--print":
			printOnly = true
		case "-p", "--pick":
			forcePick = true
		case "-h", "--help":
			fmt.Println("usage: vmgen space open [NAME] [PATH] [--pick] [--print]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else if subpath == "" {
				subpath = a
			} else {
				return ui.Die("unexpected argument: %s", a)
			}
		}
		i++
	}

	base := registry.Base()
	if name != "" && !space.Exists(base, name) && subpath == "" {
		if pwd, err := os.Getwd(); err == nil && pwd != "" {
			if sp := space.ByFolder(base, pwd); sp != nil {
				subpath = name
				name = sp.Name
			}
		}
	}
	spName, err := resolveSpaceName(base, name, "open")
	if err != nil {
		return err
	}

	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}

	chosenSubpath, err := selectSpaceSubpath(sp, "code-server", subpath, forcePick, printOnly)
	if err != nil {
		return err
	}

	baseURL, err := startSpace(sp)
	if err != nil {
		return err
	}
	if baseURL == "" {
		return ui.Die("%s has no browser editor. Open it in your editor instead: vmgen space vscode %s  or  vmgen space zed %s  (or turn the browser editor on: vmgen space editor %s on)", sp.Name, sp.Name, sp.Name, sp.Name)
	}

	targetPath := space.TargetWorkspacePath(chosenSubpath)
	// Format URL with folder query
	u, err := url.Parse(baseURL)
	if err != nil {
		u, _ = url.Parse(fmt.Sprintf("http://127.0.0.1:%s/", sp.Port))
	}
	q := u.Query()
	q.Set("folder", targetPath)
	u.RawQuery = q.Encode()

	finalURL := u.String()
	if printOnly {
		fmt.Println(finalURL)
		return nil
	}

	ui.OK("%s is open: %s", sp.Name, finalURL)

	if (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") && os.Getenv("VMGEN_PLAIN") == "" {
		if xdg, err := exec.LookPath("xdg-open"); err == nil {
			_ = exec.Command(xdg, finalURL).Start()
		}
	}
	return nil
}

func spaceToolShimsScript(tools string) string {
	var sb strings.Builder
	sb.WriteString("mkdir -p /etc/vmgen/shims\n")
	sb.WriteString("rm -rf /etc/vmgen/shims/*\n")
	sb.WriteString("grep -q '/etc/vmgen/shims' /etc/environment 2>/dev/null || ( [ -f /etc/environment ] && sed -i 's|^PATH=\"|PATH=\"/etc/vmgen/shims:|' /etc/environment 2>/dev/null ) || echo 'PATH=\"/etc/vmgen/shims:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\"' >> /etc/environment 2>/dev/null || true\n")
	fields := strings.Fields(tools)
	if len(fields) == 0 {
		return sb.String()
	}

	for _, t := range fields {
		bins := space.ToolBinaries(t)
		for _, b := range bins {
			var primary string
			switch b {
			case "cargo", "rustc", "rustdoc", "rustfmt", "clippy-driver", "cargo-clippy", "cargo-fmt":
				primary = "rust"
			case "clang", "clang++", "clang-cpp":
				primary = "clang"
			case "cmake", "ctest":
				primary = "cmake"
			case "zig":
				primary = "zig"
			case "go", "gofmt":
				primary = "go"
			case "node", "npm", "npx":
				primary = "node"
			case "bun", "bunx":
				primary = "bun"
			case "pnpm", "pnpx":
				primary = "pnpm"
			case "dotnet":
				primary = "dotnet"
			case "uv", "uvx":
				primary = "uv"
			case "java", "javac", "jar":
				primary = "java"
			default:
				primary = t
			}

			if b == "npm" || b == "npx" {
				// npm's launcher finds node from the path it was called by, so a symlink breaks it
				sb.WriteString(fmt.Sprintf(`p=$(ls -d /opt/vmgen-tools/installs/%s/*/bin/%s 2>/dev/null | tail -1)
if [ -f "$p" ]; then
  printf '#!/bin/sh\nexec "%%s" "$@"\n' "$p" > /etc/vmgen/shims/%s
  chmod 755 /etc/vmgen/shims/%s
fi
`, primary, b, b, b))
			} else if b == "cc" || b == "gcc" {
				sb.WriteString("ln -sf clang /etc/vmgen/shims/" + b + "\n")
			} else if b == "c++" || b == "g++" {
				sb.WriteString("ln -sf clang++ /etc/vmgen/shims/" + b + "\n")
			} else {
				sb.WriteString(fmt.Sprintf(`p=$(ls -d /opt/vmgen-tools/installs/%s/*/bin/%s 2>/dev/null | tail -1)
if [ -f "$p" ]; then
  ln -sf "$p" /etc/vmgen/shims/%s
elif [ -f "/opt/vmgen-tools/bin/%s" ]; then
  ln -sf "/opt/vmgen-tools/bin/%s" /etc/vmgen/shims/%s
elif [ -f "/opt/vmgen-tools/shims/%s" ]; then
  ln -sf "/opt/vmgen-tools/shims/%s" /etc/vmgen/shims/%s
fi
`, primary, b, b, b, b, b, b, b, b))
			}
		}
	}
	return sb.String()
}

// spaceEditorScript is the script that finishes a new space: the tool shims, the profile and the ssh config
// always, and code-server (install, settings, extensions, service) only when editor is true.
func spaceEditorScript(user, port, extensions, tools string, editor bool) string {
	settings := base64.StdEncoding.EncodeToString([]byte(editorSettingsJSON))
	exts := extensionInstalls(user, extensions)

	tmpl := `#!/bin/bash
set -e
__EDITOR_INSTALL____SHIMS__
__EDITOR_UNIT__cat > /etc/profile.d/vmgen-space.sh <<'PROFILE'
set -a; [ -f /etc/vmgen-space.env ] && . /etc/vmgen-space.env; set +a
[ -S /run/vmgen/agent.sock ] && export SSH_AUTH_SOCK=/run/vmgen/agent.sock
if [ -d /etc/vmgen/shims ]; then
  export MISE_DATA_DIR="/opt/vmgen-tools"
  export MISE_CONFIG_DIR="/opt/vmgen-tools"
  [ -f "/opt/vmgen-tools/pins/$(uname -n).toml" ] && export MISE_GLOBAL_CONFIG_FILE="/opt/vmgen-tools/pins/$(uname -n).toml"
  export PATH="/etc/vmgen/shims:/opt/vmgen-tools/bin:$PATH"
elif [ -d /opt/vmgen-tools/shims ]; then
  export MISE_DATA_DIR="/opt/vmgen-tools"
  export MISE_CONFIG_DIR="/opt/vmgen-tools"
  export PATH="/opt/vmgen-tools/shims:/opt/vmgen-tools/bin:$PATH"
fi
if [ -d /var/cache/vmgen ]; then
__CACHE_ENV__fi
PROFILE
touch /etc/vmgen-space.env
mkdir -p /home/__USER__/.ssh
printf 'Host *\n  StrictHostKeyChecking accept-new\n' > /home/__USER__/.ssh/config
chmod 700 /home/__USER__/.ssh; chmod 600 /home/__USER__/.ssh/config; chown -R __USER__: /home/__USER__/.ssh
`
	editorInstall, editorUnit := "", ""
	if editor {
		editorInstall, editorUnit = editorInstallPart, editorUnitPart
	}
	res := strings.ReplaceAll(tmpl, "__EDITOR_INSTALL__", editorInstall)
	res = strings.ReplaceAll(res, "__EDITOR_UNIT__", editorUnit)
	res = strings.ReplaceAll(res, "__CSINSTALL__", hub.CodeServerInstall)
	res = strings.ReplaceAll(res, "__CACHE_UNIT__", toolchain.CacheUnitLines())
	res = strings.ReplaceAll(res, "__CACHE_ENV__", toolchain.CacheExports("  "))
	res = strings.ReplaceAll(res, "__USER__", user)
	res = strings.ReplaceAll(res, "__PORT__", port)
	res = strings.ReplaceAll(res, "__SETTINGS__", settings)
	res = strings.ReplaceAll(res, "__EXTS__", exts)
	res = strings.ReplaceAll(res, "__SHIMS__", spaceToolShimsScript(tools))
	return res
}

func cmdSpaceCreate(args []string) error {
	var folder, name, distro, tools, pkgs, exts, targetHub, port, svcs, ports, disp, dots string
	var auto, noDots, noSpec bool
	var lsp string
	var timing, noBase, yes, openAfter bool
	var kind, arch, profile string
	baseOnly, wantSSH, wantEditor, extras := false, false, false, false
	wantAgents := false
	skipDetect := false
	started := time.Now()

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--timing":
			timing = true
		case "--no-base":
			noBase = true
		case "-y", "--yes":
			yes = true
		case "--open":
			openAfter = true
		case "--kind":
			if i+1 >= len(args) {
				return ui.Die("--kind requires an argument (kernel)")
			}
			kind = args[i+1]
			i++
		case "--arch":
			if i+1 >= len(args) {
				return ui.Die("--arch requires an argument (%s)", strings.Join(kernel.Names(), ", "))
			}
			arch = args[i+1]
			i++
		case "--ssh":
			wantSSH = true
		case "--agents":
			wantAgents = true
		case "--editor":
			wantEditor = true
		case "--extras":
			extras = true
		case "--base-only": // used by "space warm": build the shared base and stop
			baseOnly = true
		case "--profile":
			if i+1 >= len(args) {
				return ui.Die("--profile requires a name (see: vmgen space profiles)")
			}
			profile = args[i+1]
			i++
		case "--lsp":
			if i+1 >= len(args) {
				return ui.Die("--lsp requires an argument (for example gopls,pyright or auto)")
			}
			lsp = args[i+1]
			i++
		case "-n", "--name":
			if i+1 >= len(args) {
				return ui.Die("-n requires an argument")
			}
			name = args[i+1]
			i++
		case "-d", "--distro":
			if i+1 >= len(args) {
				return ui.Die("-d requires an argument")
			}
			distro = args[i+1]
			i++
		case "-t", "--tools":
			if i+1 >= len(args) {
				return ui.Die("-t requires an argument")
			}
			tools = strings.ReplaceAll(args[i+1], ",", " ")
			i++
		case "-p", "--packages":
			if i+1 >= len(args) {
				return ui.Die("-p requires an argument")
			}
			pkgs = args[i+1]
			i++
		case "-x", "--extensions":
			if i+1 >= len(args) {
				return ui.Die("-x requires an argument")
			}
			exts = strings.ReplaceAll(args[i+1], ",", " ")
			i++
		case "--hub":
			if i+1 >= len(args) {
				return ui.Die("--hub requires an argument")
			}
			targetHub = args[i+1]
			i++
		case "--port":
			if i+1 >= len(args) {
				return ui.Die("--port requires an argument")
			}
			port = args[i+1]
			i++
		case "--services", "--svc":
			if i+1 >= len(args) {
				return ui.Die("--services requires an argument")
			}
			svcs = strings.ReplaceAll(args[i+1], ",", " ")
			i++
		case "--ports":
			if i+1 >= len(args) {
				return ui.Die("--ports requires an argument")
			}
			ports = strings.ReplaceAll(args[i+1], ",", " ")
			i++
		case "--display":
			if i+1 >= len(args) {
				return ui.Die("--display requires an argument")
			}
			disp = args[i+1]
			i++
		case "--autostart":
			auto = true
		case "--dotfiles":
			if i+1 >= len(args) {
				return ui.Die("--dotfiles requires an argument")
			}
			dots = args[i+1]
			i++
		case "--no-dotfiles":
			noDots = true
		case "--no-spec":
			noSpec = true
		case "-h", "--help":
			fmt.Println("usage: vmgen space new [FOLDER] [-n NAME] [-d DISTRO] [-t tools] [--lsp gopls,pyright|auto] [--svc postgres,redis] [-p \"pkgs\"] [-x \"exts\"] [--hub H] [--profile web|go|rust|python|c|kernel|mcu] [--ssh] [--agents] [--editor] [--extras]")
			fmt.Println("                       [-y] [--open] [--timing] [--no-base]")
			fmt.Println()
			fmt.Println("  FOLDER    the project folder (default: the current one)")
			fmt.Println("  -t        toolchains (node, golang, rust, python, c/cpp, zig, java, ...); detected from the folder when not given")
			fmt.Println("  --lsp     language servers, installed once and shared (gopls, rust-analyzer, pyright, typescript-language-server, clangd, zls); 'auto' picks them for your tools")
			fmt.Println("  --svc     services started in the space (" + strings.Join(space.SvcList, ", ") + "); you can add more later with: vmgen space svc NAME add ...")
			fmt.Println("  -y        do not ask questions; use what was detected")
			fmt.Println("  --open    open the editor when the space is ready")
			fmt.Println("  --timing  show how long each step took")
			fmt.Println("  --editor  also run the browser editor (code-server); without it use VS Code or Zed over ssh: vmgen space vscode|zed NAME")
			fmt.Println("  --extras  also install ripgrep, fzf, neovim, gcc, make and unzip")
			fmt.Println("  --ssh     set up ssh at creation (vmgen space vscode|zed does it later when needed)")
			fmt.Println("  --agents  install Claude Code and OpenCode and hand the space your saved logins (vmgen login), with ssh")
			fmt.Println("  --no-base build the machine from scratch instead of from the shared base (slow)")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if folder == "" {
				folder = a
			} else {
				return ui.Die("unexpected argument: %s", a)
			}
		}
		i++
	}

	if folder == "" {
		pwd, err := os.Getwd()
		if err != nil {
			return err
		}
		folder = pwd
	}

	absFolder, err := filepath.Abs(folder)
	if err != nil {
		return ui.Die("no such folder: %s", folder)
	}
	folder = absFolder

	home, err := os.UserHomeDir()
	if err != nil || !underDir(folder, home) {
		return ui.Die("%s is outside your home folder: the hub can only see your home (%s)", folder, home)
	}

	mountFolder := folder
	gitRoot, err := space.GitRoot(folder)
	if err == nil && gitRoot != "" {
		mountFolder = gitRoot
		if gitRoot != folder {
			rel, _ := filepath.Rel(gitRoot, folder)
			ui.Info("detected Git repository root at %s", gitRoot)
			ui.Info("parent repository will be mounted at /workspace (subpath: %s)", rel)
		}
	}

	base := registry.Base()
	if !baseOnly {
		if err := checkProjectFolder(home, base, mountFolder); err != nil {
			return ui.Die("%v", err)
		}
	}
	if existing := space.ByFolder(base, mountFolder); existing != nil && !baseOnly {
		return ui.Die("space '%s' already exists for folder %s (enter: vmgen space enter %s, open: vmgen space open %s)", existing.Name, existing.Folder, existing.Name, existing.Name)
	}
	if folder != mountFolder && !baseOnly {
		if existing := space.ByFolder(base, folder); existing != nil {
			return ui.Die("space '%s' already exists for folder %s (enter: vmgen space enter %s, open: vmgen space open %s)", existing.Name, existing.Folder, existing.Name, existing.Name)
		}
	}

	if profile != "" {
		p, err := space.GetProfile(profile)
		if err != nil {
			return ui.Die("%v", err)
		}
		sel := space.Selection{Tools: tools, Packages: pkgs, Services: svcs, LSP: lsp, Kind: kind, Distro: distro}
		if err := p.Apply(&sel); err != nil {
			return ui.Die("%v", err)
		}
		tools, pkgs, svcs, lsp, kind, distro, skipDetect = sel.Tools, sel.Packages, sel.Services, sel.LSP, sel.Kind, sel.Distro, sel.NoDetect
		ui.Info("profile %s: %s", p.Name, p.Desc)
	}

	if kind == "mcu" {
		if err := mcu.CheckTree(mcu.Dir()); err != nil { // fail before anything is built
			return ui.Die("%v", err)
		}
		if !strings.Contains(" "+tools+" ", " node ") { // Ghostboard runs on Node, with --kind as with --profile
			tools = strings.TrimSpace(tools + " node")
		}
	}

	if distro == "" {
		distro = "fedora"
	}

	if tools == "" && !skipDetect {
		detected := space.DetectTools(mountFolder)
		available := []string{
			"node\tNode.js (node, npm, npx)",
			"rust\tRust & Cargo",
			"zig\tZig compiler",
			"c/cpp\tC/C++ (clang, cmake, lldb)",
			"golang\tGo toolchain (compiler, gopls)",
			"c#\tC# / .NET SDK (dotnet)",
			"python\tPython via uv",
			"java\tJava JDK 21",
			"other\tEnter custom toolchain name(s)",
		}
		if len(detected) > 0 {
			ui.Info("detected project toolchains: %s", strings.Join(detected, ", "))
			if ui.IsTerminal() && !yes {
				picked := prompt.MultiChoose("Select toolchains to provision (Space to toggle, Enter to confirm, Esc to skip):", available, detected)
				var finalTools []string
				hasOther := false
				for _, p := range picked {
					if p == "other" {
						hasOther = true
					} else {
						finalTools = append(finalTools, p)
					}
				}
				if hasOther {
					custom := prompt.Input("Enter additional toolchain names (space-separated)", "")
					if custom != "" {
						finalTools = append(finalTools, strings.Fields(custom)...)
					}
				}
				tools = strings.Join(finalTools, " ")
			} else {
				tools = strings.Join(detected, " ")
			}
		} else if ui.IsTerminal() && !yes {
			picked := prompt.MultiChoose("Select toolchains to provision (Space to toggle, Enter to confirm, Esc to skip):", available, nil)
			var finalTools []string
			hasOther := false
			for _, p := range picked {
				if p == "other" {
					hasOther = true
				} else {
					finalTools = append(finalTools, p)
				}
			}
			if hasOther {
				custom := prompt.Input("Enter additional toolchain names (space-separated)", "")
				if custom != "" {
					finalTools = append(finalTools, strings.Fields(custom)...)
				}
			}
			tools = strings.Join(finalTools, " ")
		}
	}
	tools = strings.ReplaceAll(tools, ",", " ")
	tools = strings.TrimSpace(tools)
	if lsp != "" {
		names, unknown := toolchain.LSPTools(lsp, tools)
		if len(unknown) > 0 {
			return ui.Die("unknown language server or language: %s (try gopls, rust-analyzer, pyright, typescript-language-server, clangd, zls, or auto)", strings.Join(unknown, ", "))
		}
		tools = strings.TrimSpace(tools + " " + strings.Join(names, " "))
	}

	if name == "" {
		clean := strings.ToLower(filepath.Base(folder))
		var b strings.Builder
		for _, r := range clean {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				b.WriteRune(r)
			} else if r == '.' || r == '_' {
				b.WriteRune('-')
			}
		}
		name = strings.Trim(b.String(), "-")
		for strings.Contains(name, "--") {
			name = strings.ReplaceAll(name, "--", "-")
		}
		if len(name) > 25 {
			name = name[:25]
		}
	}

	spaceNameRe := regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,24}$`)
	if !spaceNameRe.MatchString(name) {
		return ui.Die("space name '%s': lowercase letters, digits and hyphens (max 25)", name)
	}

	if err := validateSpaceNew(port, tools, exts, svcs, ports, disp, currentUser()); err != nil {
		return ui.Die("%v", err)
	}

	if !baseOnly && space.Exists(base, name) {
		return ui.Die("space '%s' already exists (vmgen space open %s)", name, name)
	}

	resolvedHub, err := hub.PickHub(base, targetHub)
	if err != nil {
		return err
	}

	if !baseOnly {
		shares := registry.Shares(base, resolvedHub)
		if _, ok := hub.HubPath(shares, mountFolder); !ok {
			return ui.Die("hub %s does not see %s. Share a folder that holds it (name every folder you want):  vmgen hub projects %s DIR... --restart", resolvedHub, mountFolder, resolvedHub)
		}
		if home, _ := os.UserHomeDir(); slices.ContainsFunc(hub.HostShares(shares), func(s registry.Share) bool { return s.HostPath == home }) {
			ui.Warn("hub %s still sees your whole home folder; narrow it:  vmgen hub projects %s DIR... --restart", resolvedHub, resolvedHub)
		}
	}

	if port == "" {
		port = strconv.Itoa(space.FreePort(base))
	}

	if tools != "" {
		ui.Info("ensuring shared toolchains (%s) in central store...", tools)
		if err := toolchain.Install(base, strings.Fields(tools), os.Stdout, os.Stderr); err != nil {
			ui.Warn("could not pre-install some toolchains: %v (they can still be installed inside the space)", err)
		}
	}
	ensureHubToolShares(base, resolvedHub)

	suite, err := hub.ResolveDistro(distro)
	if err != nil {
		return ui.Die("%v", err)
	}

	var basePkgs string
	switch suite.Family {
	case "deb":
		basePkgs = "git curl tar gzip ca-certificates openssh-client"
	case "rpm":
		basePkgs = "git curl tar gzip openssh-clients"
	default:
		basePkgs = "git curl tar gzip openssh"
	}

	kp, err := kindPackages(kind, arch, suite.Family)
	if err != nil {
		return ui.Die("%v", err)
	}
	if kp != "" {
		pkgs = strings.TrimSpace(pkgs + " " + kp)
	}

	if extras { // ripgrep, fzf, neovim, gcc, make, unzip: only when asked for; recorded in the space so a rebuild keeps them
		pkgs = strings.TrimSpace(pkgs + " " + extrasPackages)
	}
	allPkgs := basePkgs
	for _, t := range strings.Fields(tools) {
		tp := space.ToolPackages(suite.Family, t)
		if tp != "" {
			allPkgs += " " + tp
		}
	}
	if pkgs != "" {
		allPkgs += " " + pkgs
	}
	if !noDots {
		allPkgs += " zsh"
	}

	u := sh.EnvUser()
	if u == "" {
		u = "dev"
	}

	editorScript := spaceEditorScript(u, port, exts, tools, wantEditor)
	tmpScript, err := os.CreateTemp("", "vmgen-space-*.sh")
	if err != nil {
		return err
	}
	scriptPath := tmpScript.Name()
	defer os.Remove(scriptPath)
	if _, err := tmpScript.WriteString(editorScript); err != nil {
		_ = tmpScript.Close()
		return err
	}
	_ = tmpScript.Close()

	cmd, _ := space.HubSudo(base, resolvedHub, false, "sh", "-c", space.RunDirScript(name))
	if cmd != nil {
		_ = cmd.Run()
	}

	sp := &space.Space{
		Name:       name,
		Folder:     mountFolder,
		Hub:        resolvedHub,
		Machine:    "sp-" + name,
		Distro:     distro,
		Port:       port,
		Tools:      tools,
		Packages:   pkgs,
		Extensions: exts,
		Ports:      ports,
		Display:    "",
		Autostart:  boolToStr(auto),
		Dotfiles:   dots,
		Editor:     map[bool]string{true: "code-server", false: ""}[wantEditor],
	}

	var made atomic.Bool
	if !baseOnly {
		if err := sp.SaveNew(base); err != nil {
			if errors.Is(err, space.ErrExists) {
				return ui.Die("space '%s' already exists (another 'space new' may be running)", name)
			}
			return err
		}
		// If this run is interrupted before the machine exists, forget the record (it is ours: SaveNew).
		sigc := make(chan os.Signal, 1)
		signal.Notify(sigc, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(sigc)
		go func() {
			<-sigc
			if !made.Load() {
				_ = sp.Remove(base)
				ui.Warn("interrupted: space %s was not created", name)
			}
			os.Exit(130)
		}()
	}

	createOpts := hub.CreateOpts{
		NoHost:     true, // a space sees its project folder, never the rest of your home
		Hub:        resolvedHub,
		Distro:     distro,
		User:       u,
		Packages:   allPkgs,
		Scripts:    []string{scriptPath},
		Binds:      []string{mountFolder + ":/workspace"},
		HubBinds:   []string{"/run/vmgen/" + name + ":/run/vmgen"},
		Dotfiles:   dots,
		NoDotfiles: noDots,
		Fast:       !noBase,
		Timing:     timing,
		Editor:     wantEditor,
		Extras:     extras,
	}
	if !noBase {
		xz := map[string]string{"deb": "xz-utils", "rpm": "xz"}[suite.Family]
		if xz == "" {
			xz = "xz"
		}
		bp := basePkgs + " " + xz
		if !noDots {
			bp += " zsh"
		}
		createOpts.BasePackages = bp
	}

	ui.Info("creating space %s: %s machine in %s, your folder at /workspace, tools: %s", name, distro, resolvedHub, tools)
	if baseOnly {
		createOpts.BaseOnly, createOpts.Scripts = true, nil
		name = "warm"
	}
	if err := hub.Create(base, "sp-"+name, createOpts); err != nil {
		if !baseOnly {
			_ = sp.Remove(base)
		}
		return err
	}
	if baseOnly {
		return warmServices(base, resolvedHub, svcs)
	}
	made.Store(true)

	_ = noSpec // reserved for future spec writing

	if svcs != "" || disp == "vnc" {
		if fresh, e := space.Load(base, name); e == nil {
			fresh.Display = "" // set by "display on" once the desktop is really installed
			saveSpace(base, fresh)
			if _, e := startSpace(fresh); e != nil {
				ui.Warn("%v", e)
			} else {
				fresh, _ = space.Load(base, name)
				for _, sv := range strings.Fields(svcs) {
					if e := SpaceSvcAdd(base, fresh, sv); e != nil {
						ui.Warn("%v", e)
					}
					fresh, _ = space.Load(base, name)
				}
				if disp == "vnc" {
					if e := SpaceDisplayOn(base, fresh); e != nil {
						ui.Warn("%v", e)
					}
				}
			}
		}
	}

	if wantSSH {
		// --ssh: start the space, install and start sshd, add the key, open the tunnel and write the
		// "Host space-NAME" block that VS Code Remote-SSH and ssh read. Off by default: not every space needs it.
		if err := prepareSpaceSSH(name, false); err != nil {
			ui.Warn("ssh entry not ready: %v (retry: vmgen space vscode %s)", err, name)
		}
	}
	if wantAgents && !wantSSH { // T3 Code and editors reach the agents over ssh
		if err := prepareSpaceSSH(name, false); err != nil {
			ui.Warn("ssh entry not ready: %v (retry: vmgen space vscode %s)", err, name)
		}
	}
	if wantAgents {
		if err := spaceAgents(base, mustLoadSpace(base, name), []string{"on"}); err != nil {
			ui.Warn("%v (retry: vmgen space agents %s on)", err, name)
		}
	}
	_ = cmdSSHConfig([]string{"--write"})
	if timing {
		ui.Info("total: %.1fs", time.Since(started).Seconds())
	}
	if kind == "mcu" {
		if err := mcuSetup(base, mustLoadSpace(base, name)); err != nil {
			ui.Warn("%v (retry later: vmgen mcu setup %s)", err, name)
		}
	}
	if kind == "c" || kind == "cpp" {
		// crux ships a checksummed x86_64 Linux release; other hosts keep the plain toolchain.
		if err := cmdSpaceShell([]string{name, "bash", "-c", CruxInstallScript}); err != nil {
			ui.Warn("crux was not installed (x86_64 Linux only); the compiler, CMake, Ninja and clangd are ready")
		}
	}
	ui.OK("space %s is ready:  vmgen space open %s", name, name)
	if openAfter {
		return cmdSpaceOpen([]string{name})
	}
	return nil
}

func selectSpaceSubpath(sp *space.Space, editorName, explicitPath string, forcePick, printOnly bool) (string, error) {
	if explicitPath != "" && !forcePick {
		sub, err := space.ResolveSubpath(sp.Folder, explicitPath)
		if err != nil {
			return "", ui.Die("%v", err)
		}
		return sub, nil
	}

	// Trigger fuzzy picker if interactive terminal and (!printOnly || forcePick)
	if ui.IsTerminal() && (!printOnly || forcePick) && os.Getenv("TERM") != "dumb" {
		subdirs, err := space.ScanSubdirectories(sp.Folder, 5)
		if err == nil && len(subdirs) > 1 {
			header := fmt.Sprintf("Select folder to open in %s (%s):", editorName, sp.Name)
			choice := prompt.FuzzyChoose(header, subdirs)
			if choice == "" {
				return "", ui.Die("cancelled")
			}
			if choice == "." {
				return "", nil
			}
			return choice, nil
		}
	}

	if explicitPath != "" {
		return space.ResolveSubpath(sp.Folder, explicitPath)
	}
	return "", nil
}

func resolveSpaceName(base, name, action string) (string, error) {
	if name != "" && space.Exists(base, name) {
		return name, nil
	}

	names := space.Names(base)
	if len(names) == 0 {
		return "", ui.Die("no spaces found (create one: vmgen space create [FOLDER])")
	}

	if name != "" {
		return "", ui.Die("no such space '%s' (available spaces: %s)", name, strings.Join(names, ", "))
	}

	if pwd, err := os.Getwd(); err == nil && pwd != "" {
		var matched []string
		for _, n := range names {
			if sp, err := space.Load(base, n); err == nil {
				if sp.Folder == pwd || strings.HasPrefix(pwd, strings.TrimRight(sp.Folder, "/")+"/") {
					matched = append(matched, n)
				}
			}
		}
		if len(matched) == 1 {
			return matched[0], nil
		}
		if len(matched) > 1 {
			names = matched
		}
	}

	if len(names) == 1 {
		return names[0], nil
	}

	if !ui.IsTerminal() {
		return "", ui.Die("space name is required (available: %s)", strings.Join(names, ", "))
	}

	picked := prompt.Choose(fmt.Sprintf("Select space to %s:", action), names)
	if picked == "" {
		return "", ui.Die("cancelled")
	}
	return picked, nil
}

func findZedBinary() string {
	if z := os.Getenv("VMGEN_ZED"); z != "" {
		if p, err := exec.LookPath(z); err == nil {
			return p
		}
	}
	for _, c := range []string{"zeditor", "zed-editor"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("zed"); err == nil {
		out, err := exec.Command("zed", "--version").CombinedOutput()
		if err == nil && strings.HasPrefix(strings.ToLower(string(out)), "zed") {
			return p
		}
	}
	return ""
}

// machineReadyScript waits (up to 30 s) until commands can be run in the machine.
func machineReadyScript(machine string) string {
	return "for i in $(seq 60); do sudo systemd-run -q -M " + sh.Quote(machine) + " --pipe --wait true 2>/dev/null && exit 0; sleep 0.5; done; exit 1"
}

func prepareSpaceSSH(name string, setup bool) error {
	base := registry.Base()
	sp, err := space.Load(base, name)
	if err != nil {
		return err
	}

	if _, err := startSpace(sp); err != nil {
		return err
	}

	spPort := sp.SSHPortInt()
	if spPort == 0 || setup {
		spPort = space.FreeSSHPort(base)
		sp.SSHPort = strconv.Itoa(spPort)

		hubMeta, err := registry.Load(base, sp.Hub)
		if err != nil {
			return err
		}
		pubKey := ""
		keyPath := hubMeta.KeyPath()
		if !strings.HasSuffix(keyPath, ".pub") {
			keyPath += ".pub"
		}
		if b, err := os.ReadFile(keyPath); err == nil {
			pubKey = strings.TrimSpace(string(b))
		} else if home, err := os.UserHomeDir(); err == nil {
			for _, k := range []string{"id_ed25519.pub", "id_rsa.pub"} {
				if b, err := os.ReadFile(filepath.Join(home, ".ssh", k)); err == nil {
					pubKey = strings.TrimSpace(string(b))
					break
				}
			}
		}

		u := hub.MachineUser(base, sp.Hub, sp.Machine)
		if u != "" && !usernameRegex.MatchString(u) {
			return fmt.Errorf("the user name %q of %s is not a plain Linux user name", u, sp.Machine)
		}
		if u == "" {
			u = sh.EnvUser()
			if u == "" {
				u = "dev"
			}
		}

		family := sp.DistroFamily()
		var installCmd string
		switch family {
		case "deb":
			installCmd = "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq openssh-server"
		case "rpm":
			installCmd = "dnf install -y -q openssh-server"
		default:
			installCmd = "pacman -S --noconfirm --needed openssh"
		}

		setupScript := fmt.Sprintf(`set -e
mkdir -p /etc/systemd/system
for s in ssh.service sshd.service ssh.socket sshd.socket; do ln -sf /dev/null /etc/systemd/system/$s; done
systemctl daemon-reload 2>/dev/null || true
command -v sshd >/dev/null 2>&1 || { %s; }
mkdir -p /home/%s/.ssh
touch /home/%s/.ssh/authorized_keys
grep -qxF %s /home/%s/.ssh/authorized_keys 2>/dev/null || echo %s >> /home/%s/.ssh/authorized_keys
chmod 700 /home/%s/.ssh; chmod 600 /home/%s/.ssh/authorized_keys; chown -R %s: /home/%s/.ssh
cat > /etc/ssh/vmgen_sshd_config <<'CONF'
Port %d
ListenAddress 127.0.0.1
HostKey /etc/ssh/ssh_host_ed25519_key
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthorizedKeysFile .ssh/authorized_keys
AllowUsers %s
UsePAM yes
PrintMotd no
Subsystem sftp internal-sftp
CONF
mkdir -p /usr/local/bin
cat > /usr/local/bin/vmgen-sshd <<'WRAP'
#!/bin/sh
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; export PATH
ssh-keygen -A
exec "$(command -v sshd)" -D -e -f /etc/ssh/vmgen_sshd_config
WRAP
chmod 755 /usr/local/bin/vmgen-sshd
cat > /etc/systemd/system/vmgen-sshd.service <<'UNIT'
[Unit]
Description=sshd for the vmgen space (Zed)
After=network.target
[Service]
RuntimeDirectory=sshd
RuntimeDirectoryMode=0755
ExecStart=/usr/local/bin/vmgen-sshd
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
mkdir -p /etc/systemd/system/multi-user.target.wants
ln -sf ../vmgen-sshd.service /etc/systemd/system/multi-user.target.wants/vmgen-sshd.service
systemctl daemon-reload 2>/dev/null || true
systemctl restart vmgen-sshd.service 2>/dev/null || true
`, installCmd, u, u, sh.Quote(pubKey), u, sh.Quote(pubKey), u, u, u, u, u, spPort, u)

		runCmd := fmt.Sprintf("sudo systemd-run -M %s --pipe --wait bash -s", sp.Machine)
		if space.MachineState(base, sp.Hub, sp.Machine) != "running" {
			runCmd = fmt.Sprintf("sudo systemd-nspawn -q -D /var/lib/machines/%s --pipe bash -s", sp.Machine)
		}
		// a machine that was only just started does not take commands yet
		if strings.HasPrefix(runCmd, "sudo systemd-run") {
			if wait, err := space.HubSSH(base, sp.Hub, false, machineReadyScript(sp.Machine)); err == nil {
				_ = wait.Run()
			}
		}
		cmd, err := space.HubSSH(base, sp.Hub, false, runCmd)
		if err != nil {
			return err
		}
		cmd.Stdin = strings.NewReader(setupScript)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("failed to configure sshd in space %s: %w", name, err)
		}
		_ = sp.Save(base)
	}

	_, _ = sshconf.Write(base, wakeScript())
	spaceBridgesUp(base, sp)
	return space.EnsureTunnel(base, sp.Hub, spPort)
}

func ensureHubToolShares(base, hubName string) {
	shares := registry.Shares(base, hubName)
	hasTools, hasCache := false, false
	for _, s := range shares {
		if s.Tag == "vmgen-tools" {
			hasTools = true
		}
		if s.Tag == "vmgen-cache" {
			hasCache = true
		}
	}
	toolsDir := toolchain.ToolsDir(base)
	cacheDir := toolchain.CacheDir(base)
	_ = os.MkdirAll(toolsDir, 0o755)
	_ = toolchain.EnsureCaches(base)

	added := false
	if !hasTools {
		shares = append(shares, registry.Share{
			Tag:       "vmgen-tools",
			HostPath:  toolsDir,
			GuestPath: "/opt/vmgen-tools",
			Mode:      "ro",
			ReadOnly:  true,
		})
		added = true
	}
	if !hasCache {
		shares = append(shares, registry.Share{
			Tag:       "vmgen-cache",
			HostPath:  cacheDir,
			GuestPath: "/var/cache/vmgen",
			Mode:      "rw",
			ReadOnly:  false,
		})
		added = true
	}

	if added {
		_ = registry.WriteShares(base, hubName, shares)
		if m, err := registry.Load(base, hubName); err == nil {
			_ = registry.WriteConf(base, m, m.Forwards())
			if vmrun.Listening(m) {
				ui.Info("restarting hub %s to apply shared toolchain and package cache mounts...", hubName)
				vmrun.Stop(base, m, false)
				_ = vmrun.Start(base, m)
				vmrun.WaitSSH(m)
				vmrun.ShareMount(base, m)
			}
		}
	}
}

// kindPackages turns --kind/--arch into extra packages. Only "kernel" exists
// today and it needs a Debian-family space (the cross compilers are Debian packages).
func kindPackages(kind, arch, family string) (string, error) {
	switch kind {
	case "":
		return "", nil
	case "c", "cpp":
		switch family {
		case "deb":
			return "build-essential cmake ninja-build clangd curl", nil
		case "rpm":
			return "gcc gcc-c++ make cmake ninja-build clang-tools-extra curl", nil
		}
		return "", fmt.Errorf("--kind c needs a Debian, Ubuntu or Fedora-family space")
	case "mcu":
		switch family {
		case "deb":
			return "python3 python3-venv git curl udev", nil
		case "rpm":
			return "python3 git curl", nil
		}
		return "python git curl", nil
	case "kernel":
		if arch == "" {
			arch = "aarch64"
		}
		b, err := kernel.Get(arch)
		if err != nil {
			return "", err
		}
		if family != "deb" {
			return "", fmt.Errorf("--kind kernel needs a Debian or Ubuntu space (use -d ubuntu:24.04 or debian)")
		}
		return strings.Join(kernel.Packages(b), " "), nil
	}
	return "", fmt.Errorf("unknown --kind %q (have: c, kernel, mcu)", kind)
}

// CruxInstallScript runs crux's own installer (checksum-verified release,
// ~/.local/bin/crux). It is skipped when crux is already there.
const CruxInstallScript = `command -v crux >/dev/null 2>&1 || [ -x "$HOME/.local/bin/crux" ] || curl -fsSL https://raw.githubusercontent.com/ShaharyarShakir/crux/main/install/install.sh | bash`

// waitPortScript is a remote loop that succeeds as soon as something listens on the port, and fails after
// tries checks (0.5 s apart). The port is a number: it is validated, never pasted as free text.
func waitPortScript(machine, port string, tries int) string {
	if !spacePortRe.MatchString(port) {
		return "exit 1"
	}
	return fmt.Sprintf("for i in $(seq 1 %d); do sudo nsenter --net=/run/netns/vmg-%s ss -ltn | grep -q ':%s ' && exit 0; sleep 0.5; done; exit 1", tries, machine, port)
}

func mustLoadSpace(base, name string) *space.Space {
	sp, err := space.Load(base, name)
	if err != nil {
		return &space.Space{Name: name}
	}
	return sp
}

// extrasPackages is what --extras adds: search, fuzzy finding, an editor in the terminal and a C toolchain.
const extrasPackages = "ripgrep fzf neovim gcc make unzip"

// The code-server parts of the space script, kept apart so a space without the editor never gets them.
const editorInstallPart = `[ -x /home/__USER__/.local/bin/code-server ] || runuser -l __USER__ -c '__CSINSTALL__'
export PATH="/home/__USER__/.local/bin:$PATH"
mkdir -p /home/__USER__/.local/share/code-server/User
echo '__SETTINGS__' | base64 -d > /home/__USER__/.local/share/code-server/User/settings.json
chown -R __USER__: /home/__USER__/.local /home/__USER__/.config 2>/dev/null || true
__EXTS__
`

const editorUnitPart = `cat > /etc/systemd/system/code-server.service <<UNIT
[Unit]
Description=code-server (vmgen space)
After=network.target
[Service]
User=__USER__
Environment=HOME=/home/__USER__
Environment=SSH_AUTH_SOCK=/run/vmgen/agent.sock
Environment="PATH=/etc/vmgen/shims:/home/__USER__/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
__CACHE_UNIT__EnvironmentFile=-/etc/vmgen-space.env
WorkingDirectory=/workspace
ExecStart=/home/__USER__/.local/bin/code-server --bind-addr 127.0.0.1:__PORT__ --auth none --disable-telemetry --disable-update-check /workspace
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
mkdir -p /etc/systemd/system/multi-user.target.wants
ln -sf ../code-server.service /etc/systemd/system/multi-user.target.wants/code-server.service
`

const editorSettingsJSON = `{"workbench.colorTheme":"Default Dark Modern","telemetry.telemetryLevel":"off","security.workspace.trust.enabled":false,"update.mode":"none"}`

// extensionInstalls returns the commands that install the extensions for the user (ids are validated: sh.ExtID).
func extensionInstalls(user, extensions string) string {
	var b strings.Builder
	for _, x := range strings.Fields(extensions) {
		if !sh.ExtID(x) {
			continue
		}
		b.WriteString(fmt.Sprintf("runuser -l %s -c '/home/%s/.local/bin/code-server --install-extension %s' || true\n", user, user, x))
	}
	return b.String()
}
