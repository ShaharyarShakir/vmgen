package vmrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Fake daemons are shells carrying the argument in their command line. This does not prove that a real
// virtiofsd keeps it there.
func TestShareDaemonsStopSignalsOnlyItsOwnDaemons(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "hub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	start := func(arg, pidFile string) chan struct{} {
		c := exec.Command("sh", "-c", "sleep 30; true", arg)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill() })
		os.WriteFile(filepath.Join(dir, pidFile), []byte(strconv.Itoa(c.Process.Pid)+"\n"), 0o644)
		done := make(chan struct{})
		go func() { c.Wait(); close(done) }()
		return done
	}
	ours := start("--socket-path="+dir+"/vfs-a.sock", "vfs-a.pid")
	reused := start("unrelated", "vfs-b.pid")

	ShareDaemonsStop(base, "hub")

	select {
	case <-ours:
	case <-time.After(5 * time.Second):
		t.Fatal("own daemon still running")
	}
	select {
	case <-reused:
		t.Fatal("signalled an unrelated process holding a stale pid")
	case <-time.After(300 * time.Millisecond):
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "vfs-*.pid")); len(left) != 0 {
		t.Fatalf("pid files left: %v", left)
	}
}
