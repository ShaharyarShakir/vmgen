// Package kernel builds Linux kernels, tiny BusyBox root filesystems and
// out-of-tree modules for QEMU boards, inside a space. It only generates
// shell scripts and QEMU command lines; running them is the CLI's job, so
// everything here is testable without a toolchain.
package kernel

import (
	"fmt"
	"sort"
	"strings"
)

// Board is one QEMU target.
type Board struct {
	Name      string   // vmgen name: arm, aarch64, riscv64, x86_64
	KArch     string   // kernel ARCH=
	Cross     string   // CROSS_COMPILE prefix ("" for native)
	Defconfig string   // make target that writes .config
	Image     string   // kernel image, relative to the build dir
	DTBGlob   string   // device tree name to look for, "" if none
	Qemu      string   // qemu binary
	Machine   []string // -M / -cpu flags
	Mem       string
	Console   string // kernel console= device
	Debian    []string
}

var boards = map[string]Board{
	"arm": {
		Name: "arm", KArch: "arm", Cross: "arm-linux-gnueabi-", Defconfig: "versatile_defconfig",
		Image: "arch/arm/boot/zImage", DTBGlob: "versatile-pb.dtb",
		Qemu: "qemu-system-arm", Machine: []string{"-M", "versatilepb"}, Mem: "256M", Console: "ttyAMA0",
		Debian: []string{"gcc-arm-linux-gnueabi", "qemu-system-arm"},
	},
	"aarch64": {
		Name: "aarch64", KArch: "arm64", Cross: "aarch64-linux-gnu-", Defconfig: "defconfig",
		Image: "arch/arm64/boot/Image",
		Qemu:  "qemu-system-aarch64", Machine: []string{"-M", "virt", "-cpu", "cortex-a57"}, Mem: "512M", Console: "ttyAMA0",
		Debian: []string{"gcc-aarch64-linux-gnu", "qemu-system-arm"},
	},
	"riscv64": {
		Name: "riscv64", KArch: "riscv", Cross: "riscv64-linux-gnu-", Defconfig: "defconfig",
		Image: "arch/riscv/boot/Image",
		Qemu:  "qemu-system-riscv64", Machine: []string{"-M", "virt"}, Mem: "512M", Console: "ttyS0",
		Debian: []string{"gcc-riscv64-linux-gnu", "qemu-system-misc"},
	},
	"x86_64": {
		Name: "x86_64", KArch: "x86", Cross: "", Defconfig: "x86_64_defconfig",
		Image: "arch/x86/boot/bzImage",
		Qemu:  "qemu-system-x86_64", Machine: []string{"-M", "q35"}, Mem: "512M", Console: "ttyS0",
		Debian: []string{"qemu-system-x86"},
	},
}

// Get returns the board for name. "aarch64" also answers to "arm64".
func Get(name string) (Board, error) {
	if name == "arm64" {
		name = "aarch64"
	}
	b, ok := boards[name]
	if !ok {
		return Board{}, fmt.Errorf("unknown board %q (have: %s)", name, strings.Join(Names(), ", "))
	}
	return b, nil
}

// Names lists the boards, sorted.
func Names() []string {
	var n []string
	for k := range boards {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// Packages is what a Debian-family space needs to build for b and to debug.
func Packages(b Board) []string {
	p := []string{"build-essential", "bc", "bison", "flex", "libssl-dev", "libelf-dev",
		"libncurses-dev", "cpio", "xz-utils", "gdb-multiarch", "ccache", "wget", "rsync", "kmod"}
	return append(p, b.Debian...)
}
