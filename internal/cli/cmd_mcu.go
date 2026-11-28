package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"vmgen/internal/hub"
	"vmgen/internal/mcu"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

func init() { register(cmdMcu, "mcu") }

const mcuUsage = `usage: vmgen mcu setup [NAME]            install Ghostboard and PlatformIO in a space
       vmgen mcu open  [NAME]            start Ghostboard in the space, forward its port, open the browser
       vmgen mcu run   [NAME] [--env E]  pio run, then ghostboard run --watch (in the space)
       vmgen mcu stop  [NAME]            stop Ghostboard in the space

Ghostboard comes from a built checkout: GHOSTBOARD_DIR=/path or: vmgen config ghostboard_dir /path
(vmgen copies it once into the shared tool store and never changes it). Make a ready space with:
  vmgen space new NAME FOLDER --kind mcu`

func cmdMcu(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(mcuUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	env := ""
	var pos []string
	for i := 0; i < len(rest); i++ {
		if rest[i] == "--env" && i+1 < len(rest) {
			env = rest[i+1]
			i++
		} else {
			pos = append(pos, rest[i])
		}
	}
	if env != "" && !mcu.ValidEnv(env) {
		return ui.Die("bad --env '%s'", env)
	}
	name := ""
	if len(pos) > 0 {
		name = pos[0]
	}
	base := registry.Base()
	spName, err := resolveSpaceName(base, name, "use for microcontrollers")
	if err != nil {
		return err
	}
	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}
	switch sub {
	case "setup":
		return mcuSetup(base, sp)
	case "open":
		return mcuOpen(base, sp)
	case "run":
		return mcuRun(base, sp, env)
	case "stop":
		_, err := spaceRoot(base, sp, "systemctl stop ghostboard.service", false)
		if err != nil {
			return ui.Die("could not stop Ghostboard in %s: %v", sp.Name, err)
		}
		ui.OK("Ghostboard stopped in %s", sp.Name)
		return nil
	}
	return ui.Die("%s", mcuUsage)
}

// mcuSetup copies Ghostboard into the shared tool store (once per build), then installs the wrappers, PlatformIO
// and the service in the space.
func mcuSetup(base string, sp *space.Space) error {
	stamp, err := mcu.Install(base, mcu.Dir())
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.Info("Ghostboard %s is in the shared tool store (read-only for every space)", stamp)
	ensureHubToolShares(base, sp.Hub)
	if _, err := startSpace(sp); err != nil {
		return err
	}
	u := hub.MachineUser(base, sp.Hub, sp.Machine)
	if u == "" {
		u = spaceUser()
	}
	if !usernameRegex.MatchString(u) {
		return ui.Die("the user name %q is not a plain Linux user name", u)
	}
	ui.Info("installing PlatformIO once into the shared cache (the first time takes a few minutes) and the Ghostboard service")
	if _, err := spaceRoot(base, sp, mcu.SetupScript(u), true); err != nil {
		return ui.Die("setup failed in %s: %v", sp.Name, err)
	}
	ui.OK("%s is ready for microcontroller work: vmgen mcu open %s", sp.Name, sp.Name)
	return nil
}

// mcuPortWait is a remote loop: print the port of the ghostboard service as soon as it listens.
func mcuPortWait() string {
	return "systemctl start ghostboard.service\nfor i in $(seq 1 120); do p=$(\n" + mcu.PortScript + ")\n[ -n \"$p\" ] && { echo \"VMGEN:PORT=$p\"; exit 0; }\nsleep 0.5\ndone\nexit 1\n"
}

func mcuOpen(base string, sp *space.Space) error {
	if _, err := startSpace(sp); err != nil {
		return err
	}
	if out, _ := spaceRoot(base, sp, "[ -x /usr/local/bin/ghostboard ] && [ -f /etc/systemd/system/ghostboard.service ] && echo VMGEN:READY", false); !strings.Contains(out, "VMGEN:READY") {
		ui.Info("%s is not set up for Ghostboard yet", sp.Name)
		if err := mcuSetup(base, sp); err != nil {
			return err
		}
	}
	out, err := spaceRoot(base, sp, mcuPortWait(), false)
	port := ""
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(strings.TrimSpace(l), "VMGEN:PORT="); ok {
			port = p
		}
	}
	if err != nil || !mcu.ValidPort(port) {
		return ui.Die("Ghostboard did not start in %s (look: vmgen space shell %s, then: journalctl -u ghostboard)", sp.Name, sp.Name)
	}
	n, _ := strconv.Atoi(port)
	// bridge the space's 127.0.0.1:PORT to the hub's, then the usual forward carries it to this computer
	if script, err := hub.BridgeScript(sp.Machine, []hub.Bridge{{Port: n}}); err == nil {
		if out, err := hubSudoRun(base, sp.Hub, "bash", "-c", script); err != nil || strings.Contains(out, "VMGEN:BUSY") {
			return ui.Die("port %d of %s could not be bridged: %s", n, sp.Name, out)
		}
	}
	if registry.Listening(n) {
		ui.Info("port %d is already open on this computer; using it", n)
	} else if err := space.EnsureTunnel(base, sp.Hub, n); err != nil {
		return ui.Die("port %d could not be forwarded to this computer: %v", n, err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", n)
	ui.OK("Ghostboard for %s: %s", sp.Name, url)
	if (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") && os.Getenv("VMGEN_PLAIN") == "" {
		if xdg, e := exec.LookPath("xdg-open"); e == nil {
			_ = exec.Command(xdg, url).Start()
		}
	}
	return nil
}

func mcuRun(base string, sp *space.Space, env string) error {
	if _, err := startSpace(sp); err != nil {
		return err
	}
	if err := mcuOpenQuiet(base, sp); err != nil {
		return err
	}
	ui.Info("building with PlatformIO, then running in Ghostboard (Ctrl-C stops the run)")
	cmd, err := space.HubSudo(base, sp.Hub, true, "machinectl", "shell", spaceUser()+"@"+sp.Machine, "/bin/bash", "-lc", mcu.RunScript(env))
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// mcuOpenQuiet makes sure Ghostboard serves and its port is forwarded, without opening a browser.
func mcuOpenQuiet(base string, sp *space.Space) error {
	old := os.Getenv("VMGEN_PLAIN")
	os.Setenv("VMGEN_PLAIN", "1")
	defer os.Setenv("VMGEN_PLAIN", old)
	return mcuOpen(base, sp)
}
