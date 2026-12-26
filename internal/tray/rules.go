package tray

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Hyprland tiles a new window unless a rule says otherwise. The dashboard window has the class "vmgen", so the tray
// asks a running Hyprland to float and centre it. The rule syntax changed twice: 0.55 with a Lua config takes Lua
// through `hyprctl eval`, 0.53 and 0.54 a new `windowrule` text, older ones the old text. Each is tried in turn.
// Other compositors need their own rule (see the site). Nothing here is fatal: the window opens either way.
var hyprRules = [][]string{
	{"eval", `hl.window_rule({ name = "vmgen-dashboard", match = { class = "^vmgen$" }, float = true, center = true })`},
	{"keyword windowrule", "float on, match:class ^vmgen$", "center on, match:class ^vmgen$"},
	{"keyword windowrule", "float, class:^(vmgen)$", "center, class:^(vmgen)$"},
}

// hyprEnv returns the environment for hyprctl: the instance signature when this process does not have it (a systemd
// user service starts without the compositor's variables). "" when no Hyprland runs.
func hyprEnv(env []string, runtimeDir string) []string {
	for _, e := range env {
		if strings.HasPrefix(e, "HYPRLAND_INSTANCE_SIGNATURE=") {
			return env
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(runtimeDir, "hypr", "*", ".socket.sock"))
	if len(dirs) == 0 {
		return nil
	}
	sig := filepath.Base(filepath.Dir(dirs[len(dirs)-1]))
	return append(env, "HYPRLAND_INSTANCE_SIGNATURE="+sig, "XDG_RUNTIME_DIR="+runtimeDir)
}

// setHyprRules adds the rules through run (hyprctl with the right environment). It reports whether one form took.
func setHyprRules(run func(args ...string) (string, error)) bool {
	for _, form := range hyprRules {
		ok := true
		for _, r := range form[1:] {
			args := append(strings.Fields(form[0]), r)
			if out, err := run(args...); err != nil || strings.TrimSpace(out) != "ok" {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// floatWindows gives the running Hyprland the rules, once for each instance. It is called right before a window opens:
// when the tray starts at login, Hyprland may not be there yet.
func (t *Tray) floatWindows(env []string) {
	env = hyprEnv(env, os.Getenv("XDG_RUNTIME_DIR"))
	if env == nil {
		return
	}
	if _, err := exec.LookPath("hyprctl"); err != nil {
		return
	}
	t.floatOnce(env, func(args ...string) (string, error) {
		c := exec.Command("hyprctl", args...)
		c.Env = env
		out, err := c.CombinedOutput()
		return string(out), err
	})
}

func (t *Tray) floatOnce(env []string, run func(args ...string) (string, error)) {
	sig := ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "HYPRLAND_INSTANCE_SIGNATURE="); ok {
			sig = v
		}
	}
	t.ruleMu.Lock()
	defer t.ruleMu.Unlock()
	if sig != t.ruled && setHyprRules(run) {
		t.ruled = sig
	}
}
