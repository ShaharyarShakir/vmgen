package space

import "encoding/base64"

// MachineExec is the command (run with sudo in the hub) that runs a bash script inside a machine as user.
//
// It uses systemd-run and not "machinectl shell", which exits 0 whatever the command did. The script travels
// base64-encoded and is sourced: systemd expands "$" in a unit's command line, and stdin stays free for it.
// login runs a login shell first, so the profile (PATH, shared tools) applies.
func MachineExec(machine, user, script string, login bool) []string {
	flag := "-c"
	if login {
		flag = "-lc"
	}
	a := []string{"systemd-run", "--quiet", "--wait", "--collect", "--pipe", "--pty", "-M", machine}
	if user == "" || user == "root" {
		a = append(a, "--setenv=HOME=/root")
	} else {
		a = append(a, "--uid="+user)
	}
	return append(a, "--setenv=TERM=xterm-256color", "/bin/bash", flag,
		"source <(echo "+base64.StdEncoding.EncodeToString([]byte(script))+" | base64 -d)")
}
