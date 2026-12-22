package tray

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vmgen/internal/sh"
)

// terminals are tried in this order after $TERMINAL. class is the flags that give the window the class (app id)
// "vmgen", so a compositor rule can float and size it; run is what comes before the command.
var terminals = []struct {
	name       string
	class, run []string
}{
	{"kitty", []string{"--class", "vmgen"}, nil},
	{"foot", []string{"--app-id", "vmgen"}, []string{"-e"}},
	{"alacritty", []string{"--class", "vmgen"}, []string{"-e"}},
	{"ghostty", []string{"--class=vmgen"}, []string{"-e"}},
	{"wezterm", []string{"start", "--class", "vmgen"}, []string{"--"}},
	{"gnome-terminal", nil, []string{"--"}},
	{"konsole", nil, []string{"-e"}},
	{"xterm", []string{"-class", "vmgen"}, []string{"-e"}},
}

// terminalCommand returns the command that opens a terminal window running script with sh, or nil when this
// computer has no terminal vmgen knows. look finds a program on PATH.
func terminalCommand(look func(string) (string, error), env string, script string) *exec.Cmd {
	pick := func(name string) *exec.Cmd {
		path, err := look(name)
		if err != nil {
			return nil
		}
		for _, t := range terminals {
			if t.name == filepath.Base(name) {
				args := append(append(append([]string{}, t.class...), t.run...), "sh", "-c", script)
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

func (t *Tray) inTerminal(verb, name string) {
	s := script(t.exe, verb, name)
	cmd := terminalCommand(exec.LookPath, os.Getenv("TERMINAL"), s)
	if cmd == nil {
		t.notify("vmgen: no terminal found", "Set $TERMINAL to your terminal program (kitty, foot, alacritty, ghostty, wezterm...).")
		return
	}
	cmd.Env = withDisplay(os.Environ(), os.Getenv("XDG_RUNTIME_DIR"))
	if err := cmd.Start(); err != nil {
		t.notify("vmgen: could not open a terminal", err.Error())
		return
	}
	go func() { _ = cmd.Wait() }()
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
