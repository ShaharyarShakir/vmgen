package envs

// A machine with a GPU (--with gpu) sends its Vulkan calls to this computer's driver (virtio-gpu, Venus).
// vmgen's microvm kernel has no graphics support, so such a machine boots the Debian kernel on its own disk:
// vmgen copies it out over ssh and hands it to QEMU at the next start.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// GPU reports whether one of the presets asked for gives the machine a GPU.
func (e *Env) GPU() bool {
	for _, s := range e.Sets {
		if Sets[s].GPU {
			return true
		}
	}
	return false
}

func (e *Env) bootDir(base string) string { return filepath.Join(e.dir(base), "boot") }

// gpuKernel is the copied kernel and its initrd, or false before the first copy.
func (e *Env) gpuKernel(base string) (kernel, initrd string, ok bool) {
	kernel = filepath.Join(e.bootDir(base), "vmlinuz")
	initrd = filepath.Join(e.bootDir(base), "initrd")
	return kernel, initrd, isFile(kernel) && isFile(initrd)
}

// newestKernel names the newest kernel on the machine's disk with graphics support (not the "cloud" one).
const newestKernel = `ls /boot/vmlinuz-*-amd64 | grep -v cloud | sort -V | tail -1 | sed 's|^/boot/vmlinuz-||'`

// copyKernel keeps the copy in step with the machine's newest Debian kernel. The machine has to run.
func (e *Env) copyKernel(base string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	read := func(remote string) ([]byte, error) {
		c := e.SSH(base, false, remote)
		x := exec.CommandContext(ctx, c.Path, c.Args[1:]...)
		b, err := x.Output()
		if err != nil {
			return nil, fmt.Errorf("copying the kernel out of %s: %w", e.Name, err)
		}
		return b, nil
	}
	b, err := read(newestKernel)
	if err != nil {
		return err
	}
	version := strings.TrimSpace(string(b))
	if !pkgRE.MatchString(version) {
		return fmt.Errorf("%s has no Debian kernel in /boot", e.Name)
	}
	stamp := filepath.Join(e.bootDir(base), "version")
	if old, err := os.ReadFile(stamp); err == nil && string(old) == version {
		if _, _, ok := e.gpuKernel(base); ok {
			return nil
		}
	}
	if err := os.MkdirAll(e.bootDir(base), 0o700); err != nil {
		return err
	}
	// without the stamp, a copy cut short is made again
	_ = os.Remove(stamp)
	for file, path := range map[string]string{"vmlinuz": "/boot/vmlinuz-", "initrd": "/boot/initrd.img-"} {
		b, err := read("sudo cat " + path + version)
		if err != nil {
			return err
		}
		if err := writeAtomic(filepath.Join(e.bootDir(base), file), b); err != nil {
			return err
		}
	}
	return writeAtomic(stamp, []byte(version))
}

const vulkanNix = `(import <nixpkgs> { }).vulkan-loader`

// hostVulkan is the folder QEMU needs on its library path to find Vulkan, or "" where the system finds it
// by itself. NixOS has no system library path.
func hostVulkan(base string, out io.Writer) (string, error) {
	if _, err := os.Stat("/run/current-system"); err != nil {
		return "", nil
	}
	link := filepath.Join(base, ".host", "vulkan-loader") // also keeps Nix from collecting it
	lib := filepath.Join(link, "lib")
	if isFile(filepath.Join(lib, "libvulkan.so")) {
		return lib, nil
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return "", err
	}
	fmt.Fprintln(out, "getting the Vulkan loader for this computer (once)")
	if b, err := exec.Command("nix-build", "--expr", vulkanNix, "--out-link", link).CombinedOutput(); err != nil {
		return "", fmt.Errorf("nix-build vulkan-loader: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return lib, nil
}

// gpuArgs gives the machine a GPU. It draws nothing here: windows still travel through waypipe.
func gpuArgs(args []string, initrd string) []string {
	for i := 1; i < len(args); i++ {
		if args[i-1] == "-display" {
			args[i] = "egl-headless"
		}
	}
	return append(args, "-initrd", initrd, "-device", "virtio-gpu-gl-pci,hostmem=2G,blob=true,venus=true")
}

// libraryPath is env with dir in front of LD_LIBRARY_PATH.
func libraryPath(env []string, dir string) []string {
	if old := os.Getenv("LD_LIBRARY_PATH"); old != "" {
		dir += ":" + old
	}
	return append(env, "LD_LIBRARY_PATH="+dir)
}
