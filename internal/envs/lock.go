package envs

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Several vmgen commands can meet on one machine: an editor opens more than one connection, and each starts
// the machine when it is off. Without a lock each start removed the sockets of the one before it and wrote
// its own pid file, which left a machine that neither start nor stop could reach.

// Locks that are not a machine's. Machine names start with a letter, so these cannot be one.
const (
	baseLock = ".base" // building the base disk
	newLock  = ".new"  // checking that a folder has no environment yet, and saving the new one
)

// waitNote is how long a command waits before it says what for.
var waitNote = time.Second

// lock waits until no other vmgen command works on name, and returns the unlock. The lock belongs to the open
// file, so it ends with the process, however that ends. The files stay: removing one that another command
// waits on would give two commands a lock each.
func lock(base, name string, out io.Writer) (unlock func(), err error) {
	dir := cacheDir(base, "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	start, told := time.Now(), false
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
		}
		if !told && time.Since(start) > waitNote {
			told = true
			fmt.Fprintf(out, "waiting for another vmgen command (%s)\n", strings.TrimPrefix(name, "."))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// lockEnv locks the machine and reads its settings again, because the command waited for may have changed them.
func (e *Env) lockEnv(base string, out io.Writer) (unlock func(), err error) {
	unlock, err = lock(base, e.Name, out)
	if err != nil {
		return nil, err
	}
	fresh, err := Load(base, e.Name)
	if err != nil {
		unlock()
		return nil, err
	}
	*e = *fresh
	return unlock, nil
}

// processes returns the pid and arguments of this computer's processes that match.
func processes(match func(args []string) bool) map[int][]string {
	found := map[int][]string{}
	files, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || len(b) == 0 {
			continue
		}
		args := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		if match(args) {
			pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(f)))
			found[pid] = args
		}
	}
	return found
}

func isProgram(args []string, name string) bool {
	return strings.Contains(filepath.Base(args[0]), name)
}

func hasPart(args []string, part string) bool {
	for _, a := range args[1:] {
		if strings.Contains(a, part) {
			return true
		}
	}
	return false
}

// sshForward finds the ssh port in QEMU's arguments; the second form is of machines started before passt.
var sshForward = regexp.MustCompile(`^vmgen-.*-ssh-(\d+)$|hostfwd=tcp:127\.0\.0\.1:(\d+)-:22(?:,|$)`)

// adopt finds the machine's QEMU when the pid file does not name it, and writes the pid and port files again.
func (e *Env) adopt(base string) {
	if e.PID(base) != 0 {
		return
	}
	disk := "file=" + qemuPath(e.Disk(base))
	for pid, args := range processes(func(a []string) bool { return isProgram(a, "qemu-system") && hasPart(a, disk) }) {
		for _, a := range args {
			if m := sshForward.FindStringSubmatch(a); m != nil {
				_ = os.WriteFile(filepath.Join(e.dir(base), "port"), []byte(m[1]+m[2]), 0o600)
				_ = os.WriteFile(filepath.Join(e.dir(base), "pid"), []byte(strconv.Itoa(pid)), 0o600)
				return
			}
		}
	}
}

// killServers ends virtiofsd and passt processes left from a start that did not finish. Each normally ends with
// its machine, but one that no machine ever connected to waits forever.
func (e *Env) killServers() {
	run := e.runDir() + "/"
	if len(processes(func(a []string) bool { return isProgram(a, "qemu-system") && hasPart(a, run) })) > 0 {
		return
	}
	for pid := range processes(func(a []string) bool {
		return isProgram(a, "virtiofsd") && hasPart(a, "--socket-path="+run) ||
			isProgram(a, "passt") && hasPart(a, passtSock(e.runDir()))
	}) {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
}
