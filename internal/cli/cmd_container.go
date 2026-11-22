package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"vmgen/internal/box"
	"vmgen/internal/hub"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

func init() {
	register(cmdContainer, "container")
	register(cmdContainers, "containers")
}

func cmdContainer(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "ls", "list":
		return cmdContainerLs(args)
	case "run", "create":
		return cmdContainerRun(args)
	case "start", "stop", "rm", "remove", "logs", "exec", "shell":
		return cmdContainerAct(sub, args)
	case "-h", "--help":
		fmt.Println("usage: vmgen container run NAME IMAGE [-p 8080:80] [-e K=V] [-v HOST:GUEST[:ro]] [--restart] [--host-network] [-- cmd...]")
		fmt.Println("       vmgen container ls [--json]")
		fmt.Println("       vmgen container start|stop|rm [-y] NAME")
		fmt.Println("       vmgen container logs [-f] [--tail 200] NAME")
		fmt.Println("       vmgen container exec NAME -- cmd...")
		fmt.Println("       vmgen container shell NAME")
		return nil
	default:
		return ui.Die("usage: vmgen container run|ls|start|stop|rm|logs|exec|shell NAME")
	}
}

func cmdContainerLs(args []string) error {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}

	rows, err := box.ListRows("vmgen")
	if err != nil {
		return ui.Die("%v", err)
	}

	if jsonOut {
		if rows == nil {
			rows = []box.ContainerRow{}
		}
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if len(rows) == 0 {
		ui.Info("none yet")
		return nil
	}

	var b strings.Builder
	b.WriteString("NAME\tSTATE\tIMAGE\tPORTS\n")
	for _, r := range rows {
		ports := r.Ports
		if ports == "" {
			ports = "-"
		}
		b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\n", r.Name, r.State, r.Image, ports))
	}
	tsvOut(b.String())
	return nil
}

func cmdContainerRun(args []string) error {
	name := ""
	img := ""
	var ports []string
	var envs []string
	var vols []string
	restart := false
	hostNet := false
	var cmd []string

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "-p":
			if i+1 >= len(args) {
				return ui.Die("-p requires an argument")
			}
			ports = append(ports, args[i+1])
			i++
		case "-e", "--env":
			if i+1 >= len(args) {
				return ui.Die("-e requires an argument")
			}
			envs = append(envs, args[i+1])
			i++
		case "-v":
			if i+1 >= len(args) {
				return ui.Die("-v requires an argument")
			}
			vols = append(vols, args[i+1])
			i++
		case "--restart":
			restart = true
		case "-N", "--host-network":
			hostNet = true
		case "--":
			cmd = args[i+1:]
			i = len(args)
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else if img == "" {
				img = a
			} else {
				return ui.Die("unexpected argument: %s (put command after --)", a)
			}
		}
		i++
	}

	if name == "" || img == "" {
		return ui.Die("usage: vmgen container run NAME IMAGE [-p 8080:80] [-e K=V] [-v HOST:GUEST[:ro]] [--restart] [--host-network] [-- cmd...]")
	}

	if err := box.ValidateName(name); err != nil {
		return ui.Die("%v", err)
	}

	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	if box.Exists("vmgen", name) {
		return ui.Die("container '%s' already exists", name)
	}

	var runArgs []string
	portRe := regexp.MustCompile(`^([0-9]{1,5}):([0-9]{1,5})$`)
	for _, p := range ports {
		m := portRe.FindStringSubmatch(p)
		if m == nil {
			return ui.Die("port '%s': use HOST:CONTAINER, e.g. 8080:80", p)
		}
		runArgs = append(runArgs, "-p", fmt.Sprintf("127.0.0.1:%s:%s", m[1], m[2]))
	}

	for _, e := range envs {
		if !envVarRegex.MatchString(e) {
			return ui.Die("bad variable: %s (use KEY=VALUE)", e)
		}
		runArgs = append(runArgs, "-e", e)
	}

	home := os.Getenv("HOME")
	volRe := regexp.MustCompile(`^(/[^:]+|~/[^:]*):(/[^:]+)(:ro|:rw)?$`)
	for _, v := range vols {
		if !volRe.MatchString(v) {
			return ui.Die("volume '%s': use /host/path:/in/container[:ro]", v)
		}
		if strings.HasPrefix(v, "~/") {
			v = home + v[1:]
		}
		runArgs = append(runArgs, "-v", v)
	}

	if restart {
		runArgs = append(runArgs, "--restart", "unless-stopped")
	}
	if hostNet {
		runArgs = append(runArgs, "--network", "host")
	}

	fullArgs := append([]string{"run", "-d", "--name", name, "--label", "vmgen.managed=1"}, runArgs...)
	fullArgs = append(fullArgs, img)
	fullArgs = append(fullArgs, cmd...)

	c := exec.Command(eng, fullArgs...)
	if err := c.Run(); err != nil {
		return ui.Die("could not start %s: %v", name, err)
	}

	ui.OK("container %s is running from %s", name, img)
	return nil
}

func containerPick(sub string) (string, error) {
	rows, err := box.ListRows("vmgen")
	if err != nil || len(rows) == 0 {
		return "", ui.Die("nothing to %s", sub)
	}
	var choices []string
	for _, r := range rows {
		if sub == "start" && r.State == "running" {
			continue
		}
		if (sub == "stop" || sub == "logs" || sub == "exec" || sub == "shell") && r.State == "stopped" {
			continue
		}
		choices = append(choices, r.Name)
	}
	if len(choices) == 0 {
		return "", ui.Die("no containers available to %s", sub)
	}
	if len(choices) == 1 {
		return choices[0], nil
	}
	if !ui.IsTerminal() {
		return "", ui.Die("a name is required (%s)", strings.Join(choices, ", "))
	}
	picked := prompt.Choose(fmt.Sprintf("Select one to %s:", sub), choices)
	if picked == "" {
		return "", ui.Die("cancelled")
	}
	return picked, nil
}

func cmdContainerAct(sub string, args []string) error {
	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	name := ""
	var rest []string
	forceYes := false
	follow := false
	tail := "200"

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--":
			rest = args[i+1:]
			i = len(args)
		case "-y", "--yes":
			forceYes = true
		case "-f", "--follow":
			follow = true
		case "--tail":
			if i+1 >= len(args) {
				return ui.Die("--tail requires an argument")
			}
			tail = args[i+1]
			i++
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			if name == "" {
				name = a
			} else {
				rest = append(rest, a)
			}
		}
		i++
	}

	if sub == "rm" || sub == "remove" {
		var targets []string
		if name != "" {
			targets = append([]string{name}, rest...)
		} else {
			rows, err := box.ListRows("vmgen")
			if err != nil || len(rows) == 0 {
				return ui.Die("no containers found")
			}
			var opts []string
			for _, r := range rows {
				opts = append(opts, r.Name+"\t"+r.Image+" ("+r.State+")")
			}
			picked := prompt.MultiChoose("Select containers to remove (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
			if len(picked) == 0 {
				ui.Info("cancelled")
				return nil
			}
			targets = picked
		}

		if !forceYes {
			if !ui.IsTerminal() {
				return ui.Die("refusing to delete without -y when not on a terminal")
			}
			msg := fmt.Sprintf("Delete %d container(s) (%s)?", len(targets), strings.Join(targets, ", "))
			if len(targets) == 1 {
				msg = fmt.Sprintf("Delete container '%s'?", targets[0])
			}
			if !prompt.Confirm(msg) {
				ui.Info("cancelled")
				return nil
			}
		}

		for _, cName := range targets {
			if err := exec.Command(eng, "rm", "-f", cName).Run(); err != nil {
				ui.Warn("failed to remove %s: %v", cName, err)
				continue
			}
			ui.OK("removed %s", cName)
		}
		return nil
	}

	if sub == "stop" {
		var targets []string
		if name != "" {
			targets = append([]string{name}, rest...)
		} else {
			rows, err := box.ListRows("vmgen")
			if err != nil || len(rows) == 0 {
				return ui.Die("no containers found")
			}
			var running []string
			var opts []string
			for _, r := range rows {
				if r.State == "running" {
					running = append(running, r.Name)
					opts = append(opts, r.Name+"\t"+r.Image)
				}
			}
			if len(running) == 0 {
				ui.Info("no containers are currently running")
				return nil
			}
			if len(running) == 1 {
				targets = running
			} else {
				if !ui.IsTerminal() {
					return ui.Die("container name required (running: %s)", strings.Join(running, ", "))
				}
				picked := prompt.MultiChoose("Select containers to stop (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
				if len(picked) == 0 {
					ui.Info("cancelled")
					return nil
				}
				targets = picked
			}
		}

		for _, cName := range targets {
			if err := exec.Command(eng, "stop", cName).Run(); err != nil {
				ui.Warn("failed to stop %s: %v", cName, err)
				continue
			}
			ui.OK("%s stopped", cName)
		}
		return nil
	}

	if name == "" {
		picked, err := containerPick(sub)
		if err != nil {
			return err
		}
		name = picked
	}

	if err := box.ValidateName(name); err != nil {
		return ui.Die("%v", err)
	}
	if !box.Exists("vmgen", name) {
		return ui.Die("no container '%s' made by vmgen (vmgen container ls)", name)
	}

	switch sub {
	case "start":
		if err := exec.Command(eng, "start", name).Run(); err != nil {
			return ui.Die("failed to start %s: %v", name, err)
		}
		ui.OK("%s started", name)
		return nil
	case "logs":
		logArgs := []string{"logs", "--tail", tail}
		if follow {
			logArgs = append(logArgs, "-f")
		}
		logArgs = append(logArgs, name)
		c := exec.Command(eng, logArgs...)
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	case "exec":
		if len(rest) == 0 {
			return ui.Die("usage: vmgen container exec NAME -- COMMAND...")
		}
		execArgs := []string{"exec"}
		if ui.IsTerminal() {
			execArgs = append(execArgs, "-it")
		}
		execArgs = append(execArgs, name)
		execArgs = append(execArgs, rest...)
		c := exec.Command(eng, execArgs...)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	case "shell":
		c := exec.Command(eng, "exec", "-it", name, "sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh")
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	}
	return nil
}

// -----------------------------------------------------------------------------------------
// vmgen containers: Container manager inside Hub VM
// -----------------------------------------------------------------------------------------

const (
	ctrFmtPS   = `{{.ID}}|{{.Names}}|{{.Image}}|{{.State}}|{{.Status}}|{{.Ports}}`
	ctrFmtImg  = `{{.ID}}|{{.Repository}}|{{.Tag}}|{{.Size}}|{{.CreatedSince}}`
	ctrFmtNet  = `{{.ID}}|{{.Name}}|{{.Driver}}`
	ctrFmtVol  = `{{.Name}}|{{.Driver}}`
	ctrFmtStat = `{{.Name}}|{{.CPUPerc}}|{{.MemUsage}}|{{.NetIO}}`
	ctrFmtDF   = `{{.Type}}|{{.TotalCount}}|{{.Active}}|{{.Size}}|{{.Reclaimable}}`
)

func cmdContainers(args []string) error {
	hubName := ""
	raw := false
	var rest []string

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--hub":
			if i+1 >= len(args) {
				return ui.Die("--hub requires an argument")
			}
			hubName = args[i+1]
			i++
		case "--raw":
			raw = true
		case "-h", "--help":
			fmt.Println("usage: vmgen containers [--hub HUB] [--raw] ls|start|stop|restart|kill|rm|logs|inspect|stats|exec|images|pull|rmi|networks|volumes|df")
			return nil
		default:
			rest = append(rest, a)
		}
		i++
	}

	base := registry.Base()
	h, err := hub.PickHub(base, hubName)
	if err != nil {
		return err
	}

	act := "ls"
	var actArgs []string
	if len(rest) > 0 {
		act = rest[0]
		actArgs = rest[1:]
	}

	e := "podman" // hub engine default

	switch act {
	case "ls", "list", "ps":
		cmd, err := space.HubSudo(base, h, false, e, "ps", "-a", "--format", ctrFmtPS)
		if err != nil {
			return ui.Die("%v", err)
		}
		out, _ := cmd.Output()
		ctrTable(string(out), "ID|NAME|IMAGE|STATE|STATUS|PORTS", raw)
		return nil

	case "start", "stop", "restart", "kill", "pause", "unpause":
		if len(actArgs) == 0 {
			return ui.Die("usage: vmgen containers %s NAME...", act)
		}
		for _, n := range actArgs {
			if err := box.ValidateName(n); err != nil {
				return ui.Die("bad container name: %s", n)
			}
			cmd, err := space.HubSudo(base, h, false, e, act, n)
			if err != nil || cmd.Run() != nil {
				return ui.Die("%s %s failed", act, n)
			}
			ui.OK("%s: %s", n, act)
		}
		return nil

	case "rm", "remove":
		if len(actArgs) == 0 {
			return ui.Die("usage: vmgen containers rm NAME...")
		}
		for _, n := range actArgs {
			if err := box.ValidateName(n); err != nil {
				return ui.Die("bad container name: %s", n)
			}
			cmd, err := space.HubSudo(base, h, false, e, "rm", "-f", n)
			if err != nil || cmd.Run() != nil {
				return ui.Die("rm %s failed", n)
			}
			ui.OK("%s removed", n)
		}
		return nil

	case "logs":
		tail := "200"
		follow := false
		var target string
		j := 0
		for j < len(actArgs) {
			a := actArgs[j]
			switch a {
			case "-f", "--follow":
				follow = true
			case "--tail":
				if j+1 >= len(actArgs) {
					return ui.Die("--tail requires an argument")
				}
				tail = actArgs[j+1]
				j++
			default:
				target = a
			}
			j++
		}
		if target == "" {
			return ui.Die("usage: vmgen containers logs [-f] [--tail N] NAME")
		}
		logCmdArgs := []string{e, "logs", "--tail", tail}
		if follow {
			logCmdArgs = append(logCmdArgs, "-f")
		}
		logCmdArgs = append(logCmdArgs, target)
		cmd, err := space.HubSudo(base, h, false, logCmdArgs...)
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()

	case "inspect":
		if len(actArgs) == 0 {
			return ui.Die("usage: vmgen containers inspect NAME")
		}
		cmd, err := space.HubSudo(base, h, false, e, "inspect", actArgs[0])
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()

	case "stats":
		cmd, err := space.HubSudo(base, h, false, e, "stats", "--no-stream", "--format", ctrFmtStat)
		if err != nil {
			return ui.Die("%v", err)
		}
		out, _ := cmd.Output()
		ctrTable(string(out), "NAME|CPU|MEMORY|NETWORK", raw)
		return nil

	case "exec", "shell":
		if len(actArgs) == 0 {
			return ui.Die("usage: vmgen containers exec NAME [COMMAND...]")
		}
		n := actArgs[0]
		execCmd := actArgs[1:]
		var hubArgs []string
		if len(execCmd) > 0 {
			hubArgs = append([]string{e, "exec", "-it", n}, execCmd...)
		} else {
			hubArgs = []string{e, "exec", "-it", n, "sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh"}
		}
		cmd, err := space.HubSudo(base, h, true, hubArgs...)
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()

	case "images":
		cmd, err := space.HubSudo(base, h, false, e, "images", "--format", ctrFmtImg)
		if err != nil {
			return ui.Die("%v", err)
		}
		out, _ := cmd.Output()
		ctrTable(string(out), "ID|REPOSITORY|TAG|SIZE|CREATED", raw)
		return nil

	case "pull":
		if len(actArgs) == 0 {
			return ui.Die("usage: vmgen containers pull IMAGE")
		}
		cmd, err := space.HubSudo(base, h, false, e, "pull", actArgs[0])
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()

	case "rmi":
		if len(actArgs) == 0 {
			return ui.Die("usage: vmgen containers rmi IMAGE...")
		}
		for _, img := range actArgs {
			cmd, err := space.HubSudo(base, h, false, e, "rmi", img)
			if err != nil || cmd.Run() != nil {
				return ui.Die("rmi %s failed", img)
			}
			ui.OK("%s removed", img)
		}
		return nil

	case "networks", "network", "net":
		if len(actArgs) > 0 && actArgs[0] == "rm" {
			for _, n := range actArgs[1:] {
				cmd, _ := space.HubSudo(base, h, false, e, "network", "rm", n)
				if cmd != nil && cmd.Run() == nil {
					ui.OK("network %s removed", n)
				}
			}
			return nil
		}
		cmd, err := space.HubSudo(base, h, false, e, "network", "ls", "--format", ctrFmtNet)
		if err != nil {
			return ui.Die("%v", err)
		}
		out, _ := cmd.Output()
		ctrTable(string(out), "ID|NAME|DRIVER", raw)
		return nil

	case "volumes", "volume", "vol":
		if len(actArgs) > 0 && actArgs[0] == "rm" {
			for _, n := range actArgs[1:] {
				cmd, _ := space.HubSudo(base, h, false, e, "volume", "rm", n)
				if cmd != nil && cmd.Run() == nil {
					ui.OK("volume %s removed", n)
				}
			}
			return nil
		}
		cmd, err := space.HubSudo(base, h, false, e, "volume", "ls", "--format", ctrFmtVol)
		if err != nil {
			return ui.Die("%v", err)
		}
		out, _ := cmd.Output()
		ctrTable(string(out), "NAME|DRIVER", raw)
		return nil

	case "df", "disk":
		cmd, err := space.HubSudo(base, h, false, e, "system", "df", "--format", ctrFmtDF)
		if err != nil {
			return ui.Die("%v", err)
		}
		out, _ := cmd.Output()
		ctrTable(string(out), "TYPE|TOTAL|ACTIVE|SIZE|RECLAIMABLE", raw)
		return nil

	case "version":
		cmd, err := space.HubSudo(base, h, false, e, "--version")
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()

	case "prune":
		cmd, err := space.HubSudo(base, h, false, e, "system", "prune", "-f")
		if err != nil {
			return ui.Die("%v", err)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()

	default:
		return ui.Die("usage: vmgen containers [--hub HUB] [--raw] ls|start|stop|restart|kill|rm|logs|inspect|stats|exec|images|pull|rmi|networks|volumes|df|prune")
	}
}

func ctrTable(text, header string, raw bool) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	if raw {
		for _, l := range lines {
			fmt.Println(l)
		}
		return
	}
	var b strings.Builder
	b.WriteString(strings.ReplaceAll(header, "|", "\t") + "\n")
	for _, l := range lines {
		b.WriteString(strings.ReplaceAll(l, "|", "\t") + "\n")
	}
	tsvOut(b.String())
}
