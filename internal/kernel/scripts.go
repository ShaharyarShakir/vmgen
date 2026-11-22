package kernel

import (
	"fmt"
	"regexp"
	"strings"
	"vmgen/internal/sh"
)

// Layout, all inside the project folder (/workspace in a space).
const (
	WS       = "/workspace"
	BusyBoxV = "1.36.1"
	GDBPort  = 1234
)

const srcDetect = `SRC=%s
if [ -z "$SRC" ]; then
  if [ -f /workspace/Kconfig ] && [ -d /workspace/kernel ]; then SRC=/workspace
  elif [ -d /workspace/linux ]; then SRC=/workspace/linux
  else echo "no kernel tree: use --src DIR, or vmgen kernel fetch VERSION" >&2; exit 1; fi
fi
[ -f "$SRC/Kconfig" ] || { echo "$SRC is not a kernel source tree" >&2; exit 1; }
`

// BuildDir is where kernel build output for b lives.
func BuildDir(b Board) string { return WS + "/.kbuild/" + b.Name }

// RootfsFile is the initramfs for b.
func RootfsFile(b Board) string { return WS + "/.rootfs/" + b.Name + "/rootfs.cpio.gz" }

var debugConfig = []string{"DEBUG_KERNEL", "DEBUG_INFO", "DEBUG_INFO_DWARF_TOOLCHAIN_DEFAULT", "GDB_SCRIPTS", "RANDOMIZE_BASE=n"}

const head = "set -euo pipefail\n"

func makeVars(b Board) string {
	if b.Cross == "" {
		return "ARCH=" + b.KArch
	}
	return "ARCH=" + b.KArch + " CROSS_COMPILE=" + b.Cross
}

var versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)

// ValidVersion accepts release numbers like 6.12 or 6.12.8 (what cdn.kernel.org has under vN.x).
func ValidVersion(v string) bool { return versionRe.MatchString(v) }

// FetchScript downloads and unpacks a kernel release into /workspace/linux.
func FetchScript(version string) string {
	major, _, _ := strings.Cut(version, ".")
	return head + fmt.Sprintf(`cd %s
if [ -d linux ]; then echo "linux/ already exists; leaving it alone"; exit 0; fi
wget -q --show-progress -O linux.tar.xz https://cdn.kernel.org/pub/linux/kernel/v%s.x/linux-%s.tar.xz
tar xf linux.tar.xz && mv linux-%s linux && rm linux.tar.xz
echo "kernel %s unpacked in %s/linux"
`, WS, major, version, version, version, WS)
}

// BuildScript configures and builds the kernel for b out of tree.
// cfg are extra CONFIG_X[=y|n|value] items applied with scripts/config.
func BuildScript(b Board, src string, jobs int, cfg []string) string {
	s := head + fmt.Sprintf(srcDetect, sh.Quote(src))
	s += fmt.Sprintf("O=%s\nmkdir -p \"$O\"\nJ=%d; [ \"$J\" -gt 0 ] || J=$(nproc)\n", sh.Quote(BuildDir(b)), jobs)
	s += fmt.Sprintf("CCV=()\nif command -v ccache >/dev/null 2>&1; then CCV=(\"CC=ccache %sgcc\"); fi\n", b.Cross)
	mk := fmt.Sprintf(`make -C "$SRC" O="$O" %s "${CCV[@]}"`, makeVars(b))
	s += `[ -f "$O/.config" ] || ` + mk + " " + b.Defconfig + "\n"
	// What gdb needs (Documentation/dev-tools/gdb-kernel-debugging.rst): debug info, and no address
	// randomization. Without DEBUG_INFO, vmlinux has no symbols and "hbreak start_kernel" fails.
	// Applied first, so a --config of the user still wins.
	cfg = append(append([]string{}, debugConfig...), cfg...)
	for _, c := range cfg {
		k, v, ok := strings.Cut(c, "=")
		if !ok {
			v = "y"
		}
		k = strings.TrimPrefix(k, "CONFIG_")
		switch v {
		case "y":
			s += fmt.Sprintf("\"$SRC/scripts/config\" --file \"$O/.config\" --enable %s\n", sh.Quote(k))
		case "n":
			s += fmt.Sprintf("\"$SRC/scripts/config\" --file \"$O/.config\" --disable %s\n", sh.Quote(k))
		default:
			s += fmt.Sprintf("\"$SRC/scripts/config\" --file \"$O/.config\" --set-str %s %s\n", sh.Quote(k), sh.Quote(v))
		}
	}
	s += mk + " olddefconfig\n"
	s += mk + " -j\"$J\" all\n" + mk + " modules_prepare\n"
	s += fmt.Sprintf("echo \"built: $O/%s\"\n", b.Image)
	return s
}

// RootfsScript builds a static BusyBox (cross-compiled) and packs an
// initramfs with a minimal /init, the classic "minimal Linux on QEMU" recipe.
func RootfsScript(b Board) string {
	cross := ""
	if b.Cross != "" {
		cross = " CROSS_COMPILE=" + b.Cross
	}
	return head + fmt.Sprintf(`OUT=%[1]s/.rootfs/%[2]s
BB=%[1]s/.rootfs/.busybox-%[2]s
mkdir -p "$OUT" %[1]s/.rootfs
if [ ! -d "$BB" ]; then
  wget -q -O %[1]s/.rootfs/busybox-%[3]s.tar.bz2.part https://busybox.net/downloads/busybox-%[3]s.tar.bz2
  rm -rf %[1]s/.rootfs/busybox-%[3]s
  tar xf %[1]s/.rootfs/busybox-%[3]s.tar.bz2.part -C %[1]s/.rootfs && mv %[1]s/.rootfs/busybox-%[3]s "$BB"
  rm -f %[1]s/.rootfs/busybox-%[3]s.tar.bz2.part
fi
cd "$BB"
export ARCH=%[4]s
make%[5]s defconfig >/dev/null
sed -i 's/^# CONFIG_STATIC is not set/CONFIG_STATIC=y/' .config
sed -i 's/^CONFIG_TC=y/# CONFIG_TC is not set/' .config
rm -rf "$OUT/root"
make%[5]s -j"$(nproc)" install CONFIG_PREFIX="$OUT/root" >/dev/null
cd "$OUT/root"
mkdir -p proc sys dev etc tmp root
cat > init <<'INIT'
#!/bin/sh
mount -t proc none /proc
mount -t sysfs none /sys
mount -t devtmpfs none /dev 2>/dev/null || mdev -s
echo "vmgen minimal system ready (Ctrl-A X quits QEMU)"
exec /bin/sh
INIT
chmod +x init
find . | cpio -o -H newc -R 0:0 --quiet | gzip > "$OUT/rootfs.cpio.gz"
echo "rootfs: $OUT/rootfs.cpio.gz"
`, WS, b.Name, BusyBoxV, b.KArch, cross)
}

// RunOpts tunes the QEMU command line.
type RunOpts struct {
	Mem    string
	Debug  bool // wait for gdb on :1234 (-s -S)
	Append string
	KVM    bool
}

// RunArgs is the qemu argument list for booting the board's kernel with its
// initramfs on the serial console. A "$DTB" word is filled in by RunScript.
func RunArgs(b Board, o RunOpts) []string {
	mem := o.Mem
	if mem == "" {
		mem = b.Mem
	}
	cmdline := "console=" + b.Console + " rdinit=/init"
	if o.Debug {
		cmdline += " nokaslr"
	}
	if o.Append != "" {
		cmdline += " " + o.Append
	}
	a := append([]string{}, b.Machine...)
	a = append(a, "-m", mem, "-nographic",
		"-kernel", BuildDir(b)+"/"+b.Image,
		"-initrd", RootfsFile(b), "-append", cmdline)
	if b.DTBGlob != "" {
		a = append(a, "-dtb", "$DTB")
	}
	if o.Debug {
		a = append(a, "-s", "-S")
	}
	if o.KVM && b.Name == "x86_64" {
		a = append(a, "-enable-kvm")
	}
	return a
}

// RunScript runs qemu (blocking, serial on stdio).
func RunScript(b Board, o RunOpts) string {
	s := head
	if b.DTBGlob != "" {
		s += fmt.Sprintf("DTB=$(find %s -name %s | head -n1)\n[ -n \"$DTB\" ] || { echo \"no %s in the build dir; run vmgen kernel build %s\" >&2; exit 1; }\n",
			sh.Quote(BuildDir(b)), sh.Quote(b.DTBGlob), b.DTBGlob, b.Name)
	}
	s += fmt.Sprintf("[ -f %s ] || { echo \"no kernel image; run vmgen kernel build %s\" >&2; exit 1; }\n", sh.Quote(BuildDir(b)+"/"+b.Image), b.Name)
	s += fmt.Sprintf("[ -f %s ] || { echo \"no rootfs; run vmgen kernel rootfs %s\" >&2; exit 1; }\n", sh.Quote(RootfsFile(b)), b.Name)
	args := RunArgs(b, o)
	q := make([]string, len(args))
	for i, x := range args {
		if x == "$DTB" {
			q[i] = `"$DTB"`
		} else {
			q[i] = sh.Quote(x)
		}
	}
	if o.Debug {
		s += fmt.Sprintf("echo \"waiting for gdb on :%d (run vmgen kernel gdb %s in another terminal)\"\n", GDBPort, b.Name)
	}
	return s + "exec " + b.Qemu + " " + strings.Join(q, " ") + "\n"
}

// GDBScript attaches gdb-multiarch to the QEMU gdb stub.
func GDBScript(b Board) string {
	arch := map[string]string{"arm": "arm", "aarch64": "aarch64", "riscv64": "riscv:rv64", "x86_64": "i386:x86-64"}[b.Name]
	return head + fmt.Sprintf(`exec gdb-multiarch -q %s \
  -ex %s -ex 'set pagination off' \
  -ex 'target remote :%d' -ex 'hbreak start_kernel' -ex 'continue'
`, sh.Quote(BuildDir(b)+"/vmlinux"), sh.Quote("set architecture "+arch), GDBPort)
}

// ModuleScript builds the module in dir against the board's kernel build dir.
func ModuleScript(b Board, dir string) string {
	return head + fmt.Sprintf(`[ -f %[1]s/.config ] || { echo "no kernel build for %[2]s; run vmgen kernel build %[2]s" >&2; exit 1; }
make -C %[1]s M=%[3]s %[4]s modules
ls %[3]s/*.ko
`, sh.Quote(BuildDir(b)), b.Name, sh.Quote(dir), makeVars(b))
}
