package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/kernel"
)

func TestKindPackages(t *testing.T) {
	if p, err := kindPackages("", "", "deb"); p != "" || err != nil {
		t.Fatal(p, err)
	}
	p, err := kindPackages("kernel", "arm", "deb")
	if err != nil || !strings.Contains(p, "gcc-arm-linux-gnueabi") || !strings.Contains(p, "gdb-multiarch") {
		t.Fatal(p, err)
	}
	if p, _ := kindPackages("kernel", "", "deb"); !strings.Contains(p, "gcc-aarch64-linux-gnu") {
		t.Fatal("default arch should be aarch64:", p)
	}
	if _, err := kindPackages("kernel", "arm", "rpm"); err == nil {
		t.Fatal("rpm must be refused")
	}
	if _, err := kindPackages("kernel", "mips", "deb"); err == nil {
		t.Fatal("unknown arch must be refused")
	}
	if p, err := kindPackages("c", "", "deb"); err != nil || !strings.Contains(p, "cmake") || !strings.Contains(p, "clangd") {
		t.Fatal(p, err)
	}
	if _, err := kindPackages("c", "", "arch"); err == nil {
		t.Fatal("arch family must be refused for --kind c")
	}
	if _, err := kindPackages("web", "", "deb"); err == nil {
		t.Fatal("unknown kind must be refused")
	}
}

func TestWriteModule(t *testing.T) {
	b, _ := kernel.Get("riscv64")
	d := filepath.Join(t.TempDir(), "modules", "hello")
	if err := writeModule(d, kernel.DefaultDriverSpec("hello"), b); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"hello.c", "Makefile"} {
		if _, err := os.Stat(filepath.Join(d, f)); err != nil {
			t.Fatal(err)
		}
	}
	mk, _ := os.ReadFile(filepath.Join(d, "Makefile"))
	if !strings.Contains(string(mk), "riscv64-linux-gnu-") {
		t.Fatal(string(mk))
	}
}

func TestModuleNameRe(t *testing.T) {
	for _, bad := range []string{"", "1a", "a-b", "a b", "../x", "a;rm"} {
		if moduleNameRe.MatchString(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if !moduleNameRe.MatchString("hello_2") {
		t.Fatal("hello_2 should pass")
	}
}

func TestKernelUsageAndBoards(t *testing.T) {
	if err := cmdKernel(nil); err != nil {
		t.Fatal(err)
	}
	if err := cmdKernel([]string{"boards"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdKernel([]string{"build", "mips"}); err == nil {
		t.Fatal("unknown board must fail")
	}
	if err := cmdKernel([]string{"run", "arm", "--bogus"}); err == nil {
		t.Fatal("unknown option must fail")
	}
}
