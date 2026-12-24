package envs

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These use real inotify and, where perl is installed, the machine's script, both on one ordinary folder of this
// computer. They do not prove that a kernel behind virtiofs tells its watchers: `vmgen doctor` does.

// feed runs a tree and returns what it sends.
type feed struct {
	t    *testing.T
	tree *editTree
	recs chan string
}

func startFeed(t *testing.T, dir string, max int, note func(string)) *feed {
	t.Helper()
	tree, err := newEditTree(dir, max, note)
	if err != nil {
		t.Skip("inotify:", err)
	}
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() { _ = tree.follow(w); w.Close(); close(done) }()
	f := &feed{t, tree, make(chan string, 1000)}
	go func() {
		b, buf := "", make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			for b += string(buf[:n]); ; {
				rec, rest, ok := strings.Cut(b, "\x00")
				if !ok {
					break
				}
				f.recs <- rec
				b = rest
			}
			if err != nil {
				close(f.recs)
				return
			}
		}
	}()
	t.Cleanup(func() { tree.in.Close(); <-done; tree.root.Close() })
	return f
}

// take collects records, times cut out ("c src/a") and each once, until enough says so or, when it is nil,
// nothing came for a while.
func (f *feed) take(enough func([]string) bool) []string {
	var out []string
	wait := 200 * time.Millisecond
	if enough != nil {
		wait = 5 * time.Second // a busy computer
	}
	for {
		select {
		case r := <-f.recs:
			_, p, _ := strings.Cut(r, " ")
			out = append(out, r[:1]+" "+p)
			slices.Sort(out)
			out = slices.Compact(out)
			if enough != nil && enough(out) {
				wait, enough = 200*time.Millisecond, nil // and what should not come
			}
		case <-time.After(wait):
			return out
		}
	}
}

func (f *feed) want(what string, want ...string) {
	f.t.Helper()
	slices.Sort(want)
	var enough func([]string) bool
	if len(want) > 0 {
		enough = func(got []string) bool { return slices.Equal(got, want) }
	}
	if got := f.take(enough); !slices.Equal(got, want) {
		f.t.Errorf("%s: sent %q, want %q", what, got, want)
	}
}

func put(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEditsSent(t *testing.T) {
	out := t.TempDir()
	put(t, out+"/secret/x", "1")
	d := t.TempDir()
	put(t, d+"/src/a.js", "1")
	put(t, d+"/node_modules/x/i.js", "1")
	put(t, d+"/.git/HEAD", "1")
	if err := os.Symlink(out+"/secret", d+"/link"); err != nil {
		t.Fatal(err)
	}
	f := startFeed(t, d, 100, func(s string) { t.Error(s) })
	f.want("folders", "w .", "w src")

	put(t, d+"/src/a.js", "2")
	f.want("write", "c src/a.js")
	put(t, out+"/new", "3")
	_ = os.Rename(out+"/new", d+"/src/a.js")
	f.want("replace, as editors save", "c src/a.js")
	odd := "src/a \"b\"\n$(c)'"
	put(t, filepath.Join(d, odd), "1")
	f.want("odd name", "c "+odd)
	_ = os.Remove(filepath.Join(d, odd))
	f.want("delete", "x "+odd)
	put(t, d+"/new/sub/f", "1")
	f.want("new folders", "c new", "w new", "c new/sub", "w new/sub", "c new/sub/f")
	put(t, d+"/new/sub/f", "2")
	f.want("a file in them", "c new/sub/f")
	_ = os.Rename(d+"/new", d+"/moved")
	f.want("folder moved", "x new", "c moved", "w moved", "c moved/sub", "w moved/sub", "c moved/sub/f")
	put(t, d+"/moved/sub/f", "3")
	f.want("a file in it", "c moved/sub/f")
	_ = os.RemoveAll(d + "/moved")
	f.want("folder deleted", "x moved", "x moved/sub", "x moved/sub/f")

	put(t, d+"/node_modules/x/i.js", "2")
	put(t, d+"/node_modules/y/i.js", "2")
	put(t, d+"/.git/HEAD", "2")
	put(t, d+"/target/debug/x", "2")
	put(t, out+"/secret/x", "2")
	f.want("skipped folders and links to outside")
}

func TestEditsOwnSignalIsNotAnEdit(t *testing.T) {
	d := t.TempDir()
	put(t, d+"/a", "1")
	f := startFeed(t, d, 100, func(s string) { t.Error(s) })
	f.take(nil)
	put(t, d+"/a", "2")
	f.want("write", "c a")
	for range 3 { // what the machine does with it
		_ = os.Lchown(d+"/a", os.Getuid(), -1)
		_ = os.Lchown(d, os.Getuid(), -1)
	}
	f.want("our own signal")
	now := time.Now()
	_ = os.Chtimes(d+"/a", now, now)
	f.want("touch", "c a")
	old := now.Add(-time.Hour)
	_ = os.Chtimes(d+"/a", old, old)
	f.want("an old time")
}

func TestEditsBurstIsComplete(t *testing.T) {
	d := t.TempDir()
	f := startFeed(t, d, 100, func(s string) { t.Error(s) })
	f.take(nil)
	for i := range 300 {
		for range 3 {
			put(t, d+"/f"+strconv.Itoa(i), "x")
		}
	}
	if got := f.take(func(got []string) bool { return len(got) == 300 }); len(got) != 300 {
		t.Fatalf("heard of %d files", len(got))
	}
}

// One send has each path once, and nothing about a file that was made and is gone again.
func TestEditsAreMerged(t *testing.T) {
	d := t.TempDir()
	tree, err := newEditTree(d, 100, func(s string) { t.Error(s) })
	if err != nil {
		t.Skip(err)
	}
	defer tree.root.Close()
	defer tree.in.Close()
	tree.out.Reset()
	wd := tree.watches["."]
	put(t, d+"/a", "1")
	for range 5 {
		tree.event(wd, syscall.IN_MODIFY, "a")
	}
	tree.event(wd, syscall.IN_CREATE, "4913")
	tree.event(wd, syscall.IN_DELETE, "4913")
	tree.flush()
	if got := tree.out.String(); strings.Count(got, "\x00") != 1 || !strings.HasSuffix(got, " a\x00") {
		t.Fatalf("sent %q", got)
	}
}

func TestEditsFolderLimit(t *testing.T) {
	d := t.TempDir()
	for i := range 9 {
		put(t, fmt.Sprintf("%s/d%d/deep/f", d, i), "1")
	}
	var notes []string
	tree, err := newEditTree(d, 5, func(s string) { notes = append(notes, s) })
	if err != nil {
		t.Skip(err)
	}
	defer tree.root.Close()
	defer tree.in.Close()
	tree.add("d8", time.Time{})
	if len(tree.dirs) != 5 || len(notes) != 1 || !strings.Contains(notes[0], "only 5 folders") || strings.Contains(notes[0], "\n") {
		t.Fatalf("%d folders, notes %q", len(tree.dirs), notes)
	}
}

func TestEditsLostEventsAreFoundAgain(t *testing.T) {
	d := t.TempDir()
	put(t, d+"/old", "1")
	hour := time.Now().Add(-time.Hour)
	_ = os.Chtimes(d+"/old", hour, hour)
	tree, err := newEditTree(d, 100, func(s string) { t.Error(s) })
	if err != nil {
		t.Skip(err)
	}
	defer tree.root.Close()
	defer tree.in.Close()
	put(t, d+"/sub/f", "1")
	tree.event(-1, 0x4000, "") // IN_Q_OVERFLOW
	if !tree.pending["sub/f"] && len(tree.pending) != 2 {
		t.Fatalf("pending %v", tree.pending)
	}
	if _, ok := tree.pending["old"]; ok || tree.watches["sub"] == 0 {
		t.Fatalf("pending %v, watches %v", tree.pending, tree.watches)
	}
}

// The machine's script, on this computer: which paths it wakes watchers for.
func TestEditsScript(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl here")
	}
	d := t.TempDir()
	put(t, d+"/a\n'b", "1")
	put(t, d+"/gone", "1")
	put(t, d+"/run.sh", "1")
	put(t, d+"/m/marker", "1") // the script does not watch m, so it never takes this for its own
	_ = os.Chmod(d+"/run.sh", 0o755)
	out := t.TempDir() + "/outside"
	put(t, out, "1")
	_ = os.Symlink(out, d+"/link")
	script := filepath.Join(t.TempDir(), "edits.pl")
	put(t, script, editsScript)
	c := exec.Command("perl", script, d, strings.Join(editSkip, "/"))
	in, _ := c.StdinPipe()
	errs := &strings.Builder{}
	c.Stderr = errs
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := c.Wait(); err != nil || errs.Len() > 0 {
			t.Errorf("script: %v %s", err, errs)
		}
	}()
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	const signal = syscall.IN_MODIFY | syscall.IN_ATTRIB
	for _, p := range []string{d, d + "/m"} {
		if _, err := syscall.InotifyAddWatch(fd, p, signal); err != nil {
			t.Fatal(err)
		}
	}
	drain := func() (names []string) {
		buf := make([]byte, 64<<10)
		n, _ := syscall.Read(fd, buf)
		for b := buf[:max(n, 0)]; len(b) >= 16; {
			l := int(binary.NativeEndian.Uint32(b[12:]))
			names = append(names, strings.TrimRight(string(b[16:16+l]), "\x00"))
			b = b[16+l:]
		}
		return names
	}
	// marked returns the signals up to the one for a file the script is told of last: it works in order
	marked := func() (names []string) {
		t.Helper()
		st, _ := os.Lstat(d + "/m/marker")
		fmt.Fprintf(in, "c%d m/marker\x00", st.ModTime().UnixNano())
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if names = append(names, drain()...); slices.Contains(names, "marker") {
				return names
			}
		}
		t.Fatalf("the script does not answer: %s", errs)
		return nil
	}
	fmt.Fprintf(in, "w0 .\x00")
	marked()
	// send says what happened to p and reports whether watchers of name in the folder ("" is itself) got a signal
	send := func(op, p, name string) bool {
		t.Helper()
		var m int64
		before, err := os.Lstat(filepath.Join(d, p))
		if err == nil {
			m = before.ModTime().UnixNano()
		}
		drain()
		fmt.Fprintf(in, "%s%d %s\x00", op, m, p)
		names := marked()
		if after, aerr := os.Lstat(filepath.Join(d, p)); err == nil && (aerr != nil || after.Size() != before.Size() ||
			!after.ModTime().Equal(before.ModTime()) || after.Mode() != before.Mode()) {
			t.Errorf("%q itself changed: %v -> %v", p, before, after)
		}
		return slices.Contains(names, name)
	}
	if !send("c", "a\n'b", "a\n'b") {
		t.Error("no signal for a changed file")
	}
	if !send("c", "run.sh", "run.sh") {
		t.Error("no signal for a program")
	}
	ctime := func() syscall.Timespec {
		st := syscall.Stat_t{}
		_ = syscall.Stat(out, &st)
		return st.Ctim
	}
	before := ctime()
	if !send("c", "link", "link") || ctime() != before {
		t.Error("a link: want a signal for the link, not for what it points at")
	}
	// told again with nothing new: our own signal must not have made the file "known", or the edit after it is lost
	if !send("c", "a\n'b", "a\n'b") {
		t.Error("our own signal was taken for a change made inside")
	}
	// the script sees this write as one made inside, as here both are one kernel
	put(t, d+"/a\n'b", "2")
	marked() // so the script has read its own events by now
	if send("c", "a\n'b", "a\n'b") {
		t.Error("a change made inside came back")
	}
	_ = os.Remove(d + "/gone")
	marked() // so the script has read its own events by now
	if send("x", "gone", "") {
		t.Error("a file deleted inside came back")
	}
	if !send("x", "never-seen", "") {
		t.Error("no signal for the folder of a deleted file")
	}
}
