package envs

// A clone is a second machine for another folder, with the first one's settings and disk contents. Only the
// machine's own layer is copied; the base disk under it stays shared. The copy boots once with a small command
// instead of systemd, which takes out what must not be the same in two machines, before it is ever reachable.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/sh"
)

// CloneOptions are what `vmgen clone` asks for.
type CloneOptions struct {
	Name   string
	Folder string
	Git    bool // your git settings and ssh agent, as in Options
	Repo   bool // the repository Folder is a worktree of, as in Options
	NoRepo bool
}

// settingsFor is the clone's settings: the source's, without what leads out of the machine by a choice made for
// the source alone. notes says what was left out, and what was kept that the user should know of.
func (e *Env) settingsFor(o CloneOptions) (c *Env, notes []string, err error) {
	b, err := json.Marshal(e)
	if err != nil {
		return nil, nil, err
	}
	c = &Env{}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, nil, err
	}
	c.Name, c.Folder, c.Git = o.Name, o.Folder, o.Git
	c.Created = time.Now().UTC().Truncate(time.Second)
	c.SetupDone = "" // it prepares the project folder, and this is another one
	c.Allow, c.Ports = nil, nil
	c.Keys = nil                // who may reach it from elsewhere is chosen for each machine (vmgen connect)
	c.Repo, c.Worktree = "", "" // another folder is another worktree
	if len(e.Allow) > 0 {
		notes = append(notes, fmt.Sprintf("it does not reach this computer's localhost ports that %s may (to allow them: vmgen allow %s %s)",
			e.Name, c.Name, joinPorts(e.Allow, " ")))
	}
	if len(e.Ports) > 0 {
		notes = append(notes, fmt.Sprintf("the fixed ports %s stay with %s; servers in %s are forwarded while they listen, on the next free "+
			"port when one is taken (vmgen ls)", joinPorts(e.Ports, ","), e.Name, c.Name))
	}
	if e.Git && !c.Git {
		notes = append(notes, fmt.Sprintf("your git settings and ssh agent are not in it (to add them: vmgen set %s --git)", c.Name))
	}
	var kept []string
	if c.GPU() {
		kept = append(kept, "this computer's graphics driver")
	}
	if c.GUI() {
		kept = append(kept, "windows on your desktop")
	}
	if c.Mic() {
		kept = append(kept, "your microphone")
	}
	if len(kept) > 0 {
		notes = append(notes, fmt.Sprintf("like %s, it can use %s", e.Name, strings.Join(kept, " and ")))
	}
	return c, notes, nil
}

func joinPorts(ports []int, sep string) string {
	return strings.Trim(strings.ReplaceAll(fmt.Sprint(ports), " ", sep), "[]")
}

// Clone makes a machine for another folder from src, and leaves it running. src may run meanwhile: its disk is
// copied as it is at one moment, like a snapshot. The clone has none of its snapshots.
func Clone(base string, src *Env, o CloneOptions, out io.Writer) (e *Env, notes []string, err error) {
	if src.Try {
		return nil, nil, fmt.Errorf("%s is a try machine: what is in it is not trusted, so it is not copied", src.Name)
	}
	if !ValidName(o.Name) {
		return nil, nil, fmt.Errorf("name %q: small letters, digits and -, starting with a letter, at most 31", o.Name)
	}
	if o.Folder, err = projectFolder(ProjectRoot(o.Folder)); err != nil {
		return nil, nil, err
	}
	// The new name first, then the source. No two clones can wait for each other: one that waits for a source
	// has found that its own name is not a machine, so nobody clones from that.
	unlock, err := lock(base, o.Name, out)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	if _, err := os.Stat((&Env{Name: o.Name}).dir(base)); err == nil {
		return nil, nil, fmt.Errorf("environment %q already exists (another name: -n NAME)", o.Name)
	}
	if err := folderFree(base, o.Folder); err != nil {
		return nil, nil, err
	}
	if err := CheckHost(); err != nil {
		return nil, nil, err
	}
	unlockSrc, err := src.lockEnv(base, out)
	if err != nil {
		return nil, nil, err
	}
	// until the clone is saved, so that the base disk under both cannot be removed as unused
	defer func() { unlockSrc() }()
	if e, notes, err = src.settingsFor(o); err != nil {
		return nil, nil, err
	}
	if err := e.check(); err != nil {
		return nil, nil, err
	}
	if o.Repo {
		if e.Repo, e.Worktree, err = FindRepo(e.Folder); err != nil {
			return nil, nil, err
		}
	}
	if !isFile(baseDisk(base, e.Base)) {
		return nil, nil, fmt.Errorf("the base disk %s of %s is missing", e.Base, src.Name)
	}
	src.adopt(base) // a machine vmgen lost track of still writes to its disk

	// Ctrl-C cleans up too
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	if err := os.MkdirAll(cacheDir(base, "clones"), 0o700); err != nil {
		return nil, nil, err
	}
	part := filepath.Join(cacheDir(base, "clones"), e.Name+".qcow2") // also replaces one a killed clone left
	defer os.Remove(part)
	fail := func(err error) (*Env, []string, error) {
		os.RemoveAll(e.dir(base))
		os.Remove(toolConfig(base, e.Name))
		if ctx.Err() != nil {
			err = errors.New("cancelled; nothing was made")
		}
		return nil, nil, err
	}
	if err := src.copyDisk(ctx, base, part, out); err != nil {
		return fail(err)
	}
	if err := newIdentity(ctx, base, part, src.Name, out); err != nil {
		return fail(err)
	}
	if e.Pins == nil {
		e.Pins = map[string]string{}
	}
	vars, err := installTools(base, e.Name, e.Tools, e.Pins, out)
	if err != nil {
		return fail(err)
	}
	if err := e.writeGuest(base, vars); err != nil {
		return fail(err)
	}
	if e.GPU() {
		if err := e.linkKernel(base, src); err != nil {
			return fail(err)
		}
	}
	if err := os.Rename(part, e.Disk(base)); err != nil {
		return fail(err)
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if err := e.saveNew(base, out); err != nil {
		return fail(err)
	}
	stopSignals()
	unlockSrc()
	unlockSrc = func() {}

	if err := start(base, e, out); err != nil {
		return e, notes, fmt.Errorf("the clone is made, but: %w", err)
	}
	if strings.HasPrefix(e.Repo, src.Folder+"/") {
		notes = append(notes, "files inside that name "+src.Folder+" still do: the repository's history is there")
	} else if cmd := oldFolderLink(src.Folder, e.Folder); cmd != "" {
		c := e.SSH(base, false, cmd)
		c.Stdin = nil
		if b, err := c.CombinedOutput(); err != nil {
			fmt.Fprintf(out, "note: %s does not lead to %s inside: %v: %s\n", src.Folder, e.Folder, err, b)
		}
	} else {
		notes = append(notes, "files inside that name "+src.Folder+" still do: one project folder is in the other, so vmgen left them")
	}
	if len(e.Services) > 0 {
		if err := e.startServices(base, out); err != nil {
			return e, notes, err
		}
	}
	return e, notes, nil
}

// copyDisk writes the machine's own disk layer to a new file on the same base disk. The caller holds its lock.
func (e *Env) copyDisk(ctx context.Context, base, to string, out io.Writer) error {
	var st syscall.Stat_t
	if err := syscall.Stat(e.Disk(base), &st); err != nil {
		return err
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(filepath.Dir(to), &fs); err != nil {
		return err
	}
	size := st.Blocks * 512
	if err := roomFor(size, int64(fs.Bavail)*fs.Bsize); err != nil {
		return err
	}
	os.Remove(to)
	fmt.Fprintf(out, "copying the disk of %s (at most %d MiB)\n", e.Name, size>>20)
	if e.PID(base) == 0 {
		return copyStopped(ctx, e.Disk(base), baseDisk(base, e.Base), to)
	}
	if s := e.Status(base); s != "running" {
		return fmt.Errorf("%s is not in a state to copy (%q); vmgen start %s, or stop it, then clone again", e.Name, s, e.Name)
	}
	// write out what the machine holds in memory first, so the copy has it
	c := e.SSH(base, false, "sync")
	c.Stdin = nil
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("sync inside %s: %v: %s", e.Name, err, b)
	}
	return copyRunning(ctx, e.qmpSock(), baseDisk(base, e.Base), to)
}

// roomFor says no when a copy would leave less free than a machine needs to go on writing.
func roomFor(size, free int64) error {
	if free < size+minFreeToResume {
		return fmt.Errorf("not enough free disk space: the copy takes up to %d MiB and 1024 MiB must stay free, but %d MiB is free",
			size>>20, free>>20)
	}
	return nil
}

// copyStopped copies the layer of a disk nothing writes to; qemu-img refuses one a machine has open. Snapshots
// are not in the copy. With -C the kernel copies, and btrfs and XFS then share the blocks instead.
func copyStopped(ctx context.Context, disk, backing, to string) error {
	b, err := exec.CommandContext(ctx, "qemu-img", "convert", "-C", "-f", "qcow2", "-O", "qcow2", "-F", "raw", "-B", backing, disk, to).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copying the disk: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return nil
}

// copyRunning lets the machine's own QEMU copy the layer, as it is when the copy begins: QEMU saves each block
// before the machine changes it. No other program may read a disk in use.
func copyRunning(ctx context.Context, sock, backing, to string) (err error) {
	if err := qemuImg("create", "-q", "-f", "qcow2", "-F", "raw", "-b", backing, to); err != nil {
		return err
	}
	id := fmt.Sprintf("vmgen-clone-%d", os.Getpid())
	if _, err := qmp(sock, "blockdev-add", map[string]any{"driver": "qcow2", "node-name": id,
		"file": map[string]string{"driver": "file", "filename": to}}); err != nil {
		return err
	}
	defer func() {
		// closes the file, which also writes out the last of it
		if _, derr := qmp(sock, "blockdev-del", map[string]string{"node-name": id}); err == nil {
			err = derr
		}
	}()
	if _, err := qmp(sock, "blockdev-backup", map[string]any{"job-id": id, "device": "root", "target": id,
		"sync": "top", "auto-dismiss": false}); err != nil {
		return err
	}
	cancelled := false
	for {
		if ctx.Err() != nil && !cancelled {
			cancelled = true
			_, _ = qmp(sock, "job-cancel", map[string]string{"id": id})
		}
		raw, err := qmp(sock, "query-jobs", nil)
		if err != nil {
			return fmt.Errorf("the machine stopped while its disk was copied: %w", err)
		}
		var jobs []struct{ ID, Status, Error string }
		if err := json.Unmarshal(raw, &jobs); err != nil {
			return err
		}
		found := false
		for _, j := range jobs {
			if j.ID != id {
				continue
			}
			found = true
			if j.Status != "concluded" {
				continue
			}
			if _, err := qmp(sock, "job-dismiss", map[string]string{"id": id}); err != nil {
				return err
			}
			if cancelled {
				return ctx.Err()
			}
			if j.Error != "" {
				return fmt.Errorf("copying the disk: %s", j.Error)
			}
			return nil
		}
		if !found {
			return fmt.Errorf("copying the disk: QEMU lost the job")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// cacheLinks are the links homeLinks makes at a login, with the folders they lead to. The clone's download layer
// starts empty, so a link copied from the source could lead nowhere; without it, a login makes both again.
var cacheLinks = []string{".cargo/registry", ".cargo/git", ".local/share/pnpm/store", ".cache/solana"}

// identityDone is what identityScript prints; the script spells it another way, as the kernel may print the script.
const identityDone = "VMGEN-CLONE-42"

// identityScript takes out the ssh host key (vmgen-boot makes one when there is none), the machine id (systemd
// does), the saved random seed and the old host name. It goes on the kernel's command line in double quotes, so
// it has none itself. old and user are validated names.
func identityScript(old, user string) string {
	s := "mount -t proc proc /proc && rm -f /etc/ssh/ssh_host_* /var/lib/systemd/random-seed"
	for _, l := range cacheLinks {
		s += " /home/" + user + "/" + l // rm without -r leaves a real folder alone
	}
	// with the device named, mount does not look for it in fstab, where it is a PARTUUID only udev could find
	// rm fails for such a folder, so what matters is checked instead
	return s + "; : > /etc/machine-id && sed -i /^127.0.1.1.*[[:space:]]" + old + "$/d /etc/hosts && " +
		"[ ! -e /etc/ssh/ssh_host_ed25519_key ] && [ ! -s /etc/machine-id ] && sync && echo VMGEN-CLONE-$((40+2)); " +
		"mount -o remount,ro /dev/vda1 /; echo b > /proc/sysrq-trigger"
}

// newIdentity runs identityScript in the copied disk, with no network and no shared folder.
func newIdentity(ctx context.Context, base, disk, old string, out io.Writer) error {
	u, err := currentUser()
	if err != nil {
		return err
	}
	kp, err := Kernel(base, out)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args := append(machineArgs(kp, 512, 1, `console=ttyS0 root=/dev/vda1 rw quiet loglevel=3 init=/bin/bash reboot=t panic=-1 -- -c "`+
		identityScript(old, u.Name)+`"`),
		"-chardev", "stdio,id=con,signal=off", "-serial", "chardev:con",
		"-drive", "id=root,if=none,format=qcow2,discard=unmap,file="+qemuPath(disk), "-device", "virtio-blk-pci,drive=root")
	b, err := exec.CommandContext(ctx, "qemu-system-x86_64", args...).CombinedOutput()
	if err != nil || !strings.Contains(string(b), identityDone) {
		// quoted: it comes from inside a machine
		return fmt.Errorf("giving the copy its own ssh key and machine id failed: %v: %q", err, b[max(0, len(b)-400):])
	}
	return nil
}

// linkKernel gives a GPU machine the source's copy of the Debian kernel, which is on its disk too. The files are
// never written to, only replaced, so a second name for them is enough.
func (e *Env) linkKernel(base string, src *Env) error {
	if _, _, ok := src.gpuKernel(base); !ok {
		return fmt.Errorf("%s has no kernel copy for its GPU yet; start it once, then clone it", src.Name)
	}
	if err := os.MkdirAll(e.bootDir(base), 0o700); err != nil {
		return err
	}
	for _, f := range []string{"vmlinuz", "initrd", "version"} {
		err := os.Link(filepath.Join(src.bootDir(base), f), filepath.Join(e.bootDir(base), f))
		if err != nil && !(f == "version" && os.IsNotExist(err)) {
			return err
		}
	}
	return nil
}

// oldFolderLink makes the source's project path lead to the clone's project, for settings inside that name it.
// The path is only an empty folder on the clone's disk. It is "" when one folder is in the other: there the old
// path could be a real folder of this computer, seen through the share.
func oldFolderLink(old, now string) string {
	if old == now || strings.HasPrefix(old, now+"/") || strings.HasPrefix(now, old+"/") {
		return ""
	}
	o, n := sh.Quote(old), sh.Quote(now)
	return "[ -L " + o + " ] || [ ! -e " + o + " ] || { sudo rmdir " + o + " && sudo ln -s " + n + " " + o + "; }"
}
