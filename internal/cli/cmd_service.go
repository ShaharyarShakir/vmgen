package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"vmgen/internal/sh"

	"vmgen/internal/ui"
	"vmgen/internal/web"
)

func init() { register(cmdService, "service") }

const svcName = "vmgen.service"

func svcDir() string {
	if d := os.Getenv("VMGEN_SERVICE_DIR"); d != "" {
		return d
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		h, _ := os.UserHomeDir()
		cfg = filepath.Join(h, ".config")
	}
	return filepath.Join(cfg, "systemd", "user")
}

// svcToken prints the saved token, creating it on first use.
func svcToken() string {
	f := tokenFile()
	if st, err := os.Stat(f); err != nil || st.Size() == 0 {
		_ = os.MkdirAll(filepath.Dir(f), 0o700)
		_ = os.Chmod(filepath.Dir(f), 0o700)
		_ = os.WriteFile(f, []byte(randomToken()), 0o600)
	}
	b, _ := os.ReadFile(f)
	return string(b)
}

var svcPortRE = regexp.MustCompile(`serve --port ([0-9]*)`)

// svcPort is the port written into the installed unit (default 8765).
func svcPort() string {
	b, err := os.ReadFile(filepath.Join(svcDir(), svcName))
	if err != nil {
		return "8765"
	}
	for _, l := range strings.Split(string(b), "\n") {
		if m := svcPortRE.FindStringSubmatch(l); m != nil {
			return m[1]
		}
	}
	return ""
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// svcEntry is what the unit runs: this binary, or (from the flake wrapper) the stable profile path.
func svcEntry() string {
	cmd := os.Getenv("VMGEN_CMD")
	if cmd == "" {
		exe, _ := os.Executable()
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		return exe
	}
	user := sh.EnvUser()
	if user == "" {
		if o, err := exec.Command("id", "-un").Output(); err == nil {
			user = strings.TrimSpace(string(o))
		}
	}
	home, _ := os.UserHomeDir()
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(home, ".local", "state")
	}
	for _, c := range []string{"/run/current-system/sw/bin/vmgen", "/etc/profiles/per-user/" + user + "/bin/vmgen", filepath.Join(home, ".nix-profile", "bin", "vmgen"), filepath.Join(state, "nix", "profile", "bin", "vmgen")} {
		if isExec(c) {
			return c
		}
	}
	ui.Warn("vmgen is not installed in a profile, so the service points at the store path; run 'vmgen service install' again after upgrading")
	return cmd
}

func svcUnit(port string) (string, error) {
	entry := svcEntry()
	bashBin := ""
	look, _ := exec.LookPath("bash")
	for _, b := range []string{"/run/current-system/sw/bin/bash", "/usr/bin/bash", "/bin/bash", look} {
		bashBin = b
		if isExec(b) {
			break
		}
	}
	if strings.ContainsAny(entry+bashBin, "'\"\\$%") || regexp.MustCompile(`\s`).MatchString(entry+bashBin) {
		return "", ui.Die("the install path contains characters systemd cannot quote safely: %s", entry)
	}
	u := "[Unit]\nDescription=vmgen web UI (127.0.0.1 only)\nAfter=network.target\n\n[Service]\nType=simple\n"
	u += fmt.Sprintf("ExecStart=%s -lc 'exec %s serve --port %s'\n", bashBin, entry, port)
	u += "Restart=on-failure\nRestartSec=3\nKillMode=control-group\n"
	if h := os.Getenv("VMGEN_HOME"); h != "" {
		u += "Environment=VMGEN_HOME=" + h + "\n"
	} else {
		u += "\n"[:0]
	}
	u += "\n[Install]\nWantedBy=default.target\n"
	return u, nil
}

func svcCtl(args ...string) error {
	c := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	c.Stdout, c.Stderr, c.Stdin = os.Stdout, os.Stderr, os.Stdin
	return c.Run()
}

func svcCtlQuiet(args ...string) error {
	return exec.Command("systemctl", append([]string{"--user"}, args...)...).Run()
}

// vmgen service install|uninstall|status|restart|stop|url|logs
func cmdService(args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return ui.Die("systemctl not found: this needs systemd")
	}
	switch sub {
	case "install":
		return svcInstall(args)
	case "uninstall", "remove":
		_ = svcCtlQuiet("disable", "--now", svcName)
		os.Remove(filepath.Join(svcDir(), svcName))
		_ = svcCtlQuiet("daemon-reload")
		ui.OK("service removed (your token file ~/.config/vmgen/token is kept)")
	case "status":
		_ = svcCtl("status", svcName, "--no-pager")
	case "restart":
		_ = svcCtl("restart", svcName)
		ui.OK("restarted")
	case "stop":
		_ = svcCtl("stop", svcName)
		ui.OK("stopped (it starts again at next login/boot; 'service uninstall' removes it)")
	case "url":
		u, err := svcURL()
		if err != nil {
			return err
		}
		fmt.Println(u)
	case "logs":
		a := []string{"--user", "-u", svcName, "-n", "100", "--no-pager"}
		if len(args) > 0 && args[0] == "-f" {
			a = []string{"--user", "-u", svcName, "-f"}
		}
		c := exec.Command("journalctl", a...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		_ = c.Run()
	case "-h", "--help":
		usage()
	default:
		return ui.Die("usage: vmgen service install|uninstall|status|restart|stop|url|logs")
	}
	return nil
}

func svcURL() (string, error) {
	if _, err := os.Stat(filepath.Join(svcDir(), svcName)); err != nil {
		return "", ui.Die("not installed (run: vmgen service install)")
	}
	return "http://" + web.UIHost + ":" + svcPort() + "/?token=" + svcToken(), nil
}

func svcInstall(args []string) error {
	port, linger := "8765", true
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--port":
			if i+1 >= len(args) {
				return ui.Die("option requires a value")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || !regexp.MustCompile(`^[0-9]+$`).MatchString(args[i+1]) || n < 1024 || n > 65535 {
				return ui.Die("--port: a number 1024-65535")
			}
			port = args[i+1]
			i++
		case "--no-linger":
			linger = false
		default:
			return ui.Die("unknown option: %s", args[i])
		}
	}
	if err := os.MkdirAll(svcDir(), 0o755); err != nil {
		return err
	}
	unit, err := svcUnit(port)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(svcDir(), svcName), []byte(unit), 0o644); err != nil {
		return err
	}
	svcToken()
	if err := svcCtl("daemon-reload"); err != nil {
		return &ui.Fatal{Code: 1}
	}
	if err := svcCtl("enable", "--now", svcName); err != nil {
		return ui.Die("could not start the service (see: vmgen service logs)")
	}
	_ = svcCtl("restart", svcName)
	ui.OK("installed: vmgen web UI runs in the background on http://127.0.0.1:%s", port)
	user := sh.EnvUser()
	if user == "" {
		if o, e := exec.Command("id", "-un").Output(); e == nil {
			user = strings.TrimSpace(string(o))
		}
	}
	if _, e := exec.LookPath("loginctl"); linger && e == nil {
		if exec.Command("loginctl", "enable-linger", user).Run() == nil {
			ui.Info("linger enabled: it starts at boot, before you log in")
		} else {
			ui.Warn("could not enable linger; it will start when you log in (try: loginctl enable-linger %s)", user)
		}
	}
	u, _ := svcURL()
	ui.Info("open once (the browser remembers it):  %s", u)
	ui.Info("later: vmgen service url | status | logs -f | restart | uninstall")
	return nil
}
