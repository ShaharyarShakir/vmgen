package envs

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/nixenv"
)

// A kernel with virtio-pci, virtiofs and the PVH entry QEMU's microvm machine needs.
const (
	kernelURL = "https://github.com/cloud-hypervisor/linux/releases/download/ch-release-v7.2.8-20261209/bzImage-x86_64"
	kernelSum = "2a8b84bd605c38a189f578106c522390cc2a47c6110c9f110384ffbd261cfd86"
)

// guestInit is PID 1 inside the machine. It sets up the system, gives the console a shell, and powers off.
const guestInit = `#!/bin/bash
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev 2>/dev/null
mkdir -p /dev/pts /dev/shm /run /tmp /workspace
mount -t devpts devpts /dev/pts; mount -t tmpfs tmpfs /dev/shm; mount -t tmpfs tmpfs /run; mount -t tmpfs tmpfs /tmp
ip link set lo up; ip link set eth0 up; ip addr add 10.0.2.15/24 dev eth0; ip route add default via 10.0.2.2
rm -f /etc/resolv.conf; echo "nameserver 10.0.2.3" > /etc/resolv.conf
mount -t virtiofs project /workspace 2>/dev/null
for a in $(cat /proc/cmdline); do case $a in
  vmgen.name=*) hostname "${a#*=}"; echo "127.0.1.1 ${a#*=}" >> /etc/hosts ;;
  vmgen.size=*) s=${a#*=}; stty rows "${s%x*}" cols "${s#*x}" 2>/dev/null ;;
  vmgen.cmd=*) CMD=$(echo "${a#*=}" | base64 -d) ;;
esac; done
export HOME=/root TERM=xterm-256color LANG=C.UTF-8
. /etc/profile.d/vmgen.sh
cd /workspace
if [ -n "$CMD" ]; then
  bash -c "$CMD"; echo "vmgen-exit=$?"
else
  setsid -c -w bash -l <>/dev/ttyS0 >&0 2>&1
fi
sync; mount -o remount,ro / 2>/dev/null
echo 0 > /proc/sys/kernel/printk; echo b > /proc/sysrq-trigger
sleep 5
`

// Env is one environment.
type Env struct {
	Name   string   `json:"name"`
	Folder string   `json:"folder"`
	Layers []string `json:"layers"`
	Ports  []int    `json:"ports,omitempty"` // forwarded from this computer's 127.0.0.1
	Memory int      `json:"memory"`          // MiB
	CPUs   int      `json:"cpus"`
	Key    string   `json:"key"`
}

// Dir is where environments live.
func Dir(base string) string { return filepath.Join(base, "envs") }

func (e *Env) dir(base string) string { return filepath.Join(Dir(base), e.Name) }

// Disk is the environment's own disk: only what differs from the shared base.
func (e *Env) Disk(base string) string     { return filepath.Join(e.dir(base), "disk.qcow2") }
func (e *Env) baseDisk(base string) string { return filepath.Join(Dir(base), ".bases", e.Key+".ext4") }

// Load reads one environment.
func Load(base, name string) (*Env, error) {
	if !nameRE.MatchString(name) {
		return nil, fmt.Errorf("not an environment name: %q", name)
	}
	b, err := os.ReadFile(filepath.Join(Dir(base), name, "env.json"))
	if err != nil {
		return nil, fmt.Errorf("no environment %q (see: vmgen env ls)", name)
	}
	e := &Env{}
	return e, json.Unmarshal(b, e)
}

// List returns every environment, by name.
func List(base string) []*Env {
	files, _ := filepath.Glob(filepath.Join(Dir(base), "*", "env.json"))
	var out []*Env
	for _, f := range files {
		if e, err := Load(base, filepath.Base(filepath.Dir(f))); err == nil {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Running returns the QEMU process of a running environment, or 0.
func (e *Env) Running(base string) int {
	b, err := os.ReadFile(filepath.Join(e.dir(base), "pid"))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	// a pid file can outlive a reboot, so the process must be the one using this disk
	cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !strings.Contains(string(cmd), e.Disk(base)) {
		return 0
	}
	return pid
}

// Create builds the layers (once per set of layers) and makes the environment.
func Create(base string, e *Env, out io.Writer) error {
	nixenv.Ensure()
	if !nameRE.MatchString(e.Name) {
		return fmt.Errorf("name: small letters, digits and -, at most 31")
	}
	if _, err := os.Stat(e.dir(base)); err == nil {
		return fmt.Errorf("environment %q already exists", e.Name)
	}
	folder, err := filepath.Abs(e.Folder)
	if err != nil {
		return err
	}
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return fmt.Errorf("no such folder: %s", folder)
	}
	if home, _ := os.UserHomeDir(); folder == home || folder == "/" {
		return fmt.Errorf("pick a project folder, not %s: the machine can write everything in it", folder)
	}
	e.Folder = folder
	for _, p := range e.Ports {
		if p < 1024 || p > 65535 {
			return fmt.Errorf("port %d: use 1024 to 65535", p)
		}
	}
	file, err := Containerfile(base, e.Layers)
	if err != nil {
		return err
	}
	e.Key = key(file)
	if err := buildBase(base, e, file, out); err != nil {
		return err
	}
	if err := os.MkdirAll(e.dir(base), 0o700); err != nil {
		return err
	}
	overlay := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", "-F", "raw", "-b", e.baseDisk(base), e.Disk(base))
	overlay.Stdout, overlay.Stderr = out, out
	if err := overlay.Run(); err != nil {
		os.RemoveAll(e.dir(base))
		return fmt.Errorf("make the disk: %w", err)
	}
	b, _ := json.MarshalIndent(e, "", "  ")
	return os.WriteFile(filepath.Join(e.dir(base), "env.json"), b, 0o600)
}

// mke2fs prefers e2fsprogs' own over copies that other SDKs put on PATH.
func mke2fs() string {
	for _, d := range nixenv.CachedDirs() {
		if p := filepath.Join(d, "mke2fs"); isFile(p) {
			return p
		}
	}
	return "mke2fs"
}

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

// buildBase builds the container image and writes it to the shared disk for this key.
func buildBase(base string, e *Env, containerfile string, out io.Writer) error {
	disk := e.baseDisk(base)
	if isFile(disk) {
		fmt.Fprintln(out, "these layers are already built")
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(disk), 0o700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(filepath.Dir(disk), "build-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = exec.Command("podman", "unshare", "rm", "-rf", work).Run()
		os.RemoveAll(work)
	}()
	ctx := filepath.Join(work, "ctx")
	if err := os.MkdirAll(ctx, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(ctx, "vmgen-init"), []byte(guestInit), 0o755); err != nil {
		return err
	}
	tag := "localhost/vmgen-env:" + e.Key
	build := exec.Command("podman", "build", "-t", tag, "-f", "-", ctx)
	build.Stdin = strings.NewReader(containerfile + "COPY --chmod=755 vmgen-init /vmgen-init\n")
	build.Stdout, build.Stderr = out, out
	if err := build.Run(); err != nil {
		return fmt.Errorf("building the layers failed: %w", err)
	}
	fmt.Fprintln(out, "writing the disk image")
	id, err := exec.Command("podman", "create", tag, "/vmgen-init").Output()
	if err != nil {
		return fmt.Errorf("podman create: %w", err)
	}
	ctr := strings.TrimSpace(string(id))
	defer func() { _ = exec.Command("podman", "rm", ctr).Run() }()
	root, part := filepath.Join(work, "root"), disk+".part"
	// 32G is the most the disk can grow to; the file only takes what is written
	script := `set -o pipefail; mkdir "$1" && podman export "$2" | tar -x -C "$1" && "$3" -q -F -t ext4 -d "$1" "$4" 32G`
	pack := exec.Command("podman", "unshare", "bash", "-c", script, "pack", root, ctr, mke2fs(), part)
	pack.Stdout, pack.Stderr = out, out
	if err := pack.Run(); err != nil {
		os.Remove(part)
		return fmt.Errorf("writing the disk image failed: %w", err)
	}
	// the image is only a build cache now; the layers stay for the next build
	_ = exec.Command("podman", "rm", ctr).Run()
	return os.Rename(part, disk)
}

func kernel(base string, out io.Writer) (string, error) {
	path := filepath.Join(Dir(base), ".kernel", kernelSum[:12])
	if isFile(path) {
		return path, nil
	}
	fmt.Fprintln(out, "downloading the microVM kernel (9 MB)")
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Get(kernelURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("kernel download failed: %s %v", resp.Status, err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != kernelSum {
		return "", fmt.Errorf("kernel checksum mismatch, not using it")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, b, 0o600)
}

// qemuArgs is the machine: microvm with virtio over PCI, the project folder over virtiofs, user networking.
func qemuArgs(base string, e *Env, kernelPath, sock, cmd string, rows, cols int) []string {
	netdev := "user,id=n"
	for _, p := range e.Ports {
		netdev += fmt.Sprintf(",hostfwd=tcp:127.0.0.1:%d-:%d", p, p)
	}
	line := fmt.Sprintf("console=ttyS0 reboot=t panic=-1 quiet loglevel=1 root=/dev/vda rw rootfstype=ext4 init=/vmgen-init vmgen.name=%s vmgen.size=%dx%d", e.Name, rows, cols)
	if cmd != "" {
		line += " vmgen.cmd=" + base64.StdEncoding.EncodeToString([]byte(cmd))
	}
	mem := strconv.Itoa(e.Memory) + "M"
	return []string{
		"-M", "microvm,accel=kvm,graphics=off,pit=on,pic=on,rtc=on,pcie=on,memory-backend=mem",
		"-bios", "qboot.rom", "-cpu", "host", "-smp", strconv.Itoa(e.CPUs), "-m", mem,
		"-object", "memory-backend-memfd,id=mem,share=on,size=" + mem,
		"-nodefaults", "-no-user-config", "-nographic", "-no-reboot",
		"-chardev", "stdio,id=con,signal=off", "-serial", "chardev:con",
		"-kernel", kernelPath, "-append", line,
		"-drive", "id=root,if=none,format=qcow2,file=" + strings.ReplaceAll(e.Disk(base), ",", ",,"),
		"-device", "virtio-blk-pci,drive=root",
		"-netdev", netdev, "-device", "virtio-net-pci,netdev=n",
		"-chardev", "socket,id=fs,path=" + sock, "-device", "vhost-user-fs-pci,chardev=fs,tag=project",
	}
}

// Run boots the environment on this terminal: a shell, or one command. It returns when the machine is off.
func Run(base string, e *Env, cmd string) error {
	nixenv.Ensure()
	if e.Running(base) != 0 {
		return fmt.Errorf("%s is already running in another terminal", e.Name)
	}
	if len(cmd) > 1000 {
		return fmt.Errorf("command too long for the kernel command line")
	}
	kp, err := kernel(base, os.Stderr)
	if err != nil {
		return err
	}
	// sockets have a short path limit, so this does not live under VMGEN_HOME
	run, err := os.MkdirTemp(os.Getenv("XDG_RUNTIME_DIR"), "vmgen-env-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(run)
	sock := filepath.Join(run, "fs.sock")
	logf, err := os.OpenFile(filepath.Join(e.dir(base), "virtiofsd.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	uid, gid := os.Getuid(), os.Getgid()
	// root in the machine is you outside, so files it makes in the project are yours
	vfs := exec.Command("virtiofsd", "--socket-path="+sock, "--shared-dir="+e.Folder, "--sandbox", "none",
		"--translate-uid", fmt.Sprintf("map:0:%d:1", uid), "--translate-gid", fmt.Sprintf("map:0:%d:1", gid))
	vfs.Stdout, vfs.Stderr = logf, logf
	vfs.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	if err := vfs.Start(); err != nil {
		return fmt.Errorf("virtiofsd: %w", err)
	}
	defer func() { _ = vfs.Process.Kill(); _ = vfs.Wait() }()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	rows, cols := termSize()
	q := exec.Command("qemu-system-x86_64", qemuArgs(base, e, kp, sock, cmd, rows, cols)...)
	q.Stdin, q.Stdout, q.Stderr = os.Stdin, os.Stdout, os.Stderr
	// restore the terminal even if QEMU dies without doing it
	state, _ := exec.Command("sh", "-c", "stty -g < /dev/tty").Output()
	defer func() {
		if s := strings.TrimSpace(string(state)); s != "" {
			_ = exec.Command("sh", "-c", `stty "$1" < /dev/tty`, "stty", s).Run()
		}
	}()
	if err := q.Start(); err != nil {
		return fmt.Errorf("qemu: %w", err)
	}
	pid := filepath.Join(e.dir(base), "pid")
	_ = os.WriteFile(pid, []byte(strconv.Itoa(q.Process.Pid)), 0o600)
	defer os.Remove(pid)
	return q.Wait()
}

func termSize() (int, int) {
	out, err := exec.Command("sh", "-c", "stty size < /dev/tty").Output()
	var r, c int
	if err != nil {
		return 24, 80
	}
	if _, err := fmt.Sscan(string(out), &r, &c); err != nil || r < 1 || c < 1 {
		return 24, 80
	}
	return r, c
}

// Remove deletes an environment and, when nothing else uses it, its base disk. The project folder stays.
func Remove(base, name string) error {
	e, err := Load(base, name)
	if err != nil {
		return err
	}
	if e.Running(base) != 0 {
		return fmt.Errorf("%s is running; exit its shell first", name)
	}
	if err := os.RemoveAll(e.dir(base)); err != nil {
		return err
	}
	for _, other := range List(base) {
		if other.Key == e.Key {
			return nil
		}
	}
	os.Remove(e.baseDisk(base))
	_ = exec.Command("podman", "rmi", "localhost/vmgen-env:"+e.Key).Run()
	return nil
}
