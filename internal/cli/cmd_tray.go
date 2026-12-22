package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"vmgen/internal/registry"
	"vmgen/internal/tray"
	"vmgen/internal/ui"
)

func init() { register(cmdTray, "tray") }

// cmdTray keeps an icon in the desktop's system tray (Noctalia, Waybar, KDE...) with a menu of the environments.
func cmdTray(args []string) error {
	if len(args) > 0 {
		return ui.Die("usage: vmgen tray")
	}
	exe, err := os.Executable()
	if err != nil {
		return ui.Die("%v", err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := tray.Run(ctx, registry.Base(), exe); err != nil {
		return ui.Die("tray: %v", err)
	}
	return nil
}
