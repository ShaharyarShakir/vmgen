// Package vmrun runs and stops VMs on this machine: quickemu, the virtiofsd helpers for shared folders, ssh into the guest.
// It prints progress through internal/ui and asks through internal/prompt, but holds no command-line parsing (that is internal/cli).
package vmrun

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// SSHOpts are the options every vmgen ssh call carries (guest host keys change whenever a VM is recreated).
var SSHOpts = []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR"}

func Listening(m *registry.Meta) bool { return registry.Listening(m.PortInt()) }

// Kill force-stops a VM through quickemu.
func Kill(base, name string) {
	nixenv.Ensure()
	c := exec.Command("quickemu", "--vm", name+".conf", "--kill")
	c.Dir = base
	_ = c.Run()
}

// powerDown presses the ACPI power button through the QEMU monitor socket (installer and prebuilt VMs have no ssh user).
func powerDown(base, name string) bool {
	sock := filepath.Join(base, name, name+"-monitor.socket")
	if st, err := os.Stat(sock); err != nil || st.Mode()&os.ModeSocket == 0 {
		return false
	}
	c, err := net.DialTimeout("unix", sock, 3*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 4096)
	c.Read(buf)
	if _, err := c.Write([]byte("system_powerdown\n")); err != nil {
		return false
	}
	c.Read(buf)
	return true
}

// isShareDaemon reports whether pid still serves a socket in this VM's folder. A pid file outlives a
// reboot, and its number may by then belong to another process, or to one of our own threads.
func isShareDaemon(pid int, dir string) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return err == nil && strings.Contains(string(b), "--socket-path="+dir+"/vfs-")
}

// ShareDaemonsStop stops the virtiofsd processes of a VM's shared folders.
func ShareDaemonsStop(base, name string) {
	pids, _ := filepath.Glob(filepath.Join(base, name, "vfs-*.pid"))
	for _, p := range pids {
		if b, err := os.ReadFile(p); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n > 0 && isShareDaemon(n, filepath.Join(base, name)) {
				syscall.Kill(n, syscall.SIGTERM)
			}
		}
		os.Remove(p)
	}
	socks, _ := filepath.Glob(filepath.Join(base, name, "vfs-*.sock"))
	for _, s := range socks {
		os.Remove(s)
	}
}

func waitDown(m *registry.Meta, tries int) {
	for i := 0; i < tries && Listening(m); i++ {
		time.Sleep(500 * time.Millisecond)
	}
}

// Stop shuts a VM down, politely first (force skips that).
func Stop(base string, m *registry.Meta, force bool) {
	name := m.Name
	if !Listening(m) {
		ui.Info("%s is not running", name)
		return
	}
	if !force {
		ui.Info("shutting down %s", name)
		if m.VMUser != "" {
			nixenv.Ensure()
			args := append([]string{"-p", m.Port, "-i", m.KeyPath()}, SSHOpts...)
			args = append(args, "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", m.VMUser+"@localhost", "sudo systemctl poweroff")
			_ = exec.Command("ssh", args...).Run()
		} else {
			powerDown(base, name)
		}
		waitDown(m, 40)
	}
	if Listening(m) {
		if !force {
			ui.Warn("%s did not power off cleanly; forcing it", name)
		}
		Kill(base, name)
		waitDown(m, 30)
	}
	if Listening(m) {
		ui.Warn("%s is still shutting down", name)
	} else {
		ShareDaemonsStop(base, name)
		ui.OK("stopped %s", name)
	}
}

// EnsureStopped stops a running VM before a disk operation (asking first on a terminal, unless yes).
func EnsureStopped(base, name string, yes bool) error {
	m, err := registry.Load(base, name)
	if err != nil {
		return err
	}
	if !Listening(m) {
		return nil
	}
	if yes || (ui.IsTerminal() && prompt.Confirm(name+" is running. Shut it down first?")) {
		Stop(base, m, false)
		return nil
	}
	return ui.Die("%s is running; stop it first (vmgen stop %s)", name, name)
}

// QemuPID returns the process ID of the VM's QEMU process, or 0 if not found.
func QemuPID(base, name string) int {
	pidFile := filepath.Join(base, name, name+".pid")
	if data, err := os.ReadFile(pidFile); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
				return pid
			}
		}
	}
	matches, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	diskPattern := name + "/disk.qcow2"
	for _, m := range matches {
		data, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		cmdline := string(data)
		if strings.Contains(cmdline, "qemu") && strings.Contains(cmdline, diskPattern) {
			dir := filepath.Dir(m)
			pidStr := filepath.Base(dir)
			if pid, err := strconv.Atoi(pidStr); err == nil {
				return pid
			}
		}
	}
	return 0
}
