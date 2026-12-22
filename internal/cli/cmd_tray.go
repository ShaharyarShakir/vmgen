package cli

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"vmgen/internal/registry"
	"vmgen/internal/tray"
	"vmgen/internal/ui"
)

func init() { register(cmdTray, "tray") }

const trayUsage = "usage: vmgen tray [--install|--remove]"

// trayUnit is the systemd user service that starts the tray at login. The path is quoted, and % is doubled
// because systemd reads it as a specifier.
func trayUnit(exe string) string {
	q := ""
	for _, r := range exe {
		switch r {
		case '%':
			q += "%%"
		case '"', '\\':
			q += "\\" + string(r)
		default:
			q += string(r)
		}
	}
	return "[Unit]\nDescription=vmgen tray icon\n\n[Service]\nExecStart=\"" + q + "\" tray\nRestart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n"
}

func trayUnitPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		h, _ := os.UserHomeDir()
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "systemd", "user", "vmgen-tray.service")
}

// cmdTray keeps an icon in the desktop's system tray (Noctalia, Waybar, KDE...) with a menu of the environments.
func cmdTray(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return ui.Die("%v", err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	if len(args) > 1 {
		return ui.Die("%s", trayUsage)
	}
	if len(args) == 1 {
		switch args[0] {
		case "--install":
			return trayInstall(exe)
		case "--remove":
			return trayRemove()
		}
		return ui.Die("%s", trayUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := tray.Run(ctx, registry.Base(), exe); err != nil {
		return ui.Die("tray: %v", err)
	}
	return nil
}

func trayInstall(exe string) error {
	path := trayUnitPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return ui.Die("%v", err)
	}
	if err := os.WriteFile(path, []byte(trayUnit(exe)), 0o644); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("wrote %s", path)
	if _, err := exec.LookPath("systemctl"); err != nil {
		ui.Info("no systemctl here: start it from your compositor instead (Hyprland: exec-once = vmgen tray)")
		return nil
	}
	for _, a := range [][]string{{"daemon-reload"}, {"enable", "--now", "vmgen-tray.service"}} {
		if out, err := exec.Command("systemctl", append([]string{"--user"}, a...)...).CombinedOutput(); err != nil {
			return ui.Die("systemctl --user %s: %v\n%s", a[0], err, out)
		}
	}
	ui.OK("the tray starts at login and is running now (vmgen tray --remove undoes it)")
	return nil
}

func trayRemove() error {
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = exec.Command("systemctl", "--user", "disable", "--now", "vmgen-tray.service").Run()
	}
	if err := os.Remove(trayUnitPath()); err != nil && !os.IsNotExist(err) {
		return ui.Die("%v", err)
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	ui.OK("the tray no longer starts at login")
	return nil
}
