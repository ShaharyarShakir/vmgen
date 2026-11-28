package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/web"
)

// vmgen app [--install-desktop]
func cmdApp(args []string) error {
	for _, a := range args {
		switch a {
		case "--install-desktop":
			return installDesktopFile()
		case "-h", "--help":
			fmt.Println("usage: vmgen app [--install-desktop]")
			return nil
		}
	}

	// Always ensure desktop entry is registered
	_ = installDesktopFile()

	token := ""
	if b, err := os.ReadFile(tokenFile()); err == nil {
		token = string(b)
	}
	url := web.URL(8765)
	if token != "" {
		url += "?token=" + token
	}

	// Look for standalone app window runners
	for _, bin := range []string{"google-chrome-stable", "google-chrome", "chromium", "brave", "microsoft-edge"} {
		if p, err := exec.LookPath(bin); err == nil {
			cmd := exec.Command(p, fmt.Sprintf("--app=%s", url), "--name=vmgen", "--class=vmgen")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := cmd.Start(); err == nil {
				ui.OK("launched vmgen Cloud desktop application")
				return nil
			}
		}
	}

	// Fallback to xdg-open
	if p, err := exec.LookPath("xdg-open"); err == nil {
		cmd := exec.Command(p, url)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		_ = cmd.Start()
		ui.OK("opened vmgen Cloud in browser: %s", url)
		return nil
	}

	fmt.Printf("vmgen Cloud URL: %s\n", url)
	return nil
}

func installDesktopFile() error {
	h, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	appsDir := filepath.Join(h, ".local", "share", "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return err
	}

	desktopFile := filepath.Join(appsDir, "vmgen.desktop")
	binPath, err := exec.LookPath("vmgen")
	if err != nil {
		binPath = filepath.Join(h, ".local", "bin", "vmgen")
	}

	content := fmt.Sprintf(`[Desktop Entry]
Version=1.0
Type=Application
Name=vmgen Cloud
GenericName=Linux Cloud Platform
Comment=Personal Linux Cloud Platform & Server Manager
Exec=%s app
Terminal=false
Categories=Development;System;Utility;
StartupWMClass=vmgen
`, binPath)

	return os.WriteFile(desktopFile, []byte(content), 0o644)
}

var _ = registry.Base
