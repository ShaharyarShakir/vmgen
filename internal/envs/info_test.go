package envs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// These use a made-up /proc and plain files. What a real QEMU and its helpers look like was checked by hand.

func fakeProc(t *testing.T, root string, pid, parent int, ticks, start int64, rssKB, shmKB int, args ...string) {
	t.Helper()
	d := filepath.Join(root, fmt.Sprint(pid))
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (a) b (c) S %d 1 1 0 -1 0 0 0 0 0 %d %d 0 0 20 0 1 0 %d 0 0\n", pid, parent, ticks-1, 1, start)
	status := fmt.Sprintf("Name:\tx\nVmRSS:\t%d kB\nRssShmem:\t%d kB\n", rssKB, shmKB)
	for n, c := range map[string]string{"stat": stat, "status": status, "cmdline": strings.Join(args, "\x00") + "\x00"} {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHelpersAndUsage(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	e := &Env{Name: "web"}
	run := e.runDir()
	os.MkdirAll(run, 0o700)
	os.WriteFile(filepath.Join(run, "watch.pid"), []byte("40"), 0o600)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "sys"), 0o755)
	fakeProc(t, root, 10, 1, 100, 5, 4096, 3072, "qemu-system-x86_64", "-name", "vmgen-web")
	fakeProc(t, root, 20, 1, 10, 5, 2048, 1024, "/bin/virtiofsd", "--socket-path="+run+"/tools.sock")
	fakeProc(t, root, 21, 20, 10, 5, 1024, 0, "/bin/virtiofsd", "--socket-path="+run+"/tools.sock")
	fakeProc(t, root, 30, 1, 10, 5, 1024, 0, "pasta", "--", "sh", "sh", run+"/net.nft", "--socket", passtSock(run))
	fakeProc(t, root, 31, 30, 10, 5, 1024, 0, "passt.avx2", "--socket", passtSock(run))
	fakeProc(t, root, 40, 1, 10, 5, 1024, 0, "vmgen", "_watch", "web")
	fakeProc(t, root, 41, 40, 10, 5, 1024, 0, "ssh", "127.0.0.1")
	// not this machine's
	fakeProc(t, root, 50, 1, 10, 5, 1024, 0, "virtiofsd", "--socket-path="+run+"2/tools.sock")
	fakeProc(t, root, 51, 1, 10, 5, 1024, 0, "ssh", "-o", "ControlPath="+run+"/ssh")
	fakeProc(t, root, 52, 1, 10, 5, 1024, 0, "vim", passtSock(run))
	fakeProc(t, root, 53, 1, 10, 5, 1024, 0, "vmgen", "_watch", "web2")

	before := readProcs(root)
	h := e.helpers(before, 10)
	if want := []int{20, 21, 30, 31, 40, 41}; !slices.Equal(h, want) {
		t.Fatalf("%v, want %v", h, want)
	}
	fakeProc(t, root, 10, 1, 150, 5, 4096, 3072, "qemu-system-x86_64")
	fakeProc(t, root, 41, 40, 90, 77, 1024, 0, "ssh", "127.0.0.1") // another process with the same number
	after := readProcs(root)
	q := usage([]int{10}, before, after, 2*time.Second, true)
	if q != (Use{Processes: 1, MemoryBytes: 4 << 20, CPUSeconds: 1.5, CPUPercent: 25}) {
		t.Errorf("qemu %+v", q)
	}
	u := usage(append(h, 99), before, after, 2*time.Second, false)
	if u != (Use{Processes: 6, MemoryBytes: 6 << 20, CPUSeconds: 1.4, CPUPercent: 0}) {
		t.Errorf("helpers %+v", u)
	}
	if s := q.plus(u); s != (Use{Processes: 7, MemoryBytes: 10 << 20, CPUSeconds: 2.9, CPUPercent: 25}) {
		t.Errorf("sum %+v", s)
	}
	// a pid file left from before, whose number belongs to something else now
	os.WriteFile(filepath.Join(run, "watch.pid"), []byte("53"), 0o600)
	if h := e.helpers(after, 10); slices.Contains(h, 53) {
		t.Error("took another machine's helper")
	}
}

func TestBlocks(t *testing.T) {
	d := t.TempDir()
	out := filepath.Join(t.TempDir(), "big")
	os.WriteFile(out, make([]byte, 8<<20), 0o644)
	empty := blocks(d)
	a := filepath.Join(d, "a")
	os.WriteFile(a, []byte(strings.Repeat("x", 1<<20)), 0o644)
	one := blocks(d)
	if one-empty < 1<<20 || one-empty > 2<<20 {
		t.Skipf("this file system does not say how much a file takes: %d", one-empty)
	}
	os.Link(a, filepath.Join(d, "b"))
	os.Symlink(out, filepath.Join(d, "c"))
	os.WriteFile(filepath.Join(d, "holes"), nil, 0o644)
	os.Truncate(filepath.Join(d, "holes"), 1<<30)
	if n := blocks(d); n-one > 1<<16 {
		t.Errorf("%d bytes more for a second name, a link and a file of holes", n-one)
	}
	if blocks(filepath.Join(d, "none")) != 0 {
		t.Error("a missing folder takes space")
	}
}

func TestStatsOfAStoppedMachine(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "web", Ports: []int{3000}}
	os.MkdirAll(e.dir(base), 0o700)
	os.WriteFile(e.Disk(base), []byte("disk"), 0o600)
	start := time.Now()
	u := Stats(base, []*Env{e}, time.Minute)
	if len(u) != 1 || u[0].State != "stopped" || u[0].Total != (Use{}) || time.Since(start) > 10*time.Second {
		t.Fatalf("%+v", u)
	}
	if p := e.PortMap(base); len(p) != 1 || p[0] != (Port{3000, 3000, true}) {
		t.Fatal(p)
	}
}
