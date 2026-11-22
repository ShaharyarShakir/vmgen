package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func bashSyntax(t *testing.T, name, script string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), name+".sh")
	os.WriteFile(f, []byte(script), 0o644)
	if out, err := exec.Command("bash", "-n", f).CombinedOutput(); err != nil {
		t.Fatalf("%s: bash -n: %v\n%s\n%s", name, err, out, script)
	}
}

func TestScriptsAreValidBash(t *testing.T) {
	for _, n := range Names() {
		b, _ := Get(n)
		bashSyntax(t, n+"-build", BuildScript(b, "", 4, []string{"CONFIG_DEBUG_INFO=y", "CONFIG_X=n", "CONFIG_CMDLINE=a b"}))
		bashSyntax(t, n+"-rootfs", RootfsScript(b))
		bashSyntax(t, n+"-run", RunScript(b, RunOpts{Debug: true, Append: "quiet"}))
		bashSyntax(t, n+"-gdb", GDBScript(b))
		bashSyntax(t, n+"-mod", ModuleScript(b, "/workspace/modules/x y"))
	}
	bashSyntax(t, "fetch", FetchScript("6.12.8"))
}

func TestGetAndAlias(t *testing.T) {
	if b, err := Get("arm64"); err != nil || b.Name != "aarch64" {
		t.Fatalf("arm64 alias: %v %v", b, err)
	}
	if _, err := Get("mips"); err == nil || !strings.Contains(err.Error(), "aarch64") {
		t.Fatalf("want helpful error, got %v", err)
	}
}

func TestRunArgsArm(t *testing.T) {
	b, _ := Get("arm")
	got := strings.Join(RunArgs(b, RunOpts{Debug: true}), " ")
	for _, w := range []string{"-M versatilepb", "-m 256M", "-nographic", "console=ttyAMA0 rdinit=/init nokaslr", "-dtb $DTB", "-s -S", "/workspace/.kbuild/arm/arch/arm/boot/zImage", "/workspace/.rootfs/arm/rootfs.cpio.gz"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in %s", w, got)
		}
	}
	if strings.Contains(strings.Join(RunArgs(b, RunOpts{}), " "), "-S") {
		t.Error("-S without --debug")
	}
}

func TestBuildScriptCrossAndConfig(t *testing.T) {
	b, _ := Get("aarch64")
	s := BuildScript(b, "/src/linux", 0, []string{"CONFIG_GDB_SCRIPTS", "DEBUG_INFO=n", "LOCALVERSION=-x"})
	for _, w := range []string{"ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu-", "SRC='/src/linux'", "defconfig", "--enable 'GDB_SCRIPTS'", "--disable 'DEBUG_INFO'", "--set-str 'LOCALVERSION' '-x'", "olddefconfig", "modules_prepare", "ccache aarch64-linux-gnu-gcc"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q", w)
		}
	}
	n, _ := Get("x86_64")
	if strings.Contains(BuildScript(n, "", 2, nil), "CROSS_COMPILE") {
		t.Error("native board must not set CROSS_COMPILE")
	}
}

func TestDriverScaffold(t *testing.T) {
	b, _ := Get("arm")
	spec := DefaultDriverSpec("hello")
	c := GenerateDriverC(spec)
	if !strings.Contains(c, `#define DEVICE_NAME "hello"`) || !strings.Contains(c, "hello_init") {
		t.Fatal("driver source not filled in")
	}
	mk := GenerateDriverMakefile(spec, b)
	if !strings.Contains(mk, "obj-m += hello.o") || !strings.Contains(mk, "ARCH          ?= arm") || !strings.Contains(mk, ".kbuild/arm") {
		t.Fatal(mk)
	}
}

func TestBuildScriptEnablesDebugInfoForGDB(t *testing.T) {
	b, _ := Get("x86_64")
	s := BuildScript(b, "", 2, []string{"DEBUG_INFO=n"})
	for _, w := range []string{"--enable 'DEBUG_INFO'", "--enable 'GDB_SCRIPTS'", "--disable 'RANDOMIZE_BASE'", "olddefconfig"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q", w)
		}
	}
	// the user's own --config comes after the defaults, so it wins
	if strings.Index(s, "--disable 'DEBUG_INFO'") < strings.Index(s, "--enable 'DEBUG_INFO'") {
		t.Error("user config must be applied after the defaults")
	}
}

func TestValidVersion(t *testing.T) {
	for _, v := range []string{"6.12", "6.12.8", "5.4.280"} {
		if !ValidVersion(v) {
			t.Errorf("%s refused", v)
		}
	}
	for _, v := range []string{"", "6", "6.1;rm -rf /", "6.1.2.3", "$(id)", "6.1\n", "../x"} {
		if ValidVersion(v) {
			t.Errorf("%q accepted", v)
		}
	}
}

func TestRootfsAndDriverFixes(t *testing.T) {
	b, _ := Get("arm")
	r := RootfsScript(b)
	if !strings.Contains(r, "-R 0:0") || strings.Contains(r, "/tmp/busybox") {
		t.Error("initramfs files must be root-owned and the download must not use a fixed /tmp name")
	}
	c := GenerateDriverC(DefaultDriverSpec("hello"))
	if strings.Contains(c, "class_unregister") {
		t.Error("class_destroy already unregisters: calling both frees the class twice")
	}
	for _, w := range []string{".owner = THIS_MODULE", "KERNEL_VERSION(6, 4, 0)", "class_create(THIS_MODULE, CLASS_NAME)", "char __user *buffer"} {
		if !strings.Contains(c, w) {
			t.Errorf("driver lacks %q", w)
		}
	}
}
