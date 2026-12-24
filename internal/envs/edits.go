package envs

// Edits made on this computer reach file watchers inside (vite, cargo watch, tsc -w, nodemon). virtiofs shows the
// machine the new content but its kernel sends no inotify event for a change it did not make itself. So the
// helper watches the project folder here and sends what changed over its connection, and a small script inside
// (editsScript) does something to that file that changes nothing but that its kernel reports to watchers.
//
// It cannot loop: for a file that is a write of no bytes, which nothing here notices. For folders, links and
// programs it is setting the owner they have. That shows up here as a change of attributes, which counts only
// for a file whose modification time is new (touch), and is not sent twice for the same time.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/sh"
)

const (
	maxEditDirs  = 8192  // folders watched here, about 1 KiB of kernel memory each
	maxEditPaths = 20000 // paths sent at once; more are left out, with a note

	editQuiet = 20 * time.Millisecond  // a change is sent when nothing else changed for this long,
	editMax   = 200 * time.Millisecond // or this long after the first one
	touchedIn = 2 * time.Second        // how new a modification time must be to count as touched
)

// editSkip are folders nobody edits by hand: they are large, and written by tools.
var editSkip = []string{".git", ".hg", ".svn", ".jj", "node_modules", "target", ".venv", "venv", "__pycache__",
	".next", ".nuxt", ".svelte-kit", ".turbo", ".cache", ".gradle", ".zig-cache", "zig-cache", "zig-out", ".direnv"}

func editSkipped(name string) bool {
	for _, s := range editSkip {
		if s == name {
			return true
		}
	}
	return false
}

const (
	editMask = syscall.IN_MODIFY | syscall.IN_ATTRIB | syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_MOVED_FROM |
		syscall.IN_MOVED_TO | syscall.IN_ONLYDIR | 0x04000000 // IN_EXCL_UNLINK
	otherEvents = syscall.IN_IGNORED | syscall.IN_Q_OVERFLOW | syscall.IN_ISDIR
)

// editTree watches one project folder and collects what the machine must be told. The machine can write in the
// folder too, so it is only read through os.Root: a link put there cannot lead to other folders.
type editTree struct {
	root *os.Root
	fd   int      // inotify
	in   *os.File // the same, for reading with a deadline
	max  int
	note func(string)

	dirs    map[int32]string // watch -> folder, "." is the project
	watches map[string]int32
	full    bool

	pending map[string]bool // changed paths; true: made since the last send
	order   []string
	sent    map[string]int64 // files sent lately and the modification time sent
	flushed time.Time
	out     bytes.Buffer // records for the machine
}

func newEditTree(folder string, max int, note func(string)) (*editTree, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("inotify: %w (fs.inotify.max_user_instances)", err)
	}
	t := &editTree{root: root, fd: fd, in: os.NewFile(uintptr(fd), "inotify"), max: max, note: note,
		dirs: map[int32]string{}, watches: map[string]int32{}, pending: map[string]bool{}, sent: map[string]int64{},
		flushed: time.Now()}
	t.add(".", time.Time{})
	return t, nil
}

// record is one message: what happened, the modification time in nanoseconds, the path. NUL ends it, the one
// byte a path cannot have.
func (t *editTree) record(op byte, mtime int64, p string) {
	t.out.WriteByte(op)
	t.out.WriteString(strconv.FormatInt(mtime, 10))
	t.out.WriteByte(' ')
	t.out.WriteString(p)
	t.out.WriteByte(0)
}

func (t *editTree) limit(why string) {
	if !t.full {
		t.full = true
		t.note(fmt.Sprintf("edits made here reach file watchers inside for only %d folders of the project (%s)", len(t.dirs), why))
	}
}

// add watches a folder and those below it, the upper ones first. What changed in them after since is pending
// (zero: nothing).
func (t *editTree) add(dir string, since time.Time) {
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		d := queue[0]
		if len(t.dirs) >= t.max {
			t.limit(fmt.Sprintf("vmgen watches at most %d", t.max))
			return
		}
		f, err := t.root.OpenFile(d, syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			continue // gone again, or not readable
		}
		// the open folder itself, whatever its path leads to by now
		wd, err := syscall.InotifyAddWatch(t.fd, fmt.Sprintf("/proc/self/fd/%d", f.Fd()), editMask)
		if err != nil {
			f.Close()
			if errors.Is(err, syscall.ENOSPC) {
				t.limit("this computer's limit fs.inotify.max_user_watches is reached")
				return
			}
			continue
		}
		if old, ok := t.dirs[int32(wd)]; ok && old != d {
			delete(t.watches, old)
		}
		if _, known := t.watches[d]; !known {
			t.record('w', 0, d)
		}
		t.dirs[int32(wd)], t.watches[d] = d, int32(wd)
		entries, _ := f.ReadDir(-1)
		f.Close()
		for _, e := range entries {
			p := path.Join(d, e.Name())
			if e.IsDir() && editSkipped(e.Name()) {
				continue
			}
			if !since.IsZero() {
				if st, err := e.Info(); err == nil && !st.ModTime().Before(since) {
					t.changed(p, false)
				}
			}
			if e.IsDir() {
				queue = append(queue, p)
			}
		}
	}
}

// drop forgets a folder that moved away, with those below it.
func (t *editTree) drop(dir string) {
	for d, wd := range t.watches {
		if d == dir || strings.HasPrefix(d, dir+"/") {
			_, _ = syscall.InotifyRmWatch(t.fd, uint32(wd))
			delete(t.watches, d)
			delete(t.dirs, wd)
		}
	}
}

func (t *editTree) changed(p string, made bool) {
	if _, ok := t.pending[p]; ok {
		return
	}
	if len(t.pending) >= maxEditPaths {
		if len(t.pending) == maxEditPaths {
			t.note(fmt.Sprintf("more than %d files changed at once: watchers inside do not hear of all of them", maxEditPaths))
			t.pending[p] = made // so the note comes once
			t.order = append(t.order, p)
		}
		return
	}
	t.pending[p] = made
	t.order = append(t.order, p)
}

// events takes what inotify delivered.
func (t *editTree) events(b []byte) {
	for len(b) >= syscall.SizeofInotifyEvent {
		wd := int32(binary.NativeEndian.Uint32(b))
		mask := binary.NativeEndian.Uint32(b[4:])
		n := int(binary.NativeEndian.Uint32(b[12:]))
		if len(b) < syscall.SizeofInotifyEvent+n {
			return
		}
		name := string(bytes.TrimRight(b[syscall.SizeofInotifyEvent:syscall.SizeofInotifyEvent+n], "\x00"))
		b = b[syscall.SizeofInotifyEvent+n:]
		t.event(wd, mask, name)
	}
}

func (t *editTree) event(wd int32, mask uint32, name string) {
	if mask&syscall.IN_Q_OVERFLOW != 0 {
		// events were lost: look at everything that changed since the last send
		t.add(".", t.flushed.Add(-time.Second))
		return
	}
	dir, ok := t.dirs[wd]
	if !ok {
		return
	}
	if mask&syscall.IN_IGNORED != 0 { // the folder is gone
		delete(t.dirs, wd)
		if t.watches[dir] == wd {
			delete(t.watches, dir)
		}
		return
	}
	if name == "" {
		return
	}
	p := path.Join(dir, name)
	if mask&syscall.IN_ISDIR != 0 {
		if editSkipped(name) || mask&^uint32(otherEvents) == syscall.IN_ATTRIB {
			return
		}
		if mask&syscall.IN_MOVED_FROM != 0 {
			t.drop(p)
		}
		t.changed(p, mask&syscall.IN_CREATE != 0)
		if mask&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0 {
			t.add(p, time.Unix(-1<<33, 0)) // everything in it is new
		}
		return
	}
	if mask&^uint32(otherEvents) == syscall.IN_ATTRIB {
		// "touch" is a common way to start a build. Our own signal comes back here too, with the time just sent.
		st, err := t.root.Lstat(p)
		if err != nil || t.sent[p] == st.ModTime().UnixNano() {
			return
		}
		if age := time.Since(st.ModTime()); age > touchedIn || age < -touchedIn {
			return
		}
	}
	t.changed(p, mask&syscall.IN_CREATE != 0)
}

// flush turns the pending paths into records.
func (t *editTree) flush() {
	for _, p := range t.order {
		made := t.pending[p]
		st, err := t.root.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !made { // made and gone again: an editor's temporary file
				t.record('x', 0, p)
			}
		case err != nil:
		case st.IsDir():
			t.record('c', 0, p)
		default:
			m := st.ModTime().UnixNano()
			t.sent[p] = m
			t.record('c', m, p)
		}
	}
	t.pending, t.order, t.flushed = map[string]bool{}, nil, time.Now()
	for p, m := range t.sent {
		if time.Since(time.Unix(0, m)) > 2*touchedIn {
			delete(t.sent, p)
		}
	}
}

// follow sends changes to w until the tree is closed or w fails.
func (t *editTree) follow(w io.Writer) error {
	buf := make([]byte, 64<<10)
	var first, last time.Time
	for {
		if t.out.Len() > 0 {
			if _, err := t.out.WriteTo(w); err != nil {
				return err
			}
		}
		var until time.Time // none: sleep until something changes
		if len(t.pending) > 0 {
			if until = last.Add(editQuiet); first.Add(editMax).Before(until) {
				until = first.Add(editMax)
			}
		}
		if err := t.in.SetReadDeadline(until); err != nil {
			return err
		}
		n, err := t.in.Read(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.flush()
			continue
		}
		if err != nil {
			return err
		}
		if last = time.Now(); len(t.pending) == 0 {
			first = last
		}
		t.events(buf[:n])
	}
}

func (e *Env) editsNote() string { return filepath.Join(e.runDir(), "edits.note") }

// editFeed is one helper connection's share of this: the tree, and the script inside that it talks to.
type editFeed struct {
	e       *Env
	control string // the ssh control socket
	reading chan *editTree
	tree    *editTree
	cancel  context.CancelFunc
	done    chan struct{}
}

// watchEdits reads the project folder while the helper connects. A try machine has no folder of yours.
func (e *Env) watchEdits(control string) *editFeed {
	f := &editFeed{e: e, control: control}
	if e.Try {
		return f
	}
	f.reading = make(chan *editTree, 1)
	_ = os.Remove(e.editsNote())
	go func() {
		note := func(s string) {
			fmt.Println(time.Now().Format(time.TimeOnly), s)
			_ = writeAtomic(e.editsNote(), []byte("note: "+s+"\n"))
		}
		t, err := newEditTree(e.Folder, maxEditDirs, note)
		if err != nil {
			note("edits made here do not reach file watchers inside: " + err.Error())
		}
		f.reading <- t
	}()
	return f
}

// connected is called whenever the machine has answered; the first time the folder is read too, it starts sending.
func (f *editFeed) connected() {
	if f.reading == nil {
		return
	}
	select {
	case f.tree = <-f.reading:
	case <-time.After(300 * time.Millisecond): // a large folder; next time
		return
	}
	f.reading = nil
	if f.tree == nil {
		return
	}
	var ctx context.Context
	ctx, f.cancel = context.WithCancel(context.Background())
	f.done = make(chan struct{})
	go func() {
		defer close(f.done)
		if err := f.send(ctx); ctx.Err() == nil {
			fmt.Println(time.Now().Format(time.TimeOnly), "edits made here no longer reach watchers inside:", err)
		}
	}()
}

// send runs the machine's end over the helper's connection until one of them ends.
func (f *editFeed) send(ctx context.Context) error {
	remote := "exec perl /mnt/vmgen/edits.pl " + sh.Quote(f.e.Folder) + " " + sh.Quote(strings.Join(editSkip, "/"))
	c := exec.CommandContext(ctx, "ssh", "-F", "none", "-o", "ControlPath="+f.control, "127.0.0.1", "--", remote)
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	err = f.tree.follow(in)
	f.tree.in.Close() // or changes nobody reads would pile up in the kernel
	_ = c.Process.Kill()
	_ = c.Wait()
	return err
}

func (f *editFeed) stop() {
	if f.reading != nil {
		f.tree = <-f.reading
	}
	if f.tree == nil {
		return
	}
	if f.cancel != nil {
		f.cancel() // ends follow while it writes; closing ends it while it waits for a change
	}
	f.tree.in.Close()
	if f.done != nil {
		<-f.done
	}
	f.tree.root.Close()
}
