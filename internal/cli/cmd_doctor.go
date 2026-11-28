package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vmgen/internal/hostdeps"
	"vmgen/internal/k8s"
	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

// vmgen doctor [--host] [--fix]
func cmdDoctor(args []string) error {
	hostOnly := false
	for _, a := range args {
		if a == "--host" {
			hostOnly = true
		}
	}

	nixenv.Ensure()
	base := registry.Base()

	fmt.Println("## host")
	bad := 0
	for _, c := range hostdeps.Checks(base) {
		text := c.Text
		if c.Fix != "" {
			text += "  -> " + c.Fix
		}
		switch c.Status {
		case hostdeps.OK:
			ui.OK("%s", text)
		case hostdeps.Info:
			ui.Info("%s", text)
		case hostdeps.Warn:
			ui.Warn("%s", text)
		case hostdeps.Bad:
			bad++
			ui.Warn("%s", text)
		}
	}

	if hostOnly {
		if bad > 0 {
			ui.Warn("%d host problem(s) block vmgen from working properly", bad)
			return &ui.Fatal{Code: 1}
		}
		return nil
	}

	if os.Getenv("SSH_AUTH_SOCK") != "" {
		ui.OK("ssh-agent with a key (git push from spaces)")
	} else {
		ui.Warn("ssh-agent with a key (git push from spaces)  -> start your agent and run ssh-add")
	}

	var hubs []string
	for _, n := range registry.Names(base) {
		if m, err := registry.Load(base, n); err == nil && m.Hub == "1" {
			hubs = append(hubs, n)
		}
	}

	if len(hubs) == 0 {
		ui.Info("no hub yet (vmgen hub create)")
	}

	for _, h := range hubs {
		fmt.Printf("## hub %s\n", h)
		m, _ := registry.Load(base, h)
		if !registry.Listening(m.PortInt()) {
			ui.Info("  not running (it starts when needed; vmgen start %s)", h)
			continue
		}

		if cmd, err := space.HubSSH(base, h, false, "true"); err == nil && cmd.Run() == nil {
			ui.OK("  reachable over ssh")
		} else {
			ui.Warn("  reachable over ssh  -> vmgen ssh %s", h)
			bad++
		}

		if cmd, err := space.HubSSH(base, h, false, "mountpoint", "-q", "/var/lib/machines"); err == nil && cmd.Run() == nil {
			ui.OK("  machine disk mounted at /var/lib/machines")
		} else {
			ui.Warn("  machine disk mounted at /var/lib/machines  -> the hub's data disk is missing")
			bad++
		}

		sv := 0
		if cmd, err := space.HubSSH(base, h, false, "systemd-nspawn", "--version"); err == nil {
			if out, err := cmd.Output(); err == nil {
				fields := strings.Fields(string(out))
				if len(fields) >= 2 {
					part := strings.Split(fields[1], ".")[0]
					sv, _ = strconv.Atoi(part)
				}
			}
		}
		if sv >= 230 {
			ui.OK("  systemd %d (needs 230+)", sv)
		} else if sv > 0 {
			ui.Warn("  systemd %d (needs 230+)", sv)
			bad++
		}

		for _, sn := range space.Names(base) {
			sp, err := space.Load(base, sn)
			if err != nil || sp.Hub != h {
				continue
			}
			st := space.MachineState(base, h, sp.Machine)
			if st != "running" {
				ui.Info("  space %s: stopped", sn)
				continue
			}
			if !sp.HasEditor() {
				ui.OK("  space %s: running (no browser editor)", sn)
				continue
			}
			if cmd, err := space.HubSSH(base, h, false, fmt.Sprintf("sudo nsenter --net=/run/netns/vmg-%s ss -ltn | grep -q ':%d '", sp.Machine, sp.PortInt())); err == nil && cmd.Run() == nil {
				ui.OK("  space %s: editor listening", sn)
			} else {
				ui.Warn("  space %s: editor listening  -> vmgen space repair %s", sn, sn)
				bad++
			}
			if registry.Listening(sp.PortInt()) {
				ui.OK("  space %s: editor reachable on this computer", sn)
			} else {
				ui.Warn("  space %s: editor reachable on this computer  -> vmgen space repair %s", sn, sn)
				bad++
			}
		}
	}

	fmt.Println("## clusters")
	names := k8s.Names(base)
	for _, kName := range names {
		swSock := filepath.Join(k8s.Dir(base, kName), "sw.sock")
		if st, err := os.Stat(swSock); err == nil && st.Mode()&os.ModeSocket != 0 {
			ui.OK("cluster %s: network switch running", kName)
		} else {
			ui.Warn("cluster %s: network switch not running  -> vmgen k8s start %s", kName, kName)
			bad++
		}
	}

	if bad > 0 {
		ui.Warn("%d thing(s) to look at", bad)
		return &ui.Fatal{Code: 1}
	}
	ui.OK("everything looks fine")
	return nil
}
