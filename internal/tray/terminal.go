package tray

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"vmgen/internal/sh"
)

// terminals are tried in this order after $TERMINAL. class is the flags that give the window the class (app id)
// "vmgen", so a compositor rule can float and size it; run is what comes before the command.
var terminals = []struct {
	name            string
	class, run, win []string // win: the size of the dashboard window, in characters
}{
	{"kitty", []string{"--class", "vmgen"}, nil, []string{"-o", "remember_window_size=no", "-o", "initial_window_width=84c", "-o", "initial_window_height=26c"}},
	{"foot", []string{"--app-id", "vmgen"}, []string{"-e"}, []string{"--window-size-chars=84x26"}},
	{"alacritty", []string{"--class", "vmgen"}, []string{"-e"}, []string{"-o", "window.dimensions.columns=84", "-o", "window.dimensions.lines=26"}},
	{"ghostty", []string{"--class=vmgen"}, []string{"-e"}, []string{"--window-width=84", "--window-height=26"}},
	{"wezterm", []string{"start", "--class", "vmgen"}, []string{"--"}, nil},
	{"gnome-terminal", nil, []string{"--"}, []string{"--geometry=84x26"}},
	{"konsole", nil, []string{"-e"}, nil},
	{"xterm", []string{"-class", "vmgen"}, []string{"-e"}, []string{"-geometry", "84x26"}},
}

// terminalCommand returns the command that opens a terminal window running script with sh, or nil when this
// computer has no terminal vmgen knows. look finds a program on PATH.
func terminalCommand(look func(string) (string, error), env string, script string) *exec.Cmd {
	return terminalWindow(look, env, script, false)
}

// terminalWindow is terminalCommand, with the size of the dashboard window when sized.
func terminalWindow(look func(string) (string, error), env string, script string, sized bool) *exec.Cmd {
	pick := func(name string) *exec.Cmd {
		path, err := look(name)
		if err != nil {
			return nil
		}
		for _, t := range terminals {
			if t.name == filepath.Base(name) {
				args := append([]string{}, t.class...)
				if sized {
					args = append(args, t.win...)
				}
				args = append(append(args, t.run...), "sh", "-c", script)
				return exec.Command(path, args...)
			}
		}
		// an unknown $TERMINAL: most terminals take -e COMMAND
		return exec.Command(path, "-e", "sh", "-c", script)
	}
	if env != "" {
		if c := pick(env); c != nil {
			return c
		}
	}
	for _, t := range terminals {
		if c := pick(t.name); c != nil {
			return c
		}
	}
	return nil
}

// script returns the shell text a terminal window runs for a menu verb, or "" for a verb that is not one.
// name is a validated environment name; the program path is quoted.
func script(exe, verb, name string) string {
	e := sh.Quote(exe)
	wait := `; printf '\nPress Enter to close.'; read _`
	switch verb {
	case "shell":
		return "exec " + e + " shell " + sh.Quote(name)
	case "logs":
		return e + " log " + sh.Quote(name) + " 200" + wait
	case "add":
		return e + " new" + wait
	case "dash":
		return "exec " + e
	}
	return ""
}

// toggleWindow is a click on the icon: the dashboard in a window of its own, closed by the next click. Like
// NVIDIA Sync's mini window, but the terminal dashboard: machines, tabs, add, logs.
func (t *Tray) toggleWindow() {
	t.mu.Lock()
	if t.window != nil && t.window.ProcessState == nil {
		w := t.window
		t.mu.Unlock()
		_ = w.Process.Signal(syscall.SIGTERM)
		return
	}
	t.mu.Unlock()
	cmd := terminalWindow(exec.LookPath, os.Getenv("TERMINAL"), script(t.exe, "dash", ""), true)
	if cmd == nil {
		t.notify("vmgen: no terminal found", "Set $TERMINAL to your terminal program (kitty, foot, alacritty, ghostty, wezterm...).")
		return
	}
	cmd.Env = desktopEnv()
	t.floatWindows(cmd.Env)
	if err := cmd.Start(); err != nil {
		t.notify("vmgen: could not open a terminal", err.Error())
		return
	}
	t.mu.Lock()
	t.window = cmd
	t.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		t.mu.Lock()
		if t.window == cmd {
			t.window = nil
		}
		t.mu.Unlock()
	}()
}

func (t *Tray) inTerminal(verb, name string) {
	if verb == "dash" {
		t.toggleWindow()
		return
	}
	s := script(t.exe, verb, name)
	cmd := terminalCommand(exec.LookPath, os.Getenv("TERMINAL"), s)
	if cmd == nil {
		t.notify("vmgen: no terminal found", "Set $TERMINAL to your terminal program (kitty, foot, alacritty, ghostty, wezterm...).")
		return
	}
	cmd.Env = desktopEnv()
	t.floatWindows(cmd.Env)
	if err := cmd.Start(); err != nil {
		t.notify("vmgen: could not open a terminal", err.Error())
		return
	}
	go func() { _ = cmd.Wait() }()
}

// sessionVars are what a program started from the tray needs to reach the desktop.
var sessionVars = []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "HYPRLAND_INSTANCE_SIGNATURE", "SWAYSOCK", "NIRI_SOCKET",
	"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "XDG_SESSION_TYPE", "SSH_AUTH_SOCK"}

// desktopEnv is the environment for a program that opens a window. A tray started at login is older than the
// desktop, so it asks the session each time instead of trusting what it was started with.
func desktopEnv() []string {
	out, _ := exec.Command("systemctl", "--user", "show-environment").Output() // no systemd: withDisplay looks for the socket
	return withDisplay(withSession(os.Environ(), string(out)), os.Getenv("XDG_RUNTIME_DIR"))
}

// withSession adds the desktop's variables that env does not have, from the output of systemctl show-environment.
func withSession(env []string, session string) []string {
	have := map[string]bool{}
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		have[k] = true
	}
	for _, line := range strings.Split(session, "\n") {
		k, v, ok := strings.Cut(line, "=")
		// $'...' is systemd's quoting of odd characters; none of these variables needs them
		if ok && v != "" && !strings.HasPrefix(v, "$'") && !have[k] && slices.Contains(sessionVars, k) {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// withDisplay adds WAYLAND_DISPLAY when the environment has none (a systemd user service starts without the
// compositor's variables): it takes the first wayland-N socket in the runtime folder.
func withDisplay(env []string, runtimeDir string) []string {
	for _, e := range env {
		if strings.HasPrefix(e, "WAYLAND_DISPLAY=") || strings.HasPrefix(e, "DISPLAY=") {
			return env
		}
	}
	socks, _ := filepath.Glob(filepath.Join(runtimeDir, "wayland-[0-9]*"))
	for _, s := range socks {
		if !strings.HasSuffix(s, ".lock") {
			env = append(env, "WAYLAND_DISPLAY="+filepath.Base(s), "XDG_RUNTIME_DIR="+runtimeDir)
			break
		}
	}
	return env
}
