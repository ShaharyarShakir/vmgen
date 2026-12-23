package envs

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/sh"
)

// The kernel: virtio over PCI, virtiofs and the PVH entry QEMU's microvm machine needs.
const (
	kernelURL = "https://github.com/cloud-hypervisor/linux/releases/download/ch-release-v7.2.8-20261209/bzImage-x86_64"
	kernelSum = "2a8b84bd605c38a189f578106c522390cc2a47c6110c9f110384ffbd261cfd86"
)

// Debian's official cloud image without cloud-init. Its checksum comes from the SHA512SUMS next to it.
const (
	imageDir  = "https://cloud.debian.org/images/cloud/trixie/latest/"
	imageName = "debian-13-nocloud-amd64.qcow2"
)

// diskSize is the most an environment's disk can grow to. Files take only what is written.
const diskSize = "32G"

func cacheDir(base, sub string) string { return filepath.Join(Dir(base), "."+sub) }

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }

var httpClient = &http.Client{Timeout: 30 * time.Minute}

func download(url string, limit int64) ([]byte, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// Kernel returns the checked kernel, downloading it the first time.
func Kernel(base string, out io.Writer) (string, error) {
	path := filepath.Join(cacheDir(base, "kernel"), kernelSum[:16])
	if isFile(path) {
		return path, nil
	}
	fmt.Fprintln(out, "downloading the kernel (9 MB)")
	b, err := download(kernelURL, 64<<20)
	if err != nil {
		return "", fmt.Errorf("kernel download: %w", err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != kernelSum {
		return "", fmt.Errorf("kernel checksum mismatch, not using it")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, writeAtomic(path, b)
}

func writeAtomic(path string, b []byte) error {
	// a name of its own, as another command may write the same file now; CreateTemp makes it 0600
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".part*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

var sumLine = regexp.MustCompile(`(?m)^([0-9a-f]{128})\s+` + regexp.QuoteMeta(imageName) + `$`)

// Refresh makes the next EnsureBase ask Debian for a newer image (vmgen base --refresh).
var Refresh bool

// image returns the checked Debian image. The one already here is used without asking the network;
// with Refresh, or when there is none, Debian's newest is downloaded.
func image(base string, out io.Writer) (path, sum string, err error) {
	dir := cacheDir(base, "images")
	if !Refresh {
		if p, s, err := latestImage(base); err == nil {
			return p, s, nil
		}
	}
	sums, err := download(imageDir+"SHA512SUMS", 1<<20)
	if err != nil {
		if p, s, lerr := latestImage(base); lerr == nil {
			fmt.Fprintf(out, "cannot reach Debian (%v); using the image already here\n", err)
			return p, s, nil
		}
		return "", "", fmt.Errorf("Debian checksums: %w", err)
	}
	m := sumLine.FindSubmatch(sums)
	if m == nil {
		return "", "", fmt.Errorf("%s is not listed in Debian's SHA512SUMS", imageName)
	}
	sum = string(m[1])[:16]
	path = filepath.Join(dir, "debian-13-"+sum+".qcow2")
	if isFile(path) {
		return path, sum, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	fmt.Fprintln(out, "downloading Debian 13 (about 400 MB, once)")
	resp, err := httpClient.Get(imageDir + imageName)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Debian image: %s", resp.Status)
	}
	f, err := os.OpenFile(path+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", err
	}
	h := sha512.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 4<<30))
	f.Close()
	if err == nil && hex.EncodeToString(h.Sum(nil)) != string(m[1]) {
		err = fmt.Errorf("Debian image checksum mismatch, not using it")
	}
	if err != nil {
		os.Remove(path + ".part")
		return "", "", err
	}
	return path, sum, os.Rename(path+".part", path)
}

// guestUser is the user inside every machine: the same name, uid and gid as here, so files in the
// project folder keep their owner both ways.
type guestUser struct {
	Name     string
	UID, GID int
}

func currentUser() (guestUser, error) {
	u := sh.EnvUser()
	if u == "" || u == "root" {
		return guestUser{}, fmt.Errorf("$USER must be a plain user name, not root")
	}
	return guestUser{u, os.Getuid(), os.Getgid()}, nil
}

// baseKey names a base disk: it changes when the image, the scripts or the user change.
func baseKey(imageSum string, u guestUser) string {
	h := sha256.New()
	for _, s := range []string{imageSum, basePackages, setupScript, bootScript, packagesScript, idleScript, bootUnit, idleUnit,
		u.Name, strconv.Itoa(u.UID), strconv.Itoa(u.GID)} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func baseDisk(base, key string) string { return filepath.Join(cacheDir(base, "bases"), key+".raw") }

// EnsureBase returns the key of the current base disk, building it if needed (about 2 minutes, once).
func EnsureBase(base string, out io.Writer) (string, error) {
	unlock, err := lock(base, baseLock, out)
	if err != nil {
		return "", err
	}
	defer unlock()
	u, err := currentUser()
	if err != nil {
		return "", err
	}
	img, sum, err := image(base, out)
	if err != nil {
		return "", err
	}
	key := baseKey(sum, u)
	disk := baseDisk(base, key)
	if isFile(disk) {
		return key, nil
	}
	if err := CheckHost(); err != nil {
		return "", err
	}
	kp, err := Kernel(base, out)
	if err != nil {
		return "", err
	}
	start := time.Now()
	fmt.Fprintln(out, "building the base disk (Debian 13 and the build tools, once)")
	if err := os.MkdirAll(filepath.Dir(disk), 0o700); err != nil {
		return "", err
	}
	part := disk + ".part"
	defer os.Remove(part)
	steps := [][]string{
		{"qemu-img", "convert", "-O", "raw", img, part},
		{"truncate", "-s", diskSize, part},
		{"sfdisk", "-q", "--relocate", "gpt-bak-std", part},
	}
	for _, s := range steps {
		if b, err := exec.Command(s[0], s[1:]...).CombinedOutput(); err != nil {
			return "", fmt.Errorf("%s: %v: %s", s[0], err, b)
		}
	}
	// the root filesystem is partition 1 and the last one on the disk: give it all the new space
	grow := exec.Command("sfdisk", "-q", "--no-reread", "-N", "1", part)
	grow.Stdin = strings.NewReader(", +\n")
	if b, err := grow.CombinedOutput(); err != nil {
		return "", fmt.Errorf("sfdisk: %v: %s", err, b)
	}
	if err := runSetup(base, kp, part, u, out); err != nil {
		return "", err
	}
	if err := os.Rename(part, disk); err != nil {
		return "", err
	}
	fmt.Fprintf(out, "base disk ready in %s\n", time.Since(start).Round(time.Second))
	return key, nil
}

var setupRC = regexp.MustCompile(`VMGEN-SETUP-RC=(\d+)`)

// runSetup boots the image once with a shell as PID 1 and runs setupScript in it over the serial console.
func runSetup(base, kernelPath, disk string, u guestUser, out io.Writer) error {
	share, err := os.MkdirTemp("", "vmgen-setup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(share)
	files := map[string]string{
		"setup.sh": setupScript, "vmgen-boot": bootScript, "vmgen-idle": idleScript, "vmgen-packages": packagesScript,
		"vmgen-boot.service": bootUnit, "vmgen-idle.service": idleUnit,
	}
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(share, n), []byte(c), 0o755); err != nil {
			return err
		}
	}
	sock := filepath.Join(share, "fs.sock")
	sandbox, _ := FileSandbox()
	vfs := exec.Command("virtiofsd", "--socket-path="+sock, "--shared-dir="+share, "--sandbox", sandbox, "--readonly")
	vfs.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := vfs.Start(); err != nil {
		return fmt.Errorf("virtiofsd: %w", err)
	}
	defer func() { _ = vfs.Process.Kill(); _ = vfs.Wait() }()
	if !waitFile(sock, 5*time.Second) {
		return fmt.Errorf("virtiofsd did not start")
	}
	args := machineArgs(kernelPath, 2048, 2,
		"console=ttyS0 root=/dev/vda1 rw init=/bin/bash reboot=t panic=-1 loglevel=4")
	args = append(args,
		"-chardev", "stdio,id=con,signal=off", "-serial", "chardev:con",
		"-drive", "id=root,if=none,format=raw,file="+qemuPath(disk), "-device", "virtio-blk-pci,drive=root",
		"-netdev", "user,id=n", "-device", "virtio-net-pci,netdev=n",
		"-chardev", "socket,id=fs0,path="+sock, "-device", "vhost-user-fs-pci,chardev=fs0,tag=setup")
	q := exec.Command("qemu-system-x86_64", args...)
	q.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	stdin, err := q.StdinPipe()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	q.Stdout, q.Stderr = pw, pw
	if err := q.Start(); err != nil {
		return fmt.Errorf("qemu: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- q.Wait(); pw.Close() }()
	logf, _ := os.Create(filepath.Join(cacheDir(base, "bases"), "setup.log"))
	defer logf.Close()

	// lines from the console; the shell prompt has no newline, so look at partial reads too
	rc := -1
	sent := false
	cmd := fmt.Sprintf("mkdir -p /mnt/setup && mount -t virtiofs setup /mnt/setup && bash /mnt/setup/setup.sh %s %d %d; "+
		"echo VMGEN-SETUP-RC=$?; sync; umount /mnt/setup; mount -o remount,ro /; echo b > /proc/sysrq-trigger\n",
		sh.Quote(u.Name), u.UID, u.GID)
	r := bufio.NewReader(pr)
	var line bytes.Buffer
	timer := time.AfterFunc(30*time.Minute, func() { _ = q.Process.Kill() })
	defer timer.Stop()
	for {
		b, err := r.ReadByte()
		if err != nil {
			break
		}
		if logf != nil {
			logf.Write([]byte{b})
		}
		if b != '\n' {
			line.WriteByte(b)
			if !sent && bytes.HasSuffix(line.Bytes(), []byte("# ")) {
				sent = true
				if _, err := io.WriteString(stdin, cmd); err != nil {
					return err
				}
			}
			continue
		}
		s := strings.TrimRight(line.String(), "\r")
		line.Reset()
		if m := setupRC.FindStringSubmatch(s); m != nil {
			rc, _ = strconv.Atoi(m[1])
		}
		if strings.HasPrefix(s, "vmgen: ") {
			fmt.Fprintln(out, s)
		}
	}
	<-done
	if rc != 0 {
		return fmt.Errorf("base setup failed (exit %d); see %s", rc, filepath.Join(cacheDir(base, "bases"), "setup.log"))
	}
	return nil
}

func waitFile(p string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// qemuPath escapes a path for a QEMU option value.
func qemuPath(p string) string { return strings.ReplaceAll(p, ",", ",,") }

// machineArgs is the part of the QEMU command line every machine shares.
func machineArgs(kernelPath string, memMiB, cpus int, cmdline string) []string {
	mem := strconv.Itoa(memMiB) + "M"
	return []string{
		"-M", "microvm,accel=kvm,pit=on,pic=on,rtc=on,pcie=on,graphics=off,memory-backend=mem",
		"-bios", "qboot.rom", "-cpu", "host", "-smp", strconv.Itoa(cpus), "-m", mem,
		"-object", "memory-backend-memfd,id=mem,share=on,size=" + mem,
		"-nodefaults", "-no-user-config", "-display", "none", "-no-reboot",
		"-device", "virtio-rng-pci",
		"-kernel", kernelPath, "-append", cmdline,
	}
}

// RemoveUnusedBases deletes base disks no environment uses, except the newest.
func RemoveUnusedBases(base, keep string) {
	used := map[string]bool{keep: true}
	for _, e := range List(base) {
		used[e.Base] = true
	}
	files, _ := filepath.Glob(filepath.Join(cacheDir(base, "bases"), "*.raw"))
	for _, f := range files {
		if !used[strings.TrimSuffix(filepath.Base(f), ".raw")] {
			os.Remove(f)
		}
	}
}
