package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func cmdConsole(args []string) error {
	var n, mode string

	for _, a := range args {
		switch a {
		case "--spice", "--serial", "--web":
			mode = strings.TrimPrefix(a, "--")
		case "-h", "--help":
			fmt.Println("usage: vmgen console [NAME] [--spice | --serial | --web]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			n = a
		}
	}

	base := registry.Base()
	name, err := pickVM(base, n, "display", "open the console of")
	if err != nil {
		return err
	}

	m, err := registry.Load(base, name)
	if err != nil {
		return ui.Die("no such VM: %s", name)
	}

	if !vmrun.Listening(m) {
		return ui.Die("%s is not running (start it: vmgen start %s)", name, name)
	}

	if mode == "" {
		hasDisplay := os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
		_, hasSpicy := exec.LookPath("spicy")
		_, hasViewer := exec.LookPath("remote-viewer")
		if hasDisplay && (hasSpicy == nil || hasViewer == nil) {
			mode = "spice"
		} else {
			mode = "serial"
		}
	}

	switch mode {
	case "spice":
		port, err := consoleSpicePort(base, name)
		if err != nil || port == "" {
			return ui.Die("no SPICE port found for %s (restart it once: vmgen stop %s && vmgen start %s)", name, name, name)
		}

		if _, err := exec.LookPath("spicy"); err == nil {
			ui.Info("opening %s on SPICE port %s", name, port)
			return runnerExec("spicy", []string{"-h", "127.0.0.1", "-p", port, "--title", name})
		}
		if _, err := exec.LookPath("remote-viewer"); err == nil {
			ui.Info("opening %s on SPICE port %s", name, port)
			return runnerExec("remote-viewer", []string{fmt.Sprintf("spice://127.0.0.1:%s", port)})
		}
		return ui.Die("no SPICE viewer: nix-shell -p spice-gtk virt-viewer (then: vmgen console %s --spice)", name)

	case "serial":
		sock := filepath.Join(base, name, name+"-serial.socket")
		if _, err := os.Stat(sock); err != nil {
			return ui.Die("%s has no serial socket yet (%s); restart it once: vmgen stop %s && vmgen start %s", name, sock, name, name)
		}
		if _, err := exec.LookPath("socat"); err != nil {
			return ui.Die("socat not found (nix-shell -p socat)")
		}
		ui.Info("serial console of %s: press Enter for a login prompt; Ctrl-] leaves", name)
		return runnerExec("socat", []string{"-,raw,echo=0,escape=0x1d", "unix-connect:" + sock})

	case "web":
		ui.Info("the web console is part of vmgen serve (VNC): vmgen serve, then open /vms/%s/console", name)
		return nil

	default:
		return ui.Die("unknown mode: %s", mode)
	}
}

func consoleSpicePort(base, name string) (string, error) {
	// 1. Check $BASE/$name/$name.ports
	portsFile := filepath.Join(base, name, name+".ports")
	if f, err := os.Open(portsFile); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		re := regexp.MustCompile(`^spice,([0-9]+)`)
		for sc.Scan() {
			if m := re.FindStringSubmatch(sc.Text()); len(m) > 1 {
				return m[1], nil
			}
		}
	}

	// 2. Check $BASE/$name/vmgen.log
	logFile := filepath.Join(base, name, "vmgen.log")
	if data, err := os.ReadFile(logFile); err == nil {
		lines := strings.Split(string(data), "\n")
		re := regexp.MustCompile(`spicy .*--port ([0-9]+)`)
		for i := len(lines) - 1; i >= 0; i-- {
			if m := re.FindStringSubmatch(lines[i]); len(m) > 1 {
				return m[1], nil
			}
		}
	}

	// 3. Check QEMU process cmdline
	pid := vmrun.QemuPID(base, name)
	if pid > 0 {
		cmdlineFile := fmt.Sprintf("/proc/%d/cmdline", pid)
		if data, err := os.ReadFile(cmdlineFile); err == nil {
			tokens := strings.Split(string(data), "\x00")
			re := regexp.MustCompile(`port=([0-9]+)`)
			for _, t := range tokens {
				if strings.Contains(t, "spice") || strings.HasPrefix(t, "port=") {
					if m := re.FindStringSubmatch(t); len(m) > 1 {
						return m[1], nil
					}
				}
			}
		}
	}

	return "", fmt.Errorf("port not found")
}

func parsePort(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
