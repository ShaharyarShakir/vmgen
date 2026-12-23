package envs

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLockLetsOneCommandInAtATime(t *testing.T) {
	base := t.TempDir()
	var inside, most atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := lock(base, "web", io.Discard)
			if err != nil {
				t.Error(err)
				return
			}
			most.Store(max(most.Load(), inside.Add(1)))
			time.Sleep(5 * time.Millisecond)
			inside.Add(-1)
			unlock()
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Fatalf("%d commands were inside at once", most.Load())
	}
}

func TestLocksOfTwoMachinesAreApart(t *testing.T) {
	base := t.TempDir()
	a, err := lock(base, "a", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer a()
	done := make(chan struct{})
	go func() {
		if b, err := lock(base, "b", io.Discard); err == nil {
			b()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("b waited for a")
	}
}

func TestLockSaysWhatItWaitsFor(t *testing.T) {
	old := waitNote
	waitNote = 0
	defer func() { waitNote = old }()
	base := t.TempDir()
	first, err := lock(base, "web", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, first)
	var out bytes.Buffer
	second, err := lock(base, "web", &out)
	if err != nil {
		t.Fatal(err)
	}
	second()
	if out.String() != "waiting for another vmgen command (web)\n" {
		t.Fatalf("said %q", out.String())
	}
}

func saved(t *testing.T, base string, e *Env) *Env {
	t.Helper()
	if err := os.MkdirAll(e.dir(base), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := e.save(base); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestLockEnvReadsWhatTheOtherCommandSaved(t *testing.T) {
	base := t.TempDir()
	e := saved(t, base, &Env{Name: "web", Memory: 1024})
	saved(t, base, &Env{Name: "web", Memory: 4096})
	unlock, err := e.lockEnv(base, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if e.Memory != 4096 {
		t.Fatalf("memory %d: the other command's change was lost", e.Memory)
	}
	os.RemoveAll(e.dir(base))
	if _, err := e.lockEnv(base, io.Discard); err == nil {
		t.Fatal("no error for a machine removed meanwhile")
	}
}

func TestSaveNewRefusesATakenFolder(t *testing.T) {
	base := t.TempDir()
	saved(t, base, &Env{Name: "one", Folder: "/p"})
	two := &Env{Name: "two", Folder: "/p"}
	os.MkdirAll(two.dir(base), 0o700)
	if two.saveNew(base, io.Discard) == nil {
		t.Fatal("two environments for one folder")
	}
}

// TestStandIn is not a test: it is the process the tests below start under another program's name.
func TestStandIn(t *testing.T) {
	if os.Getenv("VMGEN_STAND_IN") != "" {
		time.Sleep(time.Minute)
	}
}

func standIn(t *testing.T, program string, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self)
	c.Args = append([]string{program, "-test.run=^TestStandIn$", "--"}, args...)
	c.Env = append(os.Environ(), "VMGEN_STAND_IN=1")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	return c
}

func TestAdoptFindsALostMachine(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	base := t.TempDir()
	e := saved(t, base, &Env{Name: "web"})
	other := saved(t, base, &Env{Name: "web2"})
	q := standIn(t, "qemu-system-x86_64", e.qemuArgs(base, "/k", e.runDir(), 40123, "vmgen")...)
	// the pid file names a process that is gone, as after two starts at once
	os.WriteFile(filepath.Join(e.dir(base), "pid"), []byte("999999999"), 0o600)
	other.adopt(base)
	if other.PID(base) != 0 {
		t.Fatal("web2 took web's process")
	}
	e.adopt(base)
	if e.PID(base) != q.Process.Pid || e.SSHPort(base) != 40123 {
		t.Fatalf("pid %d port %d, want %d and 40123", e.PID(base), e.SSHPort(base), q.Process.Pid)
	}
}

func TestSSHPortFromQemuArgs(t *testing.T) {
	for _, a := range []string{"vmgen-my-ssh-1-ssh-40123", "user,id=n,hostname=web,hostfwd=tcp:127.0.0.1:40123-:22",
		"user,id=n,hostfwd=tcp:127.0.0.1:40123-:22,hostfwd=tcp:127.0.0.1:3000-:3000"} {
		if m := sshForward.FindStringSubmatch(a); m == nil || m[1]+m[2] != "40123" {
			t.Errorf("%s: %v", a, m)
		}
	}
}

func TestKillServersOnlyWithoutAMachine(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	e := &Env{Name: "web"}
	mine := standIn(t, "virtiofsd", "--socket-path="+filepath.Join(e.runDir(), "tools.sock"))
	standIn(t, "virtiofsd", "--socket-path="+filepath.Join((&Env{Name: "web2"}).runDir(), "tools.sock"))
	alive := func(name string) bool {
		return len(processes(func(a []string) bool {
			return isProgram(a, "virtiofsd") && hasPart(a, (&Env{Name: name}).runDir()+"/")
		})) > 0
	}
	q := standIn(t, "qemu-system-x86_64", "path="+filepath.Join(e.runDir(), "tools.sock"))
	e.killServers()
	time.Sleep(50 * time.Millisecond)
	if !alive("web") {
		t.Fatal("ended a running machine's file server")
	}
	_ = q.Process.Kill()
	_ = q.Wait()
	e.killServers()
	_ = mine.Wait()
	if alive("web") || !alive("web2") {
		t.Fatalf("web alive %v, web2 alive %v", alive("web"), alive("web2"))
	}
}

func TestWriteAtomicFromSeveralCommands(t *testing.T) {
	p := filepath.Join(t.TempDir(), "kernel")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := writeAtomic(p, bytes.Repeat([]byte(strconv.Itoa(i)), 1<<16)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	b, _ := os.ReadFile(p)
	if len(b) != 1<<16 || len(bytes.Trim(b, string(b[:1]))) != 0 {
		t.Fatal("the file mixes two writes")
	}
	if left, _ := filepath.Glob(p + ".part*"); len(left) != 0 {
		t.Fatal("left", left)
	}
}
