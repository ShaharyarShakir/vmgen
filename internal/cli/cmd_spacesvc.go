package cli

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/hub"
	"vmgen/internal/k8s"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/settings"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// What makes a space a full workstation: services, environment variables, git, a desktop, kubernetes, X11 apps, rebuild and repair.
// These are the Go versions of space git|svc|env|display|kube|gui|rebuild|repair.

// ------------------------------------------------------------------------------------------------------------- small helpers

var machineNoise = regexp.MustCompile(`^(Connected to machine .*|Connection to machine .* terminated\.?)$`)

func cleanMachineOut(s string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if machineNoise.MatchString(strings.TrimSpace(l)) {
			continue
		}
		keep = append(keep, l)
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

// hubRun runs a shell line in the hub (sudo is part of the line when needed) and returns its combined output.
func hubRun(base, hubName, line string) (string, error) {
	cmd, err := space.HubSSH(base, hubName, false, line)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// hubRunQuiet is hubRun for yes/no checks.
func hubOK(base, hubName, line string) bool {
	_, err := hubRun(base, hubName, line)
	return err == nil
}

// spaceRoot runs a script as root inside the space's machine. stream copies the output to the terminal.
func spaceRoot(base string, sp *space.Space, script string, stream bool) (string, error) {
	cmd, err := space.HubSudo(base, sp.Hub, false, space.MachineExec(sp.Machine, "root", script, false)...)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if stream {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	} else {
		cmd.Stdout, cmd.Stderr = &out, &out
	}
	err = cmd.Run()
	return cleanMachineOut(out.String()), err
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func spaceUser() string {
	if u := sh.EnvUser(); u != "" {
		return u
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return "dev"
}

// spaceMachineUser is the user inside the machine (the one the editor runs as).
func spaceMachineUser(base string, sp *space.Space) string {
	if u := hub.MachineUser(base, sp.Hub, sp.Machine); u != "" {
		return u
	}
	return spaceUser()
}

func loadSpace(base, name string) (*space.Space, error) {
	sp, err := space.Load(base, name)
	if err != nil {
		return nil, ui.Die("no such space: %s (see: vmgen space ls)", name)
	}
	return sp, nil
}

func saveSpace(base string, sp *space.Space) { _ = sp.Save(base) }

func svcEngine() string {
	if v, ok := settings.Get("services_engine"); ok && v != "" {
		return v
	}
	return "podman"
}

func svcContainer(spaceName, svc string) string { return "vmgen-" + spaceName + "-" + svc }
func spaceSvcDir(spaceName, svc string) string {
	return "/var/lib/machines/.vmgen/svc/" + spaceName + "/" + svc
}

// ------------------------------------------------------------------------------------------------------------------ env

// spaceEnvPush writes the variables into the machine and restarts the editor so it sees them.
func spaceEnvPush(base string, sp *space.Space) error {
	b := b64(strings.Join(space.EnvLines(sp), "\n") + "\n")
	_, err := spaceRoot(base, sp, "echo '"+b+"' | base64 -d > /etc/vmgen-space.env; systemctl restart code-server 2>/dev/null || true", false)
	return err
}

// ------------------------------------------------------------------------------------------------------------ forwarding

func spaceForwardOne(base string, sp *space.Space, port int) {
	if port <= 0 || registry.Listening(port) {
		return
	}
	if err := space.EnsureTunnel(base, sp.Hub, port); err != nil {
		ui.Warn("port %d of %s could not be forwarded to this computer", port, sp.Name)
	}
}

// spaceBridges lists the ports that cross between the hub and the space's private network.
func spaceBridges(sp *space.Space) []hub.Bridge {
	var out []hub.Bridge
	seen := map[int]bool{}
	port := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			return 0
		}
		return n
	}
	add := func(b hub.Bridge) {
		if b.Port > 0 && !seen[b.Port] {
			seen[b.Port] = true
			out = append(out, b)
		}
	}
	// services and a linked cluster are reached from inside the space
	for _, p := range space.SvcPairs(sp) {
		add(hub.Bridge{Port: port(p[1]), Out: true})
		if d, ok := space.SvcLookup(p[0]); ok {
			add(hub.Bridge{Port: d.XPort, Out: true})
		}
	}
	if n := port(sp.KubePort); n > 0 {
		add(hub.Bridge{Port: n, Out: true, Target: fmt.Sprintf("10.0.2.2:%d", n)})
	}
	if sp.HasEditor() {
		add(hub.Bridge{Port: port(sp.Port)})
	}
	add(hub.Bridge{Port: port(sp.SSHPort)})
	for _, w := range strings.Fields(sp.Ports) {
		add(hub.Bridge{Port: port(w)})
	}
	if sp.Display == "vnc" {
		add(hub.Bridge{Port: port(sp.DPort)})
	}
	return out
}

func spaceBridgesUp(base string, sp *space.Space) {
	script, err := hub.BridgeScript(sp.Machine, spaceBridges(sp))
	if err != nil {
		ui.Warn("%v", err)
		return
	}
	out, err := hubRun(base, sp.Hub, "echo "+b64(script)+" | base64 -d | sudo bash")
	if err != nil {
		ui.Warn("could not connect the ports of %s: %s", sp.Name, out)
		return
	}
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(strings.TrimSpace(l), "VMGEN:BUSY="); ok {
			ui.Warn("port %s is already used by something else in the hub: %s is not connected on it", p, sp.Name)
		}
	}
}

// spaceBridgeDown closes ports of a space in the hub and on this computer.
func spaceBridgeDown(base string, sp *space.Space, ports ...int) {
	for _, p := range ports {
		script, err := hub.StopBridgeScript(sp.Machine, p)
		if err != nil {
			continue // 0: the space never had this port
		}
		if space.MachineState(base, sp.Hub, sp.Machine) == "running" {
			_, _ = hubRun(base, sp.Hub, "echo "+b64(script)+" | base64 -d | sudo bash")
		}
		space.StopTunnels(p, "")
	}
}

// SpaceForwardAll forwards the declared ports, the services' ports and the desktop to this computer.
func SpaceForwardAll(base string, sp *space.Space) {
	spaceBridgesUp(base, sp)
	// ssh (VS Code, Zed, T3 Code): the tunnel from this computer is gone after a reboot or a hub restart
	if n := sp.SSHPortInt(); n > 0 {
		if err := space.EnsureTunnel(base, sp.Hub, n); err != nil {
			ui.Warn("ssh to %s is not connected: %v", sp.Name, err)
		}
	}
	for _, w := range strings.Fields(sp.Ports) {
		if p, err := strconv.Atoi(w); err == nil {
			spaceForwardOne(base, sp, p)
		}
	}
	for _, p := range space.SvcPairs(sp) {
		if n, err := strconv.Atoi(p[1]); err == nil {
			spaceForwardOne(base, sp, n)
		}
	}
	if sp.Display == "vnc" {
		spaceForwardOne(base, sp, sp.DPortInt())
	}
}

// -------------------------------------------------------------------------------------------------------------- services

func hubBusyPorts(base, hubName string) map[int]bool {
	busy := map[int]bool{}
	out, _ := hubRun(base, hubName, `ss -Hltn | awk '{n=split($4,a,":"); print a[n]}'`)
	for _, f := range strings.Fields(out) {
		if n, err := strconv.Atoi(f); err == nil {
			busy[n] = true
		}
	}
	return busy
}

func svcAllocPort(base, hubName string, cport int) int {
	used := map[int]bool{}
	for _, n := range space.Names(base) {
		if s2, err := space.Load(base, n); err == nil {
			for _, p := range space.SvcPairs(s2) {
				if v, e := strconv.Atoi(p[1]); e == nil {
					used[v] = true
				}
			}
		}
	}
	busy := hubBusyPorts(base, hubName)
	p := cport
	for used[p] || busy[p] || registry.Listening(p) {
		p++
	}
	return p
}

func svcEnsureEngine(base, hubName string) error {
	e := svcEngine()
	if hubOK(base, hubName, "command -v "+e+" >/dev/null") {
		return nil
	}
	if e != "docker" {
		return ui.Die("%s is not installed in %s", e, hubName)
	}
	ui.Info("installing docker in %s", hubName)
	pk := "docker.io"
	switch hub.HubFamily(base, hubName) {
	case "rpm":
		pk = "moby-engine"
	case "arch":
		pk = "docker"
	}
	line := "sudo sh -c " + sh.Quote(hubInstallLine(hub.HubFamily(base, hubName), pk)+"; systemctl enable --now docker")
	if _, err := hubRun(base, hubName, line); err != nil {
		return ui.Die("could not install docker in %s", hubName)
	}
	return nil
}

func hubInstallLine(family string, pkgs ...string) string {
	p := strings.Join(pkgs, " ")
	switch family {
	case "rpm":
		return "dnf install -y -q " + p
	case "arch":
		return "pacman -Sy --noconfirm --needed " + p
	}
	return "apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq " + p
}

func hubSudoRun(base, hubName string, args ...string) (string, error) {
	cmd, err := space.HubSudo(base, hubName, false, args...)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// svcUp creates the container of a service, or starts it when it exists.
func svcUp(base string, sp *space.Space, svc string) error {
	port := ""
	for _, p := range space.SvcPairs(sp) {
		if p[0] == svc {
			port = p[1]
		}
	}
	if port == "" {
		return ui.Die("%s is not set up in %s", svc, sp.Name)
	}
	e, c := svcEngine(), svcContainer(sp.Name, svc)
	if hubOK(base, sp.Hub, "sudo "+e+" inspect "+c+" >/dev/null 2>&1") {
		_, err := hubSudoRun(base, sp.Hub, e, "start", c)
		return err
	}
	d, ok := space.SvcLookup(svc)
	if !ok {
		return ui.Die("unknown service '%s' (available: %s)", svc, strings.Join(space.SvcList, " "))
	}
	dir := spaceSvcDir(sp.Name, svc)
	args := []string{e, "run", "-d", "--name", c, "--restart=always", "-p", fmt.Sprintf("127.0.0.1:%s:%d", port, d.CPort)}
	if d.XPort > 0 && !hubOK(base, sp.Hub, fmt.Sprintf("ss -Hltn | grep -q ':%d '", d.XPort)) {
		args = append(args, "-p", fmt.Sprintf("127.0.0.1:%d:%d", d.XPort, d.XPort))
	}
	args = append(args, "-v", dir+":"+d.Vol+":Z")
	for _, a := range d.Run {
		args = append(args, strings.ReplaceAll(a, "%DB%", space.DBName(sp.Name)))
	}
	args = append(args, d.Image)
	args = append(args, d.Args...)
	if d.Template != "" {
		if err := svcSeed(base, sp, svc, d); err != nil {
			ui.Warn("%v (the service starts from an empty folder)", err)
		}
	}
	if out, err := hubSudoRun(base, sp.Hub, "mkdir", "-p", dir); err != nil {
		return ui.Die("could not prepare %s: %s", dir, out)
	}
	if out, err := hubSudoRun(base, sp.Hub, args...); err != nil {
		return ui.Die("%s", firstNonEmptyLine(out, "could not start "+svc))
	}
	if err := svcPostStart(base, sp, svc, d); err != nil {
		ui.Warn("%s started, but its setup did not finish: %v", svc, err)
	}
	return nil
}

// hubScript runs a script as root in the hub and returns what it printed.
func hubScript(base, hubName, script string) (string, error) {
	cmd, err := space.HubSSH(base, hubName, false, "sudo bash -s")
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	cmd.Stdin = strings.NewReader(script)
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// svcTemplate makes sure the ready-made data folder for the service image exists (built once per hub).
func svcTemplate(base, hubName string, d space.SvcDef) error {
	run := make([]string, 0, len(d.Run))
	for _, a := range d.Run {
		run = append(run, strings.ReplaceAll(a, "%DB%", "postgres"))
	}
	sc, err := space.TemplateScript(svcEngine(), d.Template, d.Image, d.Vol, run, d.Ready)
	if err != nil {
		return err
	}
	if out, err := hubScript(base, hubName, sc); err != nil {
		return fmt.Errorf("could not prepare the %s template: %s", d.Template, firstNonEmptyLine(out, err.Error()))
	}
	return nil
}

// svcSeed copies the ready-made data folder into the space's (empty) data folder: no initdb on first start.
func svcSeed(base string, sp *space.Space, svc string, d space.SvcDef) error {
	if err := svcTemplate(base, sp.Hub, d); err != nil {
		return err
	}
	sc, err := space.TemplateSeedScript(sp.Name, svc, d.Template)
	if err != nil {
		return err
	}
	_, err = hubScript(base, sp.Hub, sc)
	return err
}

// svcPostStart waits until the service accepts connections, then runs its idempotent setup commands
// (create the database, enable an extension).
func svcPostStart(base string, sp *space.Space, svc string, d space.SvcDef) error {
	if len(d.Ready) == 0 {
		return nil
	}
	e, c := svcEngine(), svcContainer(sp.Name, svc)
	var b strings.Builder
	fmt.Fprintf(&b, "set -e\nE=%s\nC=%s\n", sh.Quote(e), sh.Quote(c))
	fmt.Fprintf(&b, "for i in $(seq 1 90); do $E exec \"$C\"%s >/dev/null 2>&1 && break; sleep 1; [ \"$i\" = 90 ] && { echo 'not ready after 90 s' >&2; exit 1; }; done\n", quoteArgs(d.Ready))
	for _, cmd := range d.Post {
		repl := make([]string, len(cmd))
		for i, a := range cmd {
			repl[i] = strings.ReplaceAll(a, "%DB%", space.DBName(sp.Name))
		}
		fmt.Fprintf(&b, "$E exec \"$C\"%s >/dev/null\n", quoteArgs(repl))
	}
	if out, err := hubScript(base, sp.Hub, b.String()); err != nil {
		return fmt.Errorf("%s", firstNonEmptyLine(out, err.Error()))
	}
	return nil
}

func quoteArgs(args []string) string {
	s := ""
	for _, a := range args {
		s += " " + sh.Quote(a)
	}
	return s
}

func firstNonEmptyLine(s, def string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			return strings.TrimSpace(l)
		}
	}
	return def
}

// SpaceSvcAdd sets up one service for a space and starts it.
func SpaceSvcAdd(base string, sp *space.Space, svc string) error {
	d, ok := space.SvcLookup(svc)
	if !ok {
		return ui.Die("unknown service '%s' (available: %s)", svc, strings.Join(space.SvcList, " "))
	}
	for _, w := range strings.Fields(sp.Services) {
		if w == svc {
			ui.Info("%s is already part of %s", svc, sp.Name)
			return nil
		}
		if space.SvcFamily(w) == space.SvcFamily(svc) {
			return ui.Die("%s already has %s, which sets the same variables as %s; remove it first: vmgen space svc %s rm %s", sp.Name, w, svc, sp.Name, w)
		}
	}
	if err := svcEnsureEngine(base, sp.Hub); err != nil {
		return err
	}
	p := svcAllocPort(base, sp.Hub, d.CPort)
	ui.Info("starting %s for %s on port %d (%s)", svc, sp.Name, p, svcEngine())
	pairs := append(space.SvcPairs(sp), [2]string{svc, strconv.Itoa(p)})
	space.SetSvcPairs(sp, pairs)
	saveSpace(base, sp)
	if err := svcUp(base, sp, svc); err != nil {
		svcForget(base, sp, svc)
		return err
	}
	spaceBridgesUp(base, sp)
	spaceForwardOne(base, sp, p)
	if err := spaceEnvPush(base, sp); err != nil {
		ui.Warn("could not write the variables into %s", sp.Name)
	}
	ui.OK("%s is running for %s on 127.0.0.1:%d (variables are set in the space: vmgen space env %s)", svc, sp.Name, p, sp.Name)
	return nil
}

func svcForget(base string, sp *space.Space, svc string) {
	var keep [][2]string
	for _, p := range space.SvcPairs(sp) {
		if p[0] != svc {
			keep = append(keep, p)
			continue
		}
		port, _ := strconv.Atoi(p[1])
		d, _ := space.SvcLookup(p[0])
		spaceBridgeDown(base, sp, port, d.XPort)
	}
	space.SetSvcPairs(sp, keep)
	saveSpace(base, sp)
}

// SpaceSvcResume makes sure every service container of the space runs (after the hub restarted).
func SpaceSvcResume(base string, sp *space.Space) {
	if len(space.SvcPairs(sp)) == 0 {
		return
	}
	if err := svcEnsureEngine(base, sp.Hub); err != nil {
		return
	}
	for _, p := range space.SvcPairs(sp) {
		if err := svcUp(base, sp, p[0]); err != nil {
			ui.Warn("service %s of %s could not be started", p[0], sp.Name)
		}
	}
}

// SvcState is the state of one service container: running, exited, missing...
func SvcState(base string, sp *space.Space, svc string) string {
	if hm, err := registry.Load(base, sp.Hub); err != nil || !vmrun.Listening(hm) {
		return "hub stopped" // asking must never boot the hub
	}
	out, _ := hubRun(base, sp.Hub, "sudo "+svcEngine()+" inspect -f '{{.State.Status}}' "+svcContainer(sp.Name, svc)+" 2>/dev/null || echo missing")
	if out = firstNonEmptyLine(out, "unknown"); out != "" {
		return out
	}
	return "unknown"
}

func spaceSvc(base string, sp *space.Space, args []string) error {
	act := "ls"
	if len(args) > 0 {
		act, args = args[0], args[1:]
	}
	e := svcEngine()
	switch act {
	case "ls", "list":
		pairs := space.SvcPairs(sp)
		if len(pairs) == 0 {
			ui.Info("no services in %s. Add: vmgen space svc %s add postgres redis (available: %s)", sp.Name, sp.Name, strings.Join(space.SvcList, " "))
			return nil
		}
		fmt.Printf("%-12s %-18s %s\n", "SERVICE", "PORT", "STATE")
		for _, p := range pairs {
			fmt.Printf("%-12s %-18s %s\n", p[0], "127.0.0.1:"+p[1], SvcState(base, sp, p[0]))
		}
		return nil
	case "add":
		if len(args) == 0 {
			return ui.Die("usage: vmgen space svc %s add SERVICE... (%s)", sp.Name, strings.Join(space.SvcList, " "))
		}
		for _, s := range args {
			if err := SpaceSvcAdd(base, sp, s); err != nil {
				return err
			}
			sp, _ = loadSpace(base, sp.Name)
		}
		return nil
	case "rm", "remove":
		keep := false
		var targets []string
		for _, a := range args {
			if a == "--keep-data" {
				keep = true
			} else {
				targets = append(targets, a)
			}
		}
		if len(targets) == 0 {
			return ui.Die("usage: vmgen space svc %s rm SERVICE... [--keep-data]", sp.Name)
		}
		for _, s := range targets {
			if !containsWord(sp.Services, s) {
				return ui.Die("%s is not part of %s", s, sp.Name)
			}
			_, _ = hubSudoRun(base, sp.Hub, e, "rm", "-f", svcContainer(sp.Name, s))
			if !keep {
				_, _ = hubSudoRun(base, sp.Hub, "rm", "-rf", spaceSvcDir(sp.Name, s))
			}
			svcForget(base, sp, s)
			_ = spaceEnvPush(base, sp)
			ui.OK("%s removed from %s", s, sp.Name)
		}
		return nil
	case "start":
		SpaceSvcResume(base, sp)
		ui.OK("services of %s are running", sp.Name)
		return nil
	case "stop":
		for _, p := range space.SvcPairs(sp) {
			_, _ = hubSudoRun(base, sp.Hub, e, "stop", svcContainer(sp.Name, p[0]))
		}
		ui.OK("services of %s stopped", sp.Name)
		return nil
	case "snapshot", "snap":
		return svcSnapshotCmd(base, sp, args)
	case "snapshots", "snaps":
		return svcSnapshotsCmd(base, sp, args)
	case "restore":
		return svcRestoreCmd(base, sp, args)
	case "snapshot-rm", "snap-rm":
		return svcSnapshotRmCmd(base, sp, args)
	case "logs":
		if len(args) == 0 {
			return ui.Die("usage: vmgen space svc %s logs SERVICE", sp.Name)
		}
		out, err := hubSudoRun(base, sp.Hub, e, "logs", "--tail", "200", svcContainer(sp.Name, args[0]))
		fmt.Println(out)
		return err
	}
	return ui.Die("usage: vmgen space svc NAME add|rm|ls|start|stop|logs|snapshot|snapshots|restore|snapshot-rm")
}

func containsWord(list, w string) bool {
	for _, x := range strings.Fields(list) {
		if x == w {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------------------------------------------------------ git

func findAgentSock() string {
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		rt = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	for _, s := range []string{os.Getenv("SSH_AUTH_SOCK"), rt + "/ssh-agent", rt + "/ssh-agent.socket", rt + "/gcr/ssh", rt + "/keyring/ssh", rt + "/gnupg/S.gpg-agent.ssh"} {
		if s == "" {
			continue
		}
		if st, err := os.Stat(s); err != nil || st.Mode()&os.ModeSocket == 0 {
			continue
		}
		c := exec.Command("ssh-add", "-l")
		c.Env = append(os.Environ(), "SSH_AUTH_SOCK="+s)
		err := c.Run()
		if err == nil {
			return s
		}
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 { // an agent without keys is still an agent
			return s
		}
	}
	return ""
}

// agentEmpty: the agent answers but holds no key (ssh-add -l exits 1).
func agentEmpty(sock string) bool {
	c := exec.Command("ssh-add", "-l")
	c.Env = append(os.Environ(), "SSH_AUTH_SOCK="+sock)
	var ee *exec.ExitError
	return errors.As(c.Run(), &ee) && ee.ExitCode() == 1
}

// spaceAgentUp opens the tunnel that gives the space your ssh-agent (no private key leaves this computer).
func spaceAgentUp(base string, sp *space.Space) {
	if sp.SSHAgent != "1" {
		spaceAgentDown(base, sp)
		return
	}
	sock := findAgentSock()
	if sock == "" {
		ui.Info("no ssh-agent found on this computer: git over ssh will not work in %s (start one and add your key, or use: vmgen space git %s token)", sp.Name, sp.Name)
		return
	}
	hm, err := registry.Load(base, sp.Hub)
	if err != nil {
		return
	}
	if agentEmpty(sock) {
		ui.Warn("your ssh-agent has no keys, so git push in %s will be refused: run  ssh-add  on this computer", sp.Name)
	}
	ctl := filepath.Join(space.Dir(base), sp.Name+".ctl")
	dir := "/run/vmgen/" + sp.Name
	sshArgs := func(extra ...string) []string {
		a := append([]string{}, extra...)
		a = append(a, "-p", hm.Port, "-i", hm.KeyPath())
		a = append(a, vmrun.SSHOpts...)
		return append(a, hm.VMUser+"@localhost")
	}
	if exec.Command("ssh", append([]string{"-S", ctl, "-O", "check"}, hm.VMUser+"@localhost")...).Run() == nil {
		return
	}
	_ = os.Remove(ctl)
	u := hm.VMUser
	if u == "" {
		u = "dev"
	}
	setupCmd := fmt.Sprintf("sudo mkdir -p %s && sudo chown %s: %s && sudo chmod 755 %s && sudo rm -f %s/agent.sock; sudo chcon -t user_tmp_t %s 2>/dev/null || true", dir, u, dir, dir, dir, dir)
	_, _ = hubRun(base, sp.Hub, setupCmd)
	args := append([]string{"-a", "-M", "-S", ctl, "-f", "-N", "-o", "ExitOnForwardFailure=yes", "-o", "StreamLocalBindUnlink=yes", "-o", "ServerAliveInterval=30", "-o", "BatchMode=yes", "-R", dir + "/agent.sock:" + sock}, sshArgs()...)
	fwd := exec.Command("ssh", args...)
	var fwdErr bytes.Buffer
	fwd.Stderr = &fwdErr
	if err := fwd.Run(); err != nil {
		why := strings.TrimSpace(fwdErr.String())
		if why == "" {
			why = err.Error()
		}
		ui.Warn("could not forward your ssh-agent into %s: %s", sp.Name, why)
		return
	}
	_, _ = hubRun(base, sp.Hub, "for i in $(seq 10); do [ -S "+dir+"/agent.sock ] && break; sleep 0.2; done; sudo chown "+strconv.Itoa(os.Getuid())+" "+dir+"/agent.sock && sudo chmod 600 "+dir+"/agent.sock 2>/dev/null || true")
}

// spaceAgentDown closes an agent tunnel left from an earlier run and removes its socket.
func spaceAgentDown(base string, sp *space.Space) {
	ctl := filepath.Join(space.Dir(base), sp.Name+".ctl")
	if _, err := os.Stat(ctl); err != nil {
		return
	}
	_ = exec.Command("ssh", "-S", ctl, "-O", "exit", "localhost").Run()
	_ = os.Remove(ctl)
	_, _ = hubRun(base, sp.Hub, "sudo rm -f /run/vmgen/"+sp.Name+"/agent.sock")
}

func hostGitConfigB64() string {
	return hub.HostGitConfigB64()
}

func spaceGitIdentity(base string, sp *space.Space) {
	// a machine that was only just started does not take commands yet
	if wait, err := space.HubSSH(base, sp.Hub, false, machineReadyScript(sp.Machine)); err == nil {
		_ = wait.Run()
	}
	if err := hub.SyncMachineGitConfig(base, sp.Hub, sp.Machine, spaceMachineUser(base, sp)); err != nil {
		ui.Warn("your git settings were not copied into %s: %v", sp.Name, err)
	}
}

// spaceBindEnsure adds the agent folder bind to a machine made before git support.
func spaceBindEnsure(base string, sp *space.Space) {
	f := "/etc/systemd/nspawn/" + sp.Machine + ".nspawn"
	if hubOK(base, sp.Hub, "sudo grep -q '^Bind=/run/vmgen/"+sp.Name+":/run/vmgen' '"+f+"' 2>/dev/null") {
		return
	}
	line := fmt.Sprintf("%s && printf '\\n[Files]\\nBind=/run/vmgen/%s:/run/vmgen\\n' >> '%s'", space.RunDirScript(sp.Name), sp.Name, f)
	if _, err := hubSudoRun(base, sp.Hub, "sh", "-c", line); err != nil {
		return
	}
	if space.MachineState(base, sp.Hub, sp.Machine) == "running" {
		ui.Info("updating %s (one-time: ssh-agent folder)", sp.Machine)
		_, _ = hubSudoRun(base, sp.Hub, "machinectl", "poweroff", sp.Machine)
		for i := 0; i < 30; i++ {
			if space.MachineState(base, sp.Hub, sp.Machine) != "running" {
				break
			}
			time.Sleep(time.Second)
		}
	}
}

var tokenRE = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)

// SpaceGitToken stores a personal access token inside the machine (never printed, never kept on this computer).
func SpaceGitToken(base string, sp *space.Space, token string) error {
	if !tokenRE.MatchString(token) {
		return ui.Die("that does not look like a token")
	}
	u := spaceMachineUser(base, sp)
	enc := b64(fmt.Sprintf("https://oauth2:%s@github.com\n", token))
	script := fmt.Sprintf("runuser -l %s -c 'git config --global credential.helper store'; echo %s | base64 -d > /home/%s/.git-credentials; chown %s: /home/%s/.git-credentials; chmod 600 /home/%s/.git-credentials; if command -v gh >/dev/null; then echo %s | base64 -d | runuser -l %s -c 'gh auth login --with-token' || true; fi", u, enc, u, u, u, u, b64(token+"\n"), u)
	_, err := spaceRoot(base, sp, script, false)
	return err
}

func spaceGit(base string, sp *space.Space, args []string) error {
	act := "status"
	if len(args) > 0 {
		act, args = args[0], args[1:]
	}
	switch act {
	case "status", "identity", "token", "token-rm":
	case "agent":
		if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
			return ui.Die("usage: vmgen space git %s agent on|off", sp.Name)
		}
		sp.SSHAgent = map[string]string{"on": "1", "off": ""}[args[0]]
		if err := sp.Save(base); err != nil {
			return ui.Die("%v", err)
		}
		if args[0] == "off" {
			spaceAgentDown(base, sp)
			ui.OK("your ssh-agent is no longer forwarded into %s", sp.Name)
			return nil
		}
		if space.MachineState(base, sp.Hub, sp.Machine) == "running" {
			spaceAgentUp(base, sp)
		}
		ui.OK("your ssh-agent is forwarded into %s while it runs: anything in the space can use your keys", sp.Name)
		return nil
	default:
		return ui.Die("usage: vmgen space git NAME [status|identity|token|token-rm|agent on|off]")
	}
	u := spaceMachineUser(base, sp)
	switch act {
	case "status":
		out, err := spaceRoot(base, sp, fmt.Sprintf(`runuser -l %s -c 'echo "identity: $(git config --global user.name) <$(git config --global user.email)>"; echo "agent keys:"; ssh-add -l 2>&1 | sed "s/^/  /"; command -v gh >/dev/null && gh auth status 2>&1 | head -3'`, u), false)
		fmt.Println(out)
		return err
	case "identity":
		spaceGitIdentity(base, sp)
		ui.OK("git identity copied into %s", sp.Name)
		return nil
	case "token":
		var t string
		if ui.IsTerminal() {
			t = readSecret("token: ")
		} else {
			b := make([]byte, 512)
			n, _ := os.Stdin.Read(b)
			t = strings.TrimSpace(string(b[:n]))
		}
		if err := SpaceGitToken(base, sp, t); err != nil {
			return err
		}
		ui.OK("token stored inside %s (https://github.com); remove it with: vmgen space git %s token-rm", sp.Name, sp.Name)
		return nil
	case "token-rm":
		_, _ = spaceRoot(base, sp, fmt.Sprintf("rm -f /home/%s/.git-credentials; runuser -l %s -c 'gh auth logout 2>/dev/null' || true", u, u), false)
		ui.OK("token removed from %s", sp.Name)
		return nil
	}
	return ui.Die("usage: vmgen space git NAME [status|identity|token|token-rm|agent on|off]")
}

// --------------------------------------------------------------------------------------------------------------- display

func displayPkgs(family string) string {
	switch family {
	case "deb":
		return "xvfb openbox x11vnc novnc websockify xterm"
	case "rpm":
		return "xorg-x11-server-Xvfb openbox x11vnc novnc python3-websockify xterm"
	}
	return "xorg-server-xvfb openbox x11vnc novnc python-websockify xterm"
}

func pkgInstallLine(family, pkgs string) string {
	switch family {
	case "deb":
		return "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq " + pkgs
	case "arch":
		return "pacman -Sy --noconfirm --needed " + pkgs
	}
	return "dnf install -y -q " + pkgs
}

func freeDPort(base string) int {
	used := map[int]bool{}
	for _, n := range space.Names(base) {
		if s2, err := space.Load(base, n); err == nil {
			used[s2.DPortInt()] = true
		}
	}
	p := 6080
	for used[p] || registry.Listening(p) {
		p++
	}
	return p
}

func displayScript(u string, dp int) string {
	n := dp - 6080 + 1
	rfb := dp - 6080 + 5901
	return fmt.Sprintf(`W=$(ls -d /usr/share/novnc /usr/share/webapps/novnc 2>/dev/null | head -1)
mk() { cat > /etc/systemd/system/$1.service; ln -sf ../$1.service /etc/systemd/system/multi-user.target.wants/$1.service; }
mkdir -p /etc/systemd/system/multi-user.target.wants
mk vmgen-xvfb <<UNIT
[Unit]
Description=vmgen desktop: X server
[Service]
User=%[1]s
ExecStart=/usr/bin/Xvfb :%[2]d -screen 0 1600x900x24 -nolisten tcp
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
mk vmgen-wm <<UNIT
[Unit]
Description=vmgen desktop: window manager
After=vmgen-xvfb.service
Requires=vmgen-xvfb.service
[Service]
User=%[1]s
Environment=DISPLAY=:%[2]d
ExecStartPre=/bin/sleep 1
ExecStart=/usr/bin/openbox
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
mk vmgen-vnc <<UNIT
[Unit]
Description=vmgen desktop: VNC server
After=vmgen-xvfb.service
Requires=vmgen-xvfb.service
[Service]
User=%[1]s
ExecStartPre=/bin/sleep 1
ExecStart=/usr/bin/x11vnc -display :%[2]d -localhost -nopw -forever -shared -noxdamage -rfbport %[4]d
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
mk vmgen-novnc <<UNIT
[Unit]
Description=vmgen desktop: noVNC (the browser side)
After=vmgen-vnc.service
[Service]
User=%[1]s
ExecStart=/usr/bin/websockify --web $W 127.0.0.1:%[3]d 127.0.0.1:%[4]d
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
`, u, n, dp, rfb)
}

// SpaceDisplayOn installs and starts the browser desktop of a space.
func SpaceDisplayOn(base string, sp *space.Space) error {
	if sp.Display == "vnc" {
		ui.Info("the desktop is already on")
		fmt.Println(space.DisplayURL(sp))
		return nil
	}
	u := spaceMachineUser(base, sp)
	dp := freeDPort(base)
	sp.Display, sp.DPort = "vnc", strconv.Itoa(dp)
	saveSpace(base, sp)
	ui.Info("installing the desktop in %s (Xvfb, openbox, x11vnc, noVNC)", sp.Name)
	if _, err := spaceRoot(base, sp, pkgInstallLine(sp.DistroFamily(), displayPkgs(sp.DistroFamily())), true); err != nil {
		sp.Display = ""
		saveSpace(base, sp)
		return ui.Die("could not install the desktop packages")
	}
	if _, err := spaceRoot(base, sp, displayScript(u, dp)+"\nsystemctl daemon-reload; systemctl enable --now vmgen-xvfb vmgen-wm vmgen-vnc vmgen-novnc", true); err != nil {
		return ui.Die("could not start the desktop")
	}
	_ = spaceEnvPush(base, sp)
	spaceBridgesUp(base, sp)
	spaceForwardOne(base, sp, dp)
	ui.OK("desktop on: %s   (GUI programs started in the space's terminal appear there: DISPLAY is set)", space.DisplayURL(sp))
	return nil
}

// SpaceDisplayOff stops the desktop.
func SpaceDisplayOff(base string, sp *space.Space) error {
	_, _ = spaceRoot(base, sp, "systemctl disable --now vmgen-novnc vmgen-vnc vmgen-wm vmgen-xvfb 2>/dev/null; true", false)
	sp.Display = ""
	saveSpace(base, sp)
	spaceBridgeDown(base, sp, sp.DPortInt())
	_ = spaceEnvPush(base, sp)
	ui.OK("desktop off")
	return nil
}

func spaceDisplay(base string, sp *space.Space, args []string) error {
	act := "url"
	if len(args) > 0 {
		act = args[0]
	}
	switch act {
	case "on":
		return SpaceDisplayOn(base, sp)
	case "off":
		return SpaceDisplayOff(base, sp)
	case "url":
		if sp.Display != "vnc" {
			return ui.Die("no desktop in %s: vmgen space display %s on", sp.Name, sp.Name)
		}
		fmt.Println(space.DisplayURL(sp))
		return nil
	}
	return ui.Die("usage: vmgen space display NAME on|off|url")
}

// ------------------------------------------------------------------------------------------------------------- kubernetes

var kubeServerRE = regexp.MustCompile(`(?m)^( *)server: https://(127\.0\.0\.1|localhost):([0-9]+)`)

// SpaceKubeLink writes a kubeconfig into the space as ~/.kube/config. Only that API port of this computer is bridged in.
func SpaceKubeLink(base string, sp *space.Space, cluster, file string) error {
	var src, cl string
	if file != "" {
		if !fileExists2(file) {
			return ui.Die("no such file: %s", file)
		}
		src = file
		cl = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		cl = regexp.MustCompile(`[^A-Za-z0-9._-]`).ReplaceAllString(cl, "")
	} else {
		var err error
		cl, err = k8s.PickCluster(base, cluster, "link")
		if err != nil {
			return err
		}
		src = filepath.Join(k8s.Dir(base, cl), "kubeconfig")
		if !fileExists2(src) {
			return ui.Die("cluster %s has no kubeconfig yet (is it up? vmgen k8s ls)", cl)
		}
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return ui.Die("%v", err)
	}
	m := kubeServerRE.FindStringSubmatch(string(data))
	if m == nil {
		return ui.Die("%s has no server on 127.0.0.1", src)
	}
	cfg := kubeServerRE.ReplaceAllString(string(data), "${1}server: https://127.0.0.1:${3}\n${1}tls-server-name: localhost")
	if !strings.Contains(cfg, "server:") {
		return ui.Die("%s does not look like a kubeconfig", src)
	}
	u := spaceMachineUser(base, sp)
	script := fmt.Sprintf("mkdir -p /home/%[1]s/.kube && echo %[2]s | base64 -d > /home/%[1]s/.kube/config && chmod 600 /home/%[1]s/.kube/config && chown -R %[1]s: /home/%[1]s/.kube", u, b64(cfg))
	if _, err := spaceRoot(base, sp, script, false); err != nil {
		return ui.Die("could not write the kubeconfig into %s", sp.Name)
	}
	sp.Kube, sp.KubePort = cl, m[3]
	saveSpace(base, sp)
	if space.MachineState(base, sp.Hub, sp.Machine) == "running" {
		spaceBridgesUp(base, sp)
	}
	ui.OK("cluster %s is linked into %s (~/.kube/config); run kubectl get nodes in its terminal", cl, sp.Name)
	return nil
}

func SpaceKubeUnlink(base string, sp *space.Space) error {
	u := spaceMachineUser(base, sp)
	if _, err := spaceRoot(base, sp, "rm -f /home/"+u+"/.kube/config", false); err != nil {
		return ui.Die("could not remove the kubeconfig")
	}
	n, _ := strconv.Atoi(sp.KubePort)
	spaceBridgeDown(base, sp, n)
	sp.Kube, sp.KubePort = "", ""
	saveSpace(base, sp)
	ui.OK("no cluster is linked to %s any more", sp.Name)
	return nil
}

func spaceKube(base string, sp *space.Space, args []string) error {
	act := "show"
	if len(args) > 0 {
		act, args = args[0], args[1:]
	}
	switch act {
	case "show":
		if sp.Kube != "" {
			fmt.Println(sp.Kube)
		} else {
			ui.Info("no cluster linked to %s (vmgen space kube %s link CLUSTER)", sp.Name, sp.Name)
		}
		return nil
	case "ls":
		for _, c := range k8s.Names(base) {
			mark := ""
			if c == sp.Kube {
				mark = "  (linked)"
			}
			fmt.Println(c + mark)
		}
		return nil
	case "link":
		if len(args) > 0 && args[0] == "--file" {
			if len(args) < 2 {
				return ui.Die("--file needs a path")
			}
			return SpaceKubeLink(base, sp, "", args[1])
		}
		return SpaceKubeLink(base, sp, firstArg(args), "")
	case "unlink":
		return SpaceKubeUnlink(base, sp)
	}
	return ui.Die("usage: vmgen space kube NAME ls|link CLUSTER|link --file FILE|unlink|show")
}

// ---------------------------------------------------------------------------------------------------------------- gui

func hubEnableX11(base, hubName string) bool {
	check := "sudo sshd -T 2>/dev/null | grep -qix 'x11forwarding yes'"
	if hubOK(base, hubName, check) {
		return true
	}
	script := `set -e
sed -i -E 's/^[[:space:]]*X11Forwarding[[:space:]]+no/X11Forwarding yes/I' /etc/ssh/sshd_config
if grep -qE '^[[:space:]]*Include[[:space:]]+.*sshd_config\.d/' /etc/ssh/sshd_config 2>/dev/null; then
  mkdir -p /etc/ssh/sshd_config.d
  printf 'X11Forwarding yes\n' > /etc/ssh/sshd_config.d/10-vmgen-x11.conf
elif ! grep -qiE '^[[:space:]]*X11Forwarding[[:space:]]+yes' /etc/ssh/sshd_config; then
  printf '\nX11Forwarding yes\n' >> /etc/ssh/sshd_config
fi
systemctl reload sshd 2>/dev/null || systemctl reload ssh 2>/dev/null || systemctl restart sshd 2>/dev/null || systemctl restart ssh 2>/dev/null || true`
	_, _ = hubRun(base, hubName, "echo '"+b64(script)+"' | base64 -d | sudo bash")
	return hubOK(base, hubName, check)
}

// spaceGUI runs a program in the space and shows its window on this computer (X11 over ssh).
func spaceGUI(base string, sp *space.Space, args []string) error {
	flag := "-X"
	for len(args) > 0 {
		if args[0] == "--trusted" {
			flag = "-Y"
			args = args[1:]
		} else if args[0] == "--" {
			args = args[1:]
			break
		} else if strings.HasPrefix(args[0], "-") {
			return ui.Die("unknown option: %s", args[0])
		} else {
			break
		}
	}
	if len(args) == 0 {
		return ui.Die("usage: vmgen space gui %s [--trusted] COMMAND [ARGS...]   (for example: vmgen space gui %s xterm)", sp.Name, sp.Name)
	}
	if os.Getenv("DISPLAY") == "" {
		return ui.Die("no DISPLAY on this computer: run this from a graphical session (Wayland desktops work through XWayland)")
	}
	if err := hub.WaitMachine(base, sp.Hub, sp.Machine); err != nil {
		return ui.Die("%v", err)
	}
	u := spaceMachineUser(base, sp)
	fam := hub.HubFamily(base, sp.Hub)
	xpk := "xauth"
	switch fam {
	case "rpm":
		xpk = "xorg-x11-xauth"
	case "arch":
		xpk = "xorg-xauth"
	}
	if !hubOK(base, sp.Hub, "command -v xauth >/dev/null 2>&1 || sudo sh -c "+sh.Quote(hubInstallLine(fam, xpk))) {
		return ui.Die("could not install xauth in %s", sp.Hub)
	}
	if !hubEnableX11(base, sp.Hub) {
		return ui.Die("could not enable X11 forwarding in %s (add 'X11Forwarding yes' to its sshd, then reload sshd)", sp.Hub)
	}
	inner := `export DISPLAY=$1; export XAUTHORITY=/run/vmgen/xauth; shift; cd /workspace 2>/dev/null; exec "$@"`
	var q []string
	for _, a := range args {
		q = append(q, sh.Quote(a))
	}
	xBridge, err := hub.BridgeScript(sp.Machine, []hub.Bridge{{Port: 6999, Out: true}}) // 6999 stands for 6000+display
	if err != nil {
		return ui.Die("%v", err)
	}
	remote := "d=/run/vmgen/" + sp.Name + `; [ -n "$DISPLAY" ] || { echo 'X11 forwarding is not active in the hub (is X11Forwarding on in its sshd?)' >&2; exit 97; }; rm -f $d/xauth; ` +
		`xauth nlist "$DISPLAY" | sed -e 's/^..../ffff/' | xauth -f $d/xauth nmerge - 2>/dev/null; chmod 644 $d/xauth; ` +
		`n=${DISPLAY##*:}; n=${n%%.*}; echo ` + b64(xBridge) + ` | base64 -d | sed "s/6999/$((6000+n))/g" | sudo bash >/dev/null; ` +
		"sudo machinectl shell " + u + "@" + sp.Machine + " /bin/bash -c " + sh.Quote(inner) + ` _ "$DISPLAY" ` + strings.Join(q, " ")
	hm, err := registry.Load(base, sp.Hub)
	if err != nil {
		return ui.Die("%v", err)
	}
	a := []string{flag, "-o", "ForwardX11Timeout=596h", "-p", hm.Port, "-i", hm.KeyPath()}
	a = append(a, vmrun.SSHOpts...)
	a = append(a, "-o", "BatchMode=yes", hm.VMUser+"@localhost", remote)
	c := exec.Command("ssh", a...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return &ui.Fatal{Code: ee.ExitCode()}
		}
		return ui.Die("ssh: %v", err)
	}
	return nil
}

// ------------------------------------------------------------------------------------------------- start extras, repair, rebuild

// spaceStartExtras brings back everything that belongs to a running space: agent, git identity, services, variables, tunnels.
func spaceStartExtras(base string, sp *space.Space) {
	spaceBindEnsure(base, sp)
	spaceAgentUp(base, sp)
	spaceGitIdentity(base, sp)
	if sp.Agents == "1" {
		if err := spaceAgentsApply(base, sp); err != nil {
			ui.Warn("agents in %s are not set up: %v", sp.Name, err)
		}
	}
	if len(space.SvcPairs(sp)) > 0 {
		SpaceSvcResume(base, sp)
	}
	if len(space.SvcPairs(sp)) > 0 || sp.Display == "vnc" {
		_ = spaceEnvPush(base, sp)
	}
	SpaceForwardAll(base, sp)
}

func spaceRepair(base string, sp *space.Space) error {
	if _, err := startSpace(sp); err != nil {
		return err
	}
	sp, _ = loadSpace(base, sp.Name)
	if err := spaceEnvPush(base, sp); err != nil {
		return ui.Die("could not write the variables into %s", sp.Name)
	}
	ui.OK("%s repaired (network sharing, agent folder, services, variables, tunnels)", sp.Name)
	return nil
}

// spaceRebuild makes the machine again from the space's settings; the project folder and the service data stay.
func spaceRebuild(base string, sp *space.Space, yes bool) error {
	if !yes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to rebuild without -y when not on a terminal")
		}
		if !prompt.Confirm(fmt.Sprintf("Rebuild '%s' from its settings (packages inside the machine that are not in the recipe are lost; your folder is not touched)?", sp.Name)) {
			ui.Info("cancelled")
			return nil
		}
	}
	keep := *sp
	// the machine goes away, the settings (ports, services, desktop, ...) are put back after the build
	if err := hub.RemoveMachine(base, sp.Hub, sp.Machine); err != nil {
		return ui.Die("rebuild stopped: the old machine could not be removed (%v); nothing was changed", err)
	}
	_ = sp.Remove(base)
	args := []string{keep.Folder, "-n", keep.Name, "-d", keep.Distro, "--hub", keep.Hub, "--port", keep.Port, "--no-spec"}
	if keep.Tools != "" {
		args = append(args, "-t", strings.ReplaceAll(keep.Tools, " ", ","))
	}
	if keep.Packages != "" {
		args = append(args, "-p", keep.Packages)
	}
	if keep.Extensions != "" {
		args = append(args, "-x", strings.ReplaceAll(keep.Extensions, " ", ","))
	}
	if keep.HasEditor() {
		args = append(args, "--editor")
	}
	if strings.Contains(" "+keep.Packages+" ", " neovim ") {
		args = append(args, "--extras") // its packages are in the record; this also lets the dotfiles set up Neovim
	}
	if keep.Dotfiles != "" {
		args = append(args, "--dotfiles", keep.Dotfiles)
	}
	if err := cmdSpaceCreate(args); err != nil {
		_ = keep.Save(base) // keep the settings so that "space rebuild -y" can be tried again
		return ui.Die("rebuild failed (vmgen space rebuild %s -y to try again): %v", keep.Name, err)
	}
	fresh, err := loadSpace(base, keep.Name)
	if err != nil {
		return err
	}
	fresh.Services, fresh.SvcPorts, fresh.Ports, fresh.Display, fresh.DPort, fresh.Autostart, fresh.Kube, fresh.SSHPort =
		keep.Services, keep.SvcPorts, keep.Ports, keep.Display, keep.DPort, keep.Autostart, keep.Kube, keep.SSHPort
	saveSpace(base, fresh)
	if _, err := startSpace(fresh); err == nil {
		spaceStartExtras(base, fresh)
	}
	ui.OK("space %s rebuilt", keep.Name)
	return nil
}

// -------------------------------------------------------------------------------------------------------------- dispatcher

// cmdSpaceMore routes git, svc, env, display, kube, gui, rebuild and repair; ok says whether sub was one of them.
func cmdSpaceMore(sub string, args []string) (bool, error) {
	switch sub {
	case "agents", "git", "svc", "services", "display", "kube", "gui", "env", "rebuild", "repair":
	default:
		return false, nil
	}
	base := registry.Base()
	n, err := resolveSpaceName(base, firstArg(args), sub)
	if err != nil {
		return true, err
	}
	if len(args) > 0 {
		args = args[1:]
	}
	sp, err := loadSpace(base, n)
	if err != nil {
		return true, err
	}
	switch sub {
	case "agents":
		return true, spaceAgents(base, sp, args)
	case "git":
		return true, spaceGit(base, sp, args)
	case "svc", "services":
		return true, spaceSvc(base, sp, args)
	case "display":
		return true, spaceDisplay(base, sp, args)
	case "kube":
		return true, spaceKube(base, sp, args)
	case "gui":
		return true, spaceGUI(base, sp, args)
	case "env":
		for _, l := range space.EnvLines(sp) {
			fmt.Println(l)
		}
		return true, nil
	case "rebuild":
		yes := false
		for _, a := range args {
			if a == "-y" || a == "--yes" {
				yes = true
			}
		}
		return true, spaceRebuild(base, sp, yes)
	case "repair":
		return true, spaceRepair(base, sp)
	}
	return false, nil
}

// readSecret reads a line from the terminal without showing it.
func readSecret(label string) string {
	fmt.Fprint(os.Stderr, label)
	off := exec.Command("stty", "-echo")
	off.Stdin = os.Stdin
	_ = off.Run()
	defer func() {
		on := exec.Command("stty", "echo")
		on.Stdin = os.Stdin
		_ = on.Run()
		fmt.Fprintln(os.Stderr)
	}()
	b := make([]byte, 512)
	n, _ := os.Stdin.Read(b)
	return strings.TrimSpace(string(b[:n]))
}
