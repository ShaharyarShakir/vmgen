package hub

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// Machine represents a systemd-nspawn container running inside a hub VM.
type Machine struct {
	Hub    string `json:"hub"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Distro string `json:"distro"`
	User   string `json:"user"`
}

// IsHub checks whether the given VM has hub=1 in its metadata.
func IsHub(base, name string) bool {
	m, err := registry.Load(base, name)
	if err != nil {
		return false
	}
	return m.Hub == "1"
}

// HubNames returns the names of all registered hub VMs.
func HubNames(base string) []string {
	var hubs []string
	for _, n := range registry.Names(base) {
		if IsHub(base, n) {
			hubs = append(hubs, n)
		}
	}
	sort.Strings(hubs)
	return hubs
}

// PickHub resolves the target hub name, prompting if multiple exist and none was specified.
func PickHub(base, want string) (string, error) {
	if want != "" {
		if !registry.Exists(base, want) {
			return "", ui.Die("no such VM: %s (see: vmgen ls)", want)
		}
		if !IsHub(base, want) {
			return "", ui.Die("%s is not a hub (create one: vmgen hub create)", want)
		}
		return want, nil
	}

	hubs := HubNames(base)
	if len(hubs) == 0 {
		return "", ui.Die("no hub yet: vmgen hub create")
	}
	if len(hubs) == 1 {
		return hubs[0], nil
	}

	if !ui.IsTerminal() {
		return "", ui.Die("several hubs (%s): choose one with --hub NAME", strings.Join(hubs, ", "))
	}

	picked := prompt.Choose("Select hub:", hubs)
	if picked == "" {
		return "", ui.Die("cancelled")
	}
	return picked, nil
}

// MachineCount returns the number of container machines on a hub.
func MachineCount(base, hubName string) int {
	cmd, err := space.HubSSH(base, hubName, false, "sudo sh -c 'ls -d /var/lib/machines/*/ 2>/dev/null | grep -v /lost+found/ | wc -l'")
	if err != nil {
		return -1
	}
	out, err := cmd.Output()
	if err != nil {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return -1
	}
	return n
}

// MachineList queries machines on running hubs.
func MachineList(base, specificHub string) ([]Machine, error) {
	var targetHubs []string
	if specificHub != "" {
		h, err := PickHub(base, specificHub)
		if err != nil {
			return nil, err
		}
		targetHubs = []string{h}
	} else {
		targetHubs = HubNames(base)
	}

	var results []Machine
	scanScript := `cd /var/lib/machines 2>/dev/null || exit 0
run=$(machinectl list --no-legend --no-pager 2>/dev/null | awk '{print $1}')
for d in */; do n=${d%/}; [ "$n" = "*" ] && continue; [ "$n" = "lost+found" ] && continue
  [ ! -f ".vmgen/$n.env" ] && [ ! -f "$n/etc/os-release" ] && continue
  st=stopped; echo "$run" | grep -qx "$n" && st=running
  distro=-; user=-; [ -f .vmgen/$n.env ] && { distro=$(sed -n "s/^distro=//p" .vmgen/$n.env); user=$(sed -n "s/^user=//p" .vmgen/$n.env); }
  [ "$distro" = "-" ] && [ -f "$n/etc/os-release" ] && distro=$(sed -n 's/^PRETTY_NAME="\(.*\)"/\1/p; s/^PRETTY_NAME=\(.*\)/\1/p' "$n/etc/os-release" | head -1)
  [ "$user" = "-" ] && [ -f "$n/etc/passwd" ] && user=$(awk -F: '$3 >= 1000 && $3 < 60000 {print $1; exit}' "$n/etc/passwd")
  [ -z "$user" ] && user="root"
  [ -z "$distro" ] && distro="custom"
  printf "%s\t%s\t%s\t%s\n" "$n" "$st" "$distro" "$user"
done`

	for _, h := range targetHubs {
		m, err := registry.Load(base, h)
		if err != nil || !vmrun.Listening(m) {
			continue // stopped hubs are not woken just to list
		}

		cmd, err := space.HubSSH(base, h, false, "sudo bash -c "+sh.Quote(scanScript))
		if err != nil {
			continue
		}
		out, err := cmd.Output()
		if err != nil {
			continue
		}

		sc := bufio.NewScanner(strings.NewReader(string(out)))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) >= 4 {
				results = append(results, Machine{
					Hub:    h,
					Name:   parts[0],
					State:  parts[1],
					Distro: parts[2],
					User:   parts[3],
				})
			}
		}
	}

	return results, nil
}

// MachineUser retrieves the configured user for a container in the hub.
func MachineUser(base, hubName, machineName string) string {
	script := fmt.Sprintf(`if [ -f "/var/lib/machines/.vmgen/%s.env" ]; then
  sed -n "s/^user=//p" "/var/lib/machines/.vmgen/%s.env"
elif [ -f "/var/lib/machines/%s/etc/passwd" ]; then
  awk -F: '$3 >= 1000 && $3 < 60000 {print $1; exit}' "/var/lib/machines/%s/etc/passwd"
fi`, machineName, machineName, machineName, machineName)
	cmd, err := space.HubSSH(base, hubName, false, "sudo", "bash", "-c", sh.Quote(script))
	if err != nil {
		return ""
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// EnsureMachineBinds ensures any host directory paths required by the machine's .nspawn file exist.
func EnsureMachineBinds(base, hubName, machineName string) {
	script := fmt.Sprintf(`if [ -f "/etc/systemd/nspawn/%s.nspawn" ]; then
  sed -n 's/^Bind\(ReadOnly\)\?=\([^:]*\).*/\2/p' "/etc/systemd/nspawn/%s.nspawn" | while read -r p; do
    [ -n "$p" ] && mkdir -p "$p" 2>/dev/null || true
  done
fi`, machineName, machineName)
	if cmd, err := space.HubSSH(base, hubName, false, "sudo", "bash", "-c", sh.Quote(script)); err == nil {
		_ = cmd.Run()
	}
}

// EnsureMachineBus ensures dbus.socket is started in the machine namespace.
func EnsureMachineBus(base, hubName, machineName string) error {
	for i := 0; i < 20; i++ {
		cmd, err := space.HubSSH(base, hubName, false, "sudo", "machinectl", "show", machineName, "-p", "Leader", "--value")
		if err == nil {
			out, _ := cmd.Output()
			pidStr := strings.TrimSpace(string(out))
			if _, err := strconv.Atoi(pidStr); err == nil && pidStr != "" && pidStr != "0" {
				checkCmd, err := space.HubSSH(base, hubName, false, "sudo", "nsenter", "-t", pidStr, "-m", "-p", "--",
					"sh", "-c", "test -S /run/dbus/system_bus_socket || systemctl start dbus.socket >/dev/null 2>&1; test -S /run/dbus/system_bus_socket")
				if err == nil && checkCmd.Run() == nil {
					return nil
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return nil
}

// WaitMachine ensures the machine is started and responsive to session commands.
func WaitMachine(base, hubName, machineName string) error {
	checkCmd, err := space.HubSSH(base, hubName, false, "sudo", "sh", "-c",
		fmt.Sprintf("test -d /var/lib/machines/%s || machinectl image-status %s >/dev/null 2>&1", sh.Quote(machineName), sh.Quote(machineName)))
	if err != nil || checkCmd.Run() != nil {
		return fmt.Errorf("no machine '%s' in %s (see: vmgen machine ls)", machineName, hubName)
	}

	if strings.HasPrefix(machineName, "sp-") { // a space never starts without its private network
		if err := PrepareSpace(base, hubName, machineName); err != nil {
			return err
		}
	}
	EnsureMachineBinds(base, hubName, machineName)

	u := MachineUser(base, hubName, machineName)
	if u == "" {
		u = sh.EnvUser()
		if u == "" {
			u = "root"
		}
	}

	_ = SyncMachineGitConfig(base, hubName, machineName, u)

	cmd, _ := space.HubSudo(base, hubName, false, "machinectl", "start", machineName)
	if cmd != nil {
		_ = cmd.Run()
	}

	_ = EnsureMachineBus(base, hubName, machineName)

	for i := 0; i < 60; i++ {
		checkCmd, err := space.HubSudo(base, hubName, false, "machinectl", "shell", u+"@"+machineName, "/bin/true")
		if err == nil && checkCmd.Run() == nil {
			return nil
		}
		if i == 5 || i == 15 {
			if restCmd, err := space.HubSudo(base, hubName, false, "systemctl", "restart", "systemd-machined"); err == nil {
				_ = restCmd.Run()
			}
		}
		time.Sleep(1 * time.Second)
	}
	return fmt.Errorf("%s did not come up within a minute (inspect: vmgen ssh %s then sudo machinectl status %s)", machineName, hubName, machineName)
}

// HubCwd returns matching container path for current host working directory if inside $HOME and shared.
func HubCwd(base, hubName string) string {
	for _, s := range registry.Shares(base, hubName) {
		if s.Tag == "host" {
			pwd, err := os.Getwd()
			if err != nil {
				return ""
			}
			home, err := os.UserHomeDir()
			if err != nil || home == "" {
				return ""
			}
			if pwd == home || strings.HasPrefix(pwd, strings.TrimSuffix(home, "/")+"/") {
				return "/mnt/host" + strings.TrimPrefix(pwd, home)
			}
			return ""
		}
	}
	return ""
}

// ExecMachine opens an interactive login shell or executes a command inside the machine container.
func ExecMachine(base, hubName, machineName string, tty bool, command ...string) error {
	u := MachineUser(base, hubName, machineName)
	if u == "" {
		u = sh.EnvUser()
		if u == "" {
			u = "user"
		}
	}

	_ = SyncMachineGitConfig(base, hubName, machineName, u)

	cwd := HubCwd(base, hubName)

	ab := ""
	if space.AgentForwardWanted() {
		ab = fmt.Sprintf(`if [ -S "$SSH_AUTH_SOCK" ]; then sudo machinectl bind --mkdir %s "$SSH_AUTH_SOCK" /run/vmgen-agent.sock >/dev/null 2>&1; fi; `, machineName)
	}
	ae := `[ -S /run/vmgen-agent.sock ] && export SSH_AUTH_SOCK=/run/vmgen-agent.sock; `

	var remoteShellCmd string
	if len(command) > 0 {
		dir := cwd
		if dir == "" {
			dir = "/"
		}
		quotedArgs := make([]string, len(command))
		for i, a := range command {
			quotedArgs[i] = sh.Quote(a)
		}
		inner := fmt.Sprintf("%scd %s 2>/dev/null; exec \"$@\"", ae, sh.Quote(dir))
		remoteShellCmd = fmt.Sprintf("%ssudo machinectl shell %s@%s /bin/bash -c %s _ %s",
			ab, u, machineName, sh.Quote(inner), strings.Join(quotedArgs, " "))
	} else {
		dir := cwd
		if dir == "" {
			dir = "~"
		}
		inner := fmt.Sprintf("%scd %s 2>/dev/null; Z=$(command -v zsh 2>/dev/null) || Z=/bin/bash; exec \"$Z\" -l", ae, sh.Quote(dir))
		remoteShellCmd = fmt.Sprintf("%ssudo machinectl shell %s@%s /bin/sh -lc %s", ab, u, machineName, sh.Quote(inner))
	}

	cmd, err := space.HubSSH(base, hubName, tty, remoteShellCmd)
	if err != nil {
		return err
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// ShareNet updates the machine's configuration in the hub to join the host network namespace.
func ShareNet(base, hubName, machineName string) error {
	if strings.HasPrefix(machineName, "sp-") {
		return PrepareSpace(base, hubName, machineName)
	}
	nspawnPath := fmt.Sprintf("/etc/systemd/nspawn/%s.nspawn", machineName)
	checkCmd, err := space.HubSSH(base, hubName, false, "sudo", "grep", "-qx", "NamespacePath=/proc/1/ns/net", nspawnPath)
	if err == nil && checkCmd.Run() == nil {
		return nil
	}

	ui.Info("updating %s so it shares the hub's network", machineName)
	appendCmd := fmt.Sprintf("printf '\n[Network]\nNamespacePath=/proc/1/ns/net\n\n[Exec]\nPrivateUsers=no\n' >> %s", sh.Quote(nspawnPath))
	if cmd, err := space.HubSudo(base, hubName, false, "sh", "-c", appendCmd); err == nil {
		_ = cmd.Run()
	}

	if space.MachineState(base, hubName, machineName) == "running" {
		cmd, _ := space.HubSudo(base, hubName, false, "machinectl", "poweroff", machineName)
		if cmd != nil {
			_ = cmd.Run()
		}
		for i := 0; i < 30; i++ {
			if space.MachineState(base, hubName, machineName) != "running" {
				break
			}
			time.Sleep(1 * time.Second)
		}
	}
	return nil
}

// MachineChoices represents the list of supported container distributions.
var MachineChoices = []struct {
	ID    string
	Label string
}{
	{"ubuntu:26.04", "Ubuntu 26.04 LTS (resolute)"},
	{"ubuntu:24.04", "Ubuntu 24.04 LTS (noble)"},
	{"ubuntu:22.04", "Ubuntu 22.04 LTS (jammy)"},
	{"fedora:44", "Fedora 44"},
	{"fedora:43", "Fedora 43"},
	{"fedora:42", "Fedora 42"},
	{"arch", "Arch Linux (rolling, always current)"},
	{"debian:13", "Debian 13 (trixie)"},
	{"debian:12", "Debian 12 (bookworm)"},
	{"debian:11", "Debian 11 (bullseye)"},
}

// hubSudoFunc is a seam for tests.
var hubSudoFunc = space.HubSudo

// RemoveMachine stops a machine and deletes its files and settings in the hub. It reports failure, so a
// caller that also forgets the machine (a space) can keep its record when the files are still there.
// Starting a stopped hub is part of it (HubSudo does that).
func RemoveMachine(base, hubName, name string) error {
	if !machineNameRe.MatchString(name) {
		return fmt.Errorf("bad machine name %q", name)
	}
	// terminate is asynchronous: wait (up to 20 s) until the machine is gone, or rm hits busy files.
	// --one-file-system keeps rm out of anything mounted inside the machine (such as your project folder).
	script := `machinectl terminate "$1" 2>/dev/null || true
for i in $(seq 1 40); do machinectl show "$1" >/dev/null 2>&1 || break; sleep 0.5; done
systemctl stop "vmgen-net@$1.service" 2>/dev/null || true
for s in /run/systemd/system/vmgen-in-*.socket /run/systemd/system/vmgen-out-"$1"-*.socket; do
  [ "$(head -n1 "$s" 2>/dev/null)" = "# $1" ] || continue
  systemctl stop "$(basename "$s")" 2>/dev/null || true
  rm -f "$s" "${s%.socket}.service"
done
rm -f "/var/lib/machines/.vmgen/net/$1"
# a machine copied from a base is a subvolume, and booting it can create more inside, which
# "rm --one-file-system" would skip: delete those as subvolumes first
btrfs subvolume delete --recursive "/var/lib/machines/$1" >/dev/null 2>&1 || true
rm -rf --one-file-system "/var/lib/machines/$1" "/var/lib/machines/.vmgen/$1.env" "/etc/systemd/nspawn/$1.nspawn" "/etc/systemd/system/systemd-nspawn@$1.service.d"`
	c, err := hubSudoFunc(base, hubName, false, "bash", "-c", script, "rm-machine", name)
	if err != nil {
		return err
	}
	var errOut bytes.Buffer
	c.Stderr = &errOut
	if err := c.Run(); err != nil {
		return fmt.Errorf("could not remove %s in %s: %w: %s", name, hubName, err, strings.TrimSpace(errOut.String()))
	}
	return nil
}
