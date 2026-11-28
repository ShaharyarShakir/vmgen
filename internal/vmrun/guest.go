package vmrun

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/datadisk"
	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

// ShareDaemonsStart starts one virtiofsd per share and waits for its socket (QEMU connects to these sockets).
func ShareDaemonsStart(base string, m *registry.Meta) error {
	shares := registry.Shares(base, m.Name)
	if len(shares) == 0 {
		return nil
	}
	nixenv.Ensure()
	vfsd, err := exec.LookPath("virtiofsd")
	if err != nil {
		return ui.Die("virtiofsd not found (NixOS: nix-shell -p virtiofsd)")
	}
	ShareDaemonsStop(base, m.Name)
	huid, hgid := os.Getuid(), os.Getgid()
	guid, ggid := envInt("VMGEN_GUEST_UID", 1000), envInt("VMGEN_GUEST_GID", 1000)
	for _, s := range shares {
		if st, err := os.Stat(s.HostPath); err != nil || !st.IsDir() {
			return ui.Die("shared folder is gone: %s  (remove the share: vmgen share rm %s %s)", s.HostPath, m.Name, s.Tag)
		}
		sock := registry.ShareSock(base, m.Name, s.Tag)
		opts := []string{"--socket-path=" + sock, "--shared-dir=" + s.HostPath, "--sandbox", "none"}
		if s.Mode == "ro" {
			opts = append(opts, "--readonly")
		}
		// the VM user is uid 1000 inside; show/write host files as you when your ids differ (raw: the guest sees your real ids)
		if s.Mode != "raw" && huid != guid {
			opts = append(opts, "--translate-uid", fmt.Sprintf("map:%d:%d:1", guid, huid))
		}
		if s.Mode != "raw" && hgid != ggid {
			opts = append(opts, "--translate-gid", fmt.Sprintf("map:%d:%d:1", ggid, hgid))
		}
		logPath := filepath.Join(base, m.Name, "virtiofsd-"+s.Tag+".log")
		lf, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		c := exec.Command(vfsd, opts...)
		c.Stdout, c.Stderr = lf, lf
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := c.Start(); err != nil {
			return err
		}
		pid := c.Process.Pid
		os.WriteFile(filepath.Join(base, m.Name, "vfs-"+s.Tag+".pid"), []byte(strconv.Itoa(pid)+"\n"), 0o644)
		exited := make(chan struct{})
		go func() { c.Wait(); close(exited) }()
		for i := 0; i < 50; i++ {
			if _, e := os.Stat(sock); e == nil {
				break
			}
			select {
			case <-exited:
				i = 50
			case <-time.After(100 * time.Millisecond):
			}
		}
		if _, e := os.Stat(sock); e != nil {
			if b, _ := os.ReadFile(logPath); len(b) > 0 {
				lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
				if len(lines) > 8 {
					lines = lines[len(lines)-8:]
				}
				fmt.Fprintln(os.Stderr, strings.Join(lines, "\n"))
			}
			ShareDaemonsStop(base, m.Name)
			return ui.Die("virtiofsd for '%s' did not start (log: %s)", s.Tag, logPath)
		}
	}
	return nil
}

// Start boots a VM headless through quickemu (log in NAME/vmgen.log).
func Start(base string, m *registry.Meta) error {
	if err := ShareDaemonsStart(base, m); err != nil {
		return err
	}
	nixenv.Ensure()
	lf, _ := os.OpenFile(filepath.Join(base, m.Name, "vmgen.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	// without "--public-dir none" quickemu shares your public folder (often the whole home) into the guest
	c := exec.Command("quickemu", "--vm", m.Name+".conf", "--display", "none", "--public-dir", "none")
	c.Dir, c.Stdout, c.Stderr = base, lf, lf
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Run(); err != nil {
		ShareDaemonsStop(base, m.Name)
		return err
	}
	sock := filepath.Join(base, m.Name, m.Name+"-monitor.socket")
	var err error
	for i := 0; i < 50; i++ { // quickemu may return just before the socket is there
		if err = restrictForwards(sock); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	Kill(base, m.Name)
	ShareDaemonsStop(base, m.Name)
	return ui.Die("%s was stopped: its ports could not be limited to this computer (%v)", m.Name, err)
}

func SSHArgs(m *registry.Meta, extra ...string) []string {
	a := append([]string{"-p", m.Port, "-i", m.KeyPath()}, SSHOpts...)
	a = append(a, extra...)
	return append(a, m.VMUser+"@localhost")
}

// WaitSSH waits (up to 7 minutes) until the guest answers over ssh.
func WaitSSH(m *registry.Meta) bool {
	ui.Info("Waiting for SSH on port %s ...", m.Port)
	deadline := time.Now().Add(420 * time.Second)
	for time.Now().Before(deadline) {
		c := exec.Command("ssh", append(SSHArgs(m, "-o", "ConnectTimeout=2", "-o", "BatchMode=yes"), "true")...)
		if c.Run() == nil {
			return true
		}
		time.Sleep(3 * time.Second)
	}
	return false
}

// dropStaleShares unmounts what an earlier share list mounted and the current one does not have: at boot the
// guest still follows its old fstab lines. The guest shell may be zsh, where "path" is not a free name.
func dropStaleShares(fstab string, shares []registry.Share) string {
	keep := []string{"''"}
	for _, s := range shares {
		keep = append(keep, sh.Quote(s.Tag+" "+s.GuestPath))
	}
	return `awk '/# vmgen-share$/{print $1" "$2}' ` + sh.Quote(fstab) + ` | while read -r tag mp; do case "$tag $mp" in ` +
		strings.Join(keep, "|") + `) ;; *) sudo umount -l "$mp" </dev/null 2>/dev/null || true ;; esac; done; `
}

// ShareMount writes the guest's fstab lines for the shares and mounts them (with no shares it just removes the old lines).
func ShareMount(base string, m *registry.Meta) {
	if m.VMUser == "" {
		return
	}
	script := dropStaleShares("/etc/fstab", registry.Shares(base, m.Name)) + `sudo sed -i "/# vmgen-share$/d" /etc/fstab; sudo systemctl daemon-reload; `
	n := 0
	hasTools := false
	hasCache := false
	for _, s := range registry.Shares(base, m.Name) {
		ro := ""
		if s.Mode == "ro" {
			ro = ",ro"
		}
		if s.Tag == "vmgen-tools" {
			hasTools = true
		}
		if s.Tag == "vmgen-cache" {
			hasCache = true
		}
		script += fmt.Sprintf("sudo mkdir -p %s; ", s.GuestPath)
		script += fmt.Sprintf("echo '%s %s virtiofs defaults%s,nofail 0 0 # vmgen-share' | sudo tee -a /etc/fstab >/dev/null; ", s.Tag, s.GuestPath, ro)
		script += fmt.Sprintf("if ! mountpoint -q %s; then sudo mount -t virtiofs %s %s || echo 'vmgen: mounting %s failed (does this guest kernel have virtiofs?)' >&2; fi; ", s.GuestPath, s.Tag, s.GuestPath, s.Tag)
		n++
	}
	if hasTools {
		script += `if [ -d /opt/vmgen-tools/shims ]; then printf 'export MISE_DATA_DIR="/opt/vmgen-tools"\nexport MISE_CONFIG_DIR="/opt/vmgen-tools"\nexport PATH="/opt/vmgen-tools/shims:/opt/vmgen-tools/bin:$PATH"\n' | sudo tee /etc/profile.d/99-vmgen-tools.sh >/dev/null; sudo chmod 644 /etc/profile.d/99-vmgen-tools.sh 2>/dev/null || true; fi; `
	}
	if hasCache {
		script += `if [ -d /var/cache/vmgen ]; then printf '%s' ` + sh.Quote(toolchain.CacheExports("")) + ` | sudo tee /etc/profile.d/99-vmgen-cache.sh >/dev/null; sudo chmod 644 /etc/profile.d/99-vmgen-cache.sh 2>/dev/null || true; fi; `
	}
	c := exec.Command("ssh", append(SSHArgs(m, "-o", "BatchMode=yes"), script)...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if c.Run() != nil {
		ui.Warn("could not mount shares in %s (see above); try: vmgen ssh %s  then  sudo mount -t virtiofs TAG PATH", m.Name, m.Name)
	}
	if n > 0 {
		ui.Info("%d shared folder(s) mounted in %s", n, m.Name)
	}
}

func DataFsGrow(m *registry.Meta) {
	if m.DataDisk == "" {
		return
	}
	_ = exec.Command("ssh", append(SSHArgs(m, "-o", "BatchMode=yes"), "sudo sh -c "+sh.Quote(datadisk.GrowScript()))...).Run()
}
