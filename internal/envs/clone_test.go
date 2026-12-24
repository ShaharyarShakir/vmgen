package envs

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCloneSettings(t *testing.T) {
	src := &Env{Name: "web", Folder: "/p/web", Sets: []string{"node", "gui"}, Tools: []string{"node@22"},
		Packages: []string{"jq", "waypipe"}, Ports: []int{3000, 4000}, Allow: []int{5432, 6379}, Git: true,
		Pins: map[string]string{"node@22": "22.1.0"}, Setup: []string{"npm i"}, SetupDone: "x", FileSum: "f",
		Memory: 1024, CPUs: 2, Idle: 30, Base: "b"}
	c, notes, err := src.settingsFor(CloneOptions{Name: "web-fix", Folder: "/p/fix"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "web-fix" || c.Folder != "/p/fix" || c.Base != "b" || c.Memory != 1024 || c.FileSum != "f" ||
		!slices.Equal(c.Packages, src.Packages) || c.Pins["node@22"] != "22.1.0" {
		t.Errorf("settings lost: %+v", c)
	}
	if c.Git || len(c.Allow) > 0 || len(c.Ports) > 0 || !c.setupPending() {
		t.Errorf("carried over: %+v", c)
	}
	text := strings.Join(notes, "\n")
	for _, want := range []string{"vmgen allow web-fix 5432 6379", "3000,4000", "vmgen set web-fix --git", "windows on your desktop"} {
		if !strings.Contains(text, want) {
			t.Errorf("notes do not say %q:\n%s", want, text)
		}
	}
	c.Pins["node@22"], c.Packages[0] = "1", "x"
	if src.Pins["node@22"] != "22.1.0" || src.Packages[0] != "jq" || len(src.Allow) != 2 {
		t.Error("the clone's settings share memory with the source's")
	}
	if c, _, _ := src.settingsFor(CloneOptions{Name: "a", Folder: "/a", Git: true}); !c.Git {
		t.Error("--git was not taken")
	}
}

func TestCloneRefuses(t *testing.T) {
	base, folder, other := t.TempDir(), t.TempDir(), t.TempDir()
	src := saved(t, base, &Env{Name: "web", Folder: folder})
	try := saved(t, base, &Env{Name: "trial", Folder: "/home/u/vmgen-try/trial", Try: true})
	for _, c := range []struct {
		src          *Env
		name, folder string
		want         string
	}{
		{try, "b", other, "try machine"},
		{src, "web", other, "already exists"},
		{src, "b", folder, "already has an environment: web"},
		{src, "../b", other, "small letters"},
		{src, "b", other + "/none", "no such folder"},
	} {
		_, _, err := Clone(base, c.src, CloneOptions{Name: c.name, Folder: c.folder}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s for %s: %v, want %q", c.name, c.folder, err, c.want)
		}
	}
	if len(List(base)) != 2 {
		t.Error("something was made")
	}
}

func TestRoomFor(t *testing.T) {
	if roomFor(5<<30, 6<<30) != nil || roomFor(5<<30, 6<<30-1) == nil {
		t.Error("1 GiB must stay free")
	}
}

func TestOldFolderLink(t *testing.T) {
	// one in the other: the old path may be a real folder of this computer, seen through the share
	for _, p := range [][2]string{{"/p", "/p"}, {"/p", "/p/.worktree/x"}, {"/p/.worktree/x", "/p"}} {
		if got := oldFolderLink(p[0], p[1]); got != "" {
			t.Errorf("%v: %s", p, got)
		}
	}
	old, now := filepath.Join(t.TempDir(), "my web"), "/p/web-fix"
	run := func() {
		t.Helper()
		if b, err := exec.Command("sh", "-c", "sudo() { \"$@\"; }; "+oldFolderLink(old, now)).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
	}
	run() // nothing there
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	run()
	run()
	if to, _ := os.Readlink(old); to != now {
		t.Errorf("leads to %q", to)
	}
}

func TestIdentityScript(t *testing.T) {
	s := identityScript("web", "me")
	if strings.Contains(s, `"`) || strings.Contains(s, identityDone) {
		t.Error("the script must hold no double quote (kernel command line) and not the text it prints")
	}
	if b, err := exec.Command("bash", "-n", "-c", s).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, b)
	}
	for _, l := range cacheLinks {
		if !strings.Contains(homeLinks, l+":") {
			t.Errorf("%s is not a link homeLinks makes", l)
		}
	}
}

func TestWorktreeOutside(t *testing.T) {
	d := t.TempDir()
	if WorktreeOutside(d) {
		t.Error("no .git")
	}
	for text, want := range map[string]bool{"gitdir: /repo/.git/worktrees/x\n": true, "gitdir: ../r/.git/worktrees/x": true,
		"gitdir: " + d + "/real": false, "other": false} {
		os.WriteFile(filepath.Join(d, ".git"), []byte(text), 0o600)
		if WorktreeOutside(d) != want {
			t.Errorf("%q: want %v", text, want)
		}
	}
}

// disks makes a base disk and a layer on it with written, discarded and untouched parts, and a snapshot.
func disks(t *testing.T) (dir, backing, disk string) {
	t.Helper()
	for _, p := range []string{"qemu-img", "qemu-io"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " is not here")
		}
	}
	dir = t.TempDir()
	backing, disk = filepath.Join(dir, "base.raw"), filepath.Join(dir, "disk.qcow2")
	for _, c := range [][]string{
		{"qemu-img", "create", "-q", "-f", "raw", backing, "16M"},
		{"qemu-io", "-f", "raw", "-c", "write -P 1 0 16M", backing},
		{"qemu-img", "create", "-q", "-f", "qcow2", "-F", "raw", "-b", backing, disk},
		{"qemu-io", "-f", "qcow2", "-c", "write -P 9 8M 1M", disk},
		{"qemu-img", "snapshot", "-c", "before", disk},
		{"qemu-io", "-f", "qcow2", "-c", "write -P 2 1M 1M", "-c", "write -z 4M 1M", "-c", "write -P 3 8M 4k", disk},
	} {
		if b, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, b)
		}
	}
	return dir, backing, disk
}

func checkCopy(t *testing.T, disk, to string) {
	t.Helper()
	if b, err := exec.Command("qemu-img", "compare", "-U", disk, to).CombinedOutput(); err != nil {
		t.Errorf("the copy differs: %v: %s", err, b)
	}
	info, err := exec.Command("qemu-img", "info", "-U", "--output=json", to).Output()
	if err != nil {
		t.Fatal(err)
	}
	if list, err := parseSnapshots(info); err != nil || len(list) > 0 {
		t.Errorf("snapshots %v, %v", list, err)
	}
	if !strings.Contains(string(info), "base.raw") {
		t.Errorf("no backing file: %s", info)
	}
	if st, _ := os.Stat(to); st.Size() > 6<<20 {
		t.Errorf("%d bytes: the base was copied too", st.Size())
	}
	if b, err := exec.Command("qemu-img", "check", "-U", to).CombinedOutput(); err != nil {
		t.Errorf("check: %v: %s", err, b)
	}
}

func TestCopyStopped(t *testing.T) {
	dir, backing, disk := disks(t)
	to := filepath.Join(dir, "copy.qcow2")
	if err := copyStopped(t.Context(), disk, backing, to); err != nil {
		t.Fatal(err)
	}
	checkCopy(t, disk, to)
}

// TestCopyRunning has a real QEMU with the disk open, but no machine in it that writes meanwhile.
func TestCopyRunning(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-x86_64"); err != nil {
		t.Skip("qemu is not here")
	}
	dir, backing, disk := disks(t)
	sock := filepath.Join(dir, "qmp.sock")
	q := exec.Command("qemu-system-x86_64", "-M", "none", "-nodefaults", "-display", "none",
		"-drive", "id=root,if=none,format=qcow2,file="+disk, "-qmp", "unix:"+sock+",server=on,wait=off")
	if err := q.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Process.Kill(); _ = q.Wait() }()
	if !waitFile(sock, 10*time.Second) {
		t.Fatal("no qmp socket")
	}
	to := filepath.Join(dir, "copy.qcow2")
	if err := copyStopped(t.Context(), disk, backing, to); err == nil {
		t.Error("qemu-img read a disk in use")
	}
	// twice: the first leaves nothing behind in QEMU
	for range 2 {
		os.Remove(to)
		if err := copyRunning(t.Context(), sock, backing, to); err != nil {
			t.Fatal(err)
		}
		checkCopy(t, disk, to)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	os.Remove(to)
	if err := copyRunning(ctx, sock, backing, to); err == nil {
		t.Error("a cancelled copy gave no error")
	}
	os.Remove(to)
	if err := copyRunning(t.Context(), sock, backing, to); err != nil {
		t.Errorf("after a cancelled one: %v", err)
	}
}
