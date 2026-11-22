// Package mvm manages native Firecracker microVMs directly on the host's KVM.
package mvm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/box"
	"vmgen/internal/registry"
)

const (
	BridgeName      = "vmgen-fc0"
	NetworkPrefix   = "172.30.0"
	TotalSlots      = 16
	DefaultCatalog  = "https://registry.firecrab.dev/kernel/catalog.json"
	DefaultRegistry = "https://registry.firecrab.dev"
)

var (
	nameRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,30}$`)
	sizeRegex = regexp.MustCompile(`^[0-9]+[MG]$`)
)

// InitScript is the lightweight init executed inside the microVM.
const InitScript = `#!/bin/sh
export PATH=/sbin:/bin:/usr/sbin:/usr/bin
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev 2>/dev/null
mkdir -p /dev/pts /run /tmp /root/.ssh; mount -t devpts devpts /dev/pts 2>/dev/null; mount -t tmpfs tmpfs /run; mount -t tmpfs tmpfs /tmp
for a in $(cat /proc/cmdline); do case $a in vmgen.ip=*) IP=${a#vmgen.ip=} ;; vmgen.gw=*) GW=${a#vmgen.gw=} ;; vmgen.name=*) NAME=${a#vmgen.name=} ;; esac; done
hostname "${NAME:-microvm}"; echo "${NAME:-microvm}" > /etc/hostname
ip link set lo up; ip link set eth0 up; ip addr add "$IP/24" dev eth0; ip route add default via "$GW"
printf "nameserver 1.1.1.1\nnameserver 8.8.8.8\n" > /etc/resolv.conf
cp /vmgen/authorized_keys /root/.ssh/authorized_keys; chmod 700 /root/.ssh; chmod 600 /root/.ssh/authorized_keys
if ! command -v zsh >/dev/null 2>&1; then
  if command -v apk >/dev/null 2>&1; then apk add --no-cache zsh >/dev/null 2>&1
  elif command -v apt-get >/dev/null 2>&1; then apt-get update >/dev/null 2>&1; DEBIAN_FRONTEND=noninteractive apt-get install -y zsh >/dev/null 2>&1
  elif command -v dnf >/dev/null 2>&1; then dnf install -y zsh >/dev/null 2>&1; fi
fi
H=$(grep "^root:" /etc/passwd 2>/dev/null | cut -d: -f6); [ -n "$H" ] || H=/root
if [ -f /vmgen/dotfiles.tgz ]; then
  mkdir -p "$H/.config"
  tar xz -f /vmgen/dotfiles.tgz -C "$H" >/dev/null 2>&1 || echo "vmgen: warning: the dotfiles could not be unpacked"
fi
if ! command -v starship >/dev/null 2>&1; then
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL https://starship.rs/install.sh | sh -s -- -y >/dev/null 2>&1 || true
  elif command -v wget >/dev/null 2>&1; then
    wget -qO- https://starship.rs/install.sh | sh -s -- -y >/dev/null 2>&1 || true
  elif command -v apk >/dev/null 2>&1; then apk add --no-cache starship >/dev/null 2>&1
  elif command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive apt-get install -y starship >/dev/null 2>&1
  elif command -v dnf >/dev/null 2>&1; then dnf install -y starship >/dev/null 2>&1; fi
fi
Z=$(command -v zsh 2>/dev/null || true)
if [ -n "$Z" ]; then
  grep -qx "$Z" /etc/shells 2>/dev/null || echo "$Z" >> /etc/shells
  chsh -s "$Z" root 2>/dev/null || sed -i "s|^root:\([^:]*:[^:]*:[^:]*:[^:]*:[^:]*:\).*|\1$Z|" /etc/passwd 2>/dev/null || true
fi
if ! command -v sshd >/dev/null 2>&1; then
  if command -v apk >/dev/null 2>&1; then apk add --no-cache openssh >/dev/null 2>&1
  elif command -v apt-get >/dev/null 2>&1; then apt-get update >/dev/null 2>&1; DEBIAN_FRONTEND=noninteractive apt-get install -y openssh-server >/dev/null 2>&1
  elif command -v dnf >/dev/null 2>&1; then dnf install -y openssh-server >/dev/null 2>&1; fi
fi
if command -v sshd >/dev/null 2>&1; then
  ssh-keygen -A >/dev/null 2>&1; mkdir -p /run/sshd /var/empty
  printf "PermitRootLogin prohibit-password\nPasswordAuthentication no\n" > /etc/ssh/sshd_config.d/vmgen.conf 2>/dev/null || printf "PermitRootLogin prohibit-password\nPasswordAuthentication no\n" >> /etc/ssh/sshd_config
  $(command -v sshd) && echo "vmgen: ssh ready on $IP"
else echo "vmgen: no sshd could be installed (no network?)"; fi
trap "sync; echo b > /proc/sysrq-trigger" INT TERM
while :; do sleep 3600 & wait $!; done
`

// MicroVM records the configuration of a local microVM.
type MicroVM struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Image string `json:"image"`
	IPv4  string `json:"ipv4"`
	VCPUs int    `json:"vcpus"`
	RAM   string `json:"ram"`
	Size  string `json:"size,omitempty"`
	Slot  int    `json:"slot,omitempty"`
	Key   string `json:"key,omitempty"`
	Kind  string `json:"kind"`
}

// Dir returns the root storage directory for microVMs: $BASE/mvm.
func Dir() string {
	return filepath.Join(registry.Base(), "mvm")
}

// VMDir returns the directory for a specific microVM.
func VMDir(name string) string {
	return filepath.Join(Dir(), name)
}

// ValidateName checks microVM naming constraints.
func ValidateName(name string) error {
	if !nameRegex.MatchString(name) {
		return fmt.Errorf("name '%s': letters, digits, hyphens (max 31)", name)
	}
	return nil
}

// ValidateSize checks RAM or disk size format.
func ValidateSize(size string) error {
	if !sizeRegex.MatchString(size) {
		return fmt.Errorf("bad size '%s' (e.g. 512M, 2G)", size)
	}
	return nil
}

// Arch returns the normalized CPU architecture (x86_64 or aarch64).
func Arch() (string, error) {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64", nil
	case "arm64":
		return "aarch64", nil
	default:
		return "", fmt.Errorf("unsupported CPU architecture: %s", runtime.GOARCH)
	}
}

// ResolveImage maps shorthand image names to container registry image URIs.
func ResolveImage(img string) string {
	if strings.Contains(img, "/") || strings.Contains(img, ":") {
		return img
	}
	return "docker.io/library/" + img + ":latest"
}

// SetupCommands generates the root commands needed to set up bridge and tap devices.
func SetupCommands() ([]string, error) {
	u, err := user.Current()
	if err != nil {
		return nil, err
	}
	username := u.Username

	cmds := []string{
		fmt.Sprintf("ip link show %s >/dev/null 2>&1 || ip link add %s type bridge", BridgeName, BridgeName),
		fmt.Sprintf("ip addr replace %s.1/24 dev %s", NetworkPrefix, BridgeName),
		fmt.Sprintf("ip link set %s up", BridgeName),
		"sysctl -qw net.ipv4.ip_forward=1",
		"nft add table ip vmgen_fc 2>/dev/null; nft flush table ip vmgen_fc",
		"nft add chain ip vmgen_fc vmgen_post '{ type nat hook postrouting priority 100 ; }'",
		fmt.Sprintf("nft add rule ip vmgen_fc vmgen_post ip saddr %s.0/24 ip daddr != %s.0/24 masquerade", NetworkPrefix, NetworkPrefix),
		"nft add chain ip vmgen_fc vmgen_fwd '{ type filter hook forward priority -1 ; }'",
		fmt.Sprintf("nft add rule ip vmgen_fc vmgen_fwd iifname \"%s\" accept", BridgeName),
		fmt.Sprintf("nft add rule ip vmgen_fc vmgen_fwd oifname \"%s\" ct state established,related accept", BridgeName),
	}

	for i := 0; i < TotalSlots; i++ {
		tap := fmt.Sprintf("vmgen-t%d", i)
		cmds = append(cmds,
			fmt.Sprintf("ip link show %s >/dev/null 2>&1 || ip tuntap add dev %s mode tap user %s", tap, tap, username),
			fmt.Sprintf("ip link set %s master %s; ip link set %s up", tap, BridgeName, tap),
		)
	}

	return cmds, nil
}

// IsBridgeUp checks if the bridge network interface exists and is up.
func IsBridgeUp() bool {
	cmd := exec.Command("ip", "link", "show", BridgeName)
	return cmd.Run() == nil
}

// Exists checks if a microVM is configured on disk.
func Exists(name string) bool {
	_, err := os.Stat(filepath.Join(VMDir(name), "meta.env"))
	return err == nil
}

// Names returns a sorted list of all configured microVM names.
func Names() []string {
	pattern := filepath.Join(Dir(), "*", "meta.env")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	var res []string
	for _, m := range matches {
		res = append(res, filepath.Base(filepath.Dir(m)))
	}
	sort.Strings(res)
	return res
}

// Load reads and parses meta.env for a microVM.
func Load(name string) (*MicroVM, error) {
	metaFile := filepath.Join(VMDir(name), "meta.env")
	data, err := os.ReadFile(metaFile)
	if err != nil {
		return nil, fmt.Errorf("no microVM '%s'", name)
	}

	m := &MicroVM{
		Name: name,
		Kind: "mvm",
	}

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := parts[0]
		v := strings.Trim(parts[1], "'\"")
		switch k {
		case "image":
			m.Image = v
		case "cpus":
			m.VCPUs, _ = strconv.Atoi(v)
		case "ram":
			m.RAM = v
		case "size":
			m.Size = v
		case "slot":
			m.Slot, _ = strconv.Atoi(v)
		case "key":
			m.Key = v
		case "ip":
			m.IPv4 = v
		}
	}
	m.State = State(name)
	return m, nil
}

// PID returns the process ID of a running Firecracker microVM, or 0 if stopped.
func PID(name string) int {
	pidFile := filepath.Join(VMDir(name), "pid")
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	// Check if process is alive
	if err := syscall.Kill(pid, 0); err == nil {
		return pid
	}
	return 0
}

// State returns "running" or "stopped".
func State(name string) string {
	if PID(name) > 0 {
		return "running"
	}
	return "stopped"
}

// FreeSlot finds the first unused slot (0..15).
func FreeSlot() (int, error) {
	used := map[int]bool{}
	for _, n := range Names() {
		if m, err := Load(n); err == nil {
			used[m.Slot] = true
		}
	}
	for i := 0; i < TotalSlots; i++ {
		if !used[i] {
			return i, nil
		}
	}
	return -1, fmt.Errorf("all %d microVM slots are in use", TotalSlots)
}

// ParseRAMMiB converts e.g. "512M" or "2G" to integer MiB.
func ParseRAMMiB(ram string) (int, error) {
	ram = strings.ToUpper(strings.TrimSpace(ram))
	if strings.HasSuffix(ram, "G") {
		n, err := strconv.Atoi(strings.TrimSuffix(ram, "G"))
		if err != nil {
			return 0, err
		}
		return n * 1024, nil
	}
	if strings.HasSuffix(ram, "M") {
		return strconv.Atoi(strings.TrimSuffix(ram, "M"))
	}
	return strconv.Atoi(ram)
}

// WriteConfig writes Firecracker's config.json.
func WriteConfig(m *MicroVM) error {
	d := VMDir(m.Name)
	memMiB, err := ParseRAMMiB(m.RAM)
	if err != nil {
		return fmt.Errorf("bad RAM format %s: %w", m.RAM, err)
	}

	mac := fmt.Sprintf("02:fc:00:00:00:%02x", m.Slot)
	tap := fmt.Sprintf("vmgen-t%d", m.Slot)
	gw := fmt.Sprintf("%s.1", NetworkPrefix)
	bootArgs := fmt.Sprintf("console=ttyS0 reboot=k panic=1 pci=off init=/vmgen-init vmgen.ip=%s vmgen.gw=%s vmgen.name=%s", m.IPv4, gw, m.Name)

	cfg := map[string]any{
		"boot-source": map[string]any{
			"kernel_image_path": filepath.Join(d, "kernel"),
			"boot_args":         bootArgs,
		},
		"drives": []map[string]any{
			{
				"drive_id":       "rootfs",
				"path_on_host":   filepath.Join(d, "rootfs.ext4"),
				"is_root_device": true,
				"is_read_only":   false,
			},
		},
		"machine-config": map[string]any{
			"vcpu_count":   m.VCPUs,
			"mem_size_mib": memMiB,
		},
		"network-interfaces": []map[string]any{
			{
				"iface_id":      "eth0",
				"guest_mac":     mac,
				"host_dev_name": tap,
			},
		},
	}

	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d, "config.json"), b, 0644)
}

// KernelCatalog represents the structure of kernel/catalog.json from FireCrab.
type KernelCatalog struct {
	Kernels []struct {
		Architecture string `json:"architecture"`
		Moniker      string `json:"moniker"`
		Version      string `json:"version"`
		Package      string `json:"package"`
		SHA256       string `json:"sha256"`
	} `json:"kernels"`
}

// GetKernel returns the path to a cached kernel, downloading one if necessary.
func GetKernel(customFile string) (string, error) {
	if customFile != "" {
		if _, err := os.Stat(customFile); err != nil {
			return "", fmt.Errorf("no such kernel file: %s", customFile)
		}
		return customFile, nil
	}

	arch, err := Arch()
	if err != nil {
		return "", err
	}

	dir := filepath.Join(Dir(), ".kernels", arch)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}

	// Check if already cached
	for _, pattern := range []string{"vmlinux-*", "Image-*"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		if len(matches) > 0 {
			sort.Strings(matches)
			return matches[len(matches)-1], nil
		}
	}

	// Check zstd
	if _, err := exec.LookPath("zstd"); err != nil {
		return "", fmt.Errorf("zstd not found: install zstd (NixOS: nix-shell -p zstd)")
	}

	catalogURL := os.Getenv("VMGEN_KERNEL_CATALOG")
	if catalogURL == "" {
		catalogURL = DefaultCatalog
	}
	registryURL := os.Getenv("VMGEN_KERNEL_REGISTRY")
	if registryURL == "" {
		registryURL = DefaultRegistry
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(catalogURL)
	if err != nil {
		return "", fmt.Errorf("could not fetch kernel catalog (%s): %w", catalogURL, err)
	}
	defer resp.Body.Close()

	var cat KernelCatalog
	if err := json.NewDecoder(resp.Body).Decode(&cat); err != nil {
		return "", fmt.Errorf("could not parse kernel catalog: %w", err)
	}

	type candidate struct {
		pkg, sha, ver string
	}
	var candidates []candidate
	for _, k := range cat.Kernels {
		if k.Architecture == arch && (k.Moniker == "" || k.Moniker == "stable") {
			candidates = append(candidates, candidate{pkg: k.Package, sha: k.SHA256, ver: k.Version})
		}
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("no %s kernel found in catalog; pass --kernel FILE", arch)
	}

	// Pick newest version
	chosen := candidates[len(candidates)-1]

	tmpDir, err := os.MkdirTemp("", "vmgen-k-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	pkgURL := strings.TrimRight(registryURL, "/") + "/" + strings.TrimLeft(chosen.pkg, "/")
	pkgFile := filepath.Join(tmpDir, "k.tar.zst")

	pkgResp, err := client.Get(pkgURL)
	if err != nil {
		return "", fmt.Errorf("kernel download failed from %s: %w", pkgURL, err)
	}
	defer pkgResp.Body.Close()

	out, err := os.Create(pkgFile)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hasher), pkgResp.Body); err != nil {
		out.Close()
		return "", err
	}
	out.Close()

	downloadedSum := hex.EncodeToString(hasher.Sum(nil))

	// Unpack: zstd -dc k.tar.zst | tar -x -C extract
	extractDir := filepath.Join(tmpDir, "x")
	if err := os.MkdirAll(extractDir, 0755); err != nil {
		return "", err
	}

	zstdCmd := exec.Command("zstd", "-dc", pkgFile)
	tarCmd := exec.Command("tar", "-x", "-C", extractDir)
	tarCmd.Stdin, err = zstdCmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := zstdCmd.Start(); err != nil {
		return "", fmt.Errorf("failed to start zstd: %w", err)
	}
	if err := tarCmd.Run(); err != nil {
		return "", fmt.Errorf("failed to extract kernel tar: %w", err)
	}
	if err := zstdCmd.Wait(); err != nil {
		return "", fmt.Errorf("zstd failed: %w", err)
	}

	// Find kernel binary
	var kernelPath string
	_ = filepath.Walk(extractDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		base := info.Name()
		if (strings.HasPrefix(base, "vmlinux") || strings.HasPrefix(base, "Image")) && !strings.HasSuffix(base, ".sig") {
			kernelPath = path
			return io.EOF // stop walk
		}
		return nil
	})

	if kernelPath == "" {
		return "", fmt.Errorf("no kernel file found in package %s", chosen.pkg)
	}

	// Verify checksum: package sha or kernel file sha
	kernelBytes, err := os.ReadFile(kernelPath)
	if err != nil {
		return "", err
	}
	kernelSum := fmt.Sprintf("%x", sha256.Sum256(kernelBytes))

	if downloadedSum != chosen.sha && kernelSum != chosen.sha {
		return "", fmt.Errorf("kernel checksum mismatch: catalog expected %s, got pkg %s / kernel %s", chosen.sha, downloadedSum, kernelSum)
	}

	dst := filepath.Join(dir, filepath.Base(kernelPath))
	if err := os.WriteFile(dst, kernelBytes, 0644); err != nil {
		return "", err
	}

	return dst, nil
}

// BuildRootfs creates an ext4 root filesystem from an OCI container image.
func BuildRootfs(image, outFile, size, keyFile, dotfilesTarGz string) error {
	eng, err := box.Engine()
	if err != nil {
		return err
	}
	for _, tool := range []string{"fakeroot", "mke2fs"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("%s not found (NixOS: nix-shell -p %s)", tool, tool)
		}
	}

	tmpDir, err := os.MkdirTemp("", "vmgen-rootfs-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	// Create temporary container
	createCmd := exec.Command(eng, "create", image)
	ctrOut, err := createCmd.Output()
	if err != nil {
		return fmt.Errorf("could not create container from %s: %w", image, err)
	}
	ctrID := strings.TrimSpace(string(ctrOut))
	defer func() {
		_ = exec.Command(eng, "rm", ctrID).Run()
	}()

	// Prepare vmgen directory, ssh authorized_keys, dotfiles, and init script natively in Go
	vmgenDir := filepath.Join(tmpDir, "vmgen")
	if err := os.MkdirAll(vmgenDir, 0755); err != nil {
		return err
	}
	keyData, err := os.ReadFile(keyFile)
	if err != nil {
		return fmt.Errorf("read ssh key %s: %w", keyFile, err)
	}
	if err := os.WriteFile(filepath.Join(vmgenDir, "authorized_keys"), keyData, 0600); err != nil {
		return err
	}
	if dotfilesTarGz != "" {
		if dfData, err := os.ReadFile(dotfilesTarGz); err == nil {
			_ = os.WriteFile(filepath.Join(vmgenDir, "dotfiles.tgz"), dfData, 0644)
		}
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "vmgen-init"), []byte(InitScript), 0755); err != nil {
		return err
	}

	// Extract container filesystem using fakeroot and tar directly
	exportCmd := exec.Command(eng, "export", ctrID)
	tarCmd := exec.Command("fakeroot", "tar", "-x", "-C", tmpDir)

	tarCmd.Stdin, err = exportCmd.StdoutPipe()
	if err != nil {
		return err
	}

	var stderrBuf bytes.Buffer
	tarCmd.Stderr = &stderrBuf

	if err := exportCmd.Start(); err != nil {
		return fmt.Errorf("failed to start container export: %w", err)
	}
	if err := tarCmd.Run(); err != nil {
		return fmt.Errorf("rootfs extraction failed: %w (stderr: %s)", err, stderrBuf.String())
	}
	if err := exportCmd.Wait(); err != nil {
		return fmt.Errorf("container export failed: %w", err)
	}

	// Build ext4 filesystem image directly with mke2fs inside fakeroot
	mkCmd := exec.Command("fakeroot", "mke2fs", "-q", "-t", "ext4", "-d", tmpDir, outFile, size)
	var mkStderr bytes.Buffer
	mkCmd.Stderr = &mkStderr
	if err := mkCmd.Run(); err != nil {
		return fmt.Errorf("mke2fs failed: %w (stderr: %s)", err, mkStderr.String())
	}

	return nil
}

// Start launches Firecracker in the background for a microVM.
func Start(name string) error {
	if State(name) == "running" {
		return nil
	}
	if !IsBridgeUp() {
		return fmt.Errorf("the microVM network is not set up: vmgen mvm setup")
	}

	m, err := Load(name)
	if err != nil {
		return err
	}

	d := VMDir(name)
	if err := WriteConfig(m); err != nil {
		return err
	}

	sockPath := filepath.Join(d, "api.sock")
	_ = os.Remove(sockPath)

	logPath := filepath.Join(d, "console.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer logFile.Close()

	fcCmd := exec.Command("firecracker", "--api-sock", sockPath, "--config-file", filepath.Join(d, "config.json"))
	fcCmd.Stdout = logFile
	fcCmd.Stderr = logFile
	fcCmd.Stdin = nil
	fcCmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := fcCmd.Start(); err != nil {
		return fmt.Errorf("failed to start firecracker: %w", err)
	}

	pid := fcCmd.Process.Pid
	_ = os.WriteFile(filepath.Join(d, "pid"), []byte(strconv.Itoa(pid)), 0644)

	// Wait 0.5s and check if process is alive
	time.Sleep(500 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err != nil {
		logTail, _ := os.ReadFile(logPath)
		return fmt.Errorf("firecracker exited at once: %s", string(logTail))
	}

	return nil
}

// Stop sends CtrlAltDel to Firecracker and terminates it.
func Stop(name string) error {
	pid := PID(name)
	if pid == 0 {
		return nil
	}

	d := VMDir(name)
	sockPath := filepath.Join(d, "api.sock")

	// Send SendCtrlAltDel via unix socket
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return net.Dial("unix", sockPath)
		},
	}
	client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	req, err := http.NewRequest("PUT", "http://localhost/actions", bytes.NewBufferString(`{"action_type":"SendCtrlAltDel"}`))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}

	// Poll up to 10s (40 * 250ms)
	for i := 0; i < 40; i++ {
		if err := syscall.Kill(pid, 0); err != nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}

	if err := syscall.Kill(pid, 0); err == nil {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		time.Sleep(500 * time.Millisecond)
		if err := syscall.Kill(pid, 0); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}

	_ = os.Remove(filepath.Join(d, "pid"))
	_ = os.Remove(sockPath)
	return nil
}

// Remove deletes the microVM directory and stops it if running.
func Remove(name string) error {
	_ = Stop(name)
	return os.RemoveAll(VMDir(name))
}

// PackDotfilesTar creates a tar.gz archive of dotfiles if directory exists.
func PackDotfilesTar(dotsDir, destFile string) error {
	if dotsDir == "" {
		return nil
	}
	st, err := os.Stat(dotsDir)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("dotfiles directory not found: %s", dotsDir)
	}

	out, err := os.Create(destFile)
	if err != nil {
		return err
	}
	defer out.Close()

	gw := gzip.NewWriter(out)
	defer gw.Close()

	tw := tar.NewWriter(gw)
	defer tw.Close()

	return filepath.Walk(dotsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dotsDir, path)
		if err != nil || rel == "." {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}
