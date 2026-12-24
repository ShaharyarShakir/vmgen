package envs

// Copying between this computer and a machine is a tar stream over ssh. What a machine sends is hostile: a try
// machine runs a stranger's code. So nothing on this computer unpacks it but takeCopy, which decides itself what is
// written: the machine never names what was asked for, only what is inside a folder that was asked for, and that
// folder is always a new one.

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/sh"
)

// Copied says what a copy did.
type Copied struct {
	Files int
	Bytes int64
	Left  []string // the first few names that were not copied, and why
	More  int      // how many more there were
	Unset int      // files and folders whose mode or time could not be set
}

func (c *Copied) leave(name, why string) {
	if len(c.Left) < 8 {
		c.Left = append(c.Left, name+" ("+why+")")
	} else {
		c.More++
	}
}

// MachinePath makes a path given for a machine absolute: relative ones start in the project folder, "~/" is your
// home inside.
func (e *Env) MachinePath(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", errors.New("a path cannot hold a zero byte")
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		u, err := currentUser()
		if err != nil {
			return "", err
		}
		p = "/home/" + u.Name + p[1:]
	}
	if !path.IsAbs(p) {
		p = path.Join(e.Folder, p)
	}
	return path.Clean(p), nil
}

// Exit codes of copyOutScript, which tar and ssh do not use.
const (
	exitMissing = 44
	exitSpecial = 45
)

// copyOutScript runs inside and writes src as a tar stream: a folder as "./" and what is in it, a file as one entry.
// A link given by name is followed, links in a folder are not. Files with two names are sent twice.
func copyOutScript(src string) string {
	return "p=" + sh.Quote(src) + "\n" +
		`if [ -d "$p" ]; then exec tar -c --format=posix --hard-dereference -C "$p" .` + "\n" +
		`elif [ -f "$p" ]; then exec tar -c -h --format=posix --hard-dereference -C ` + sh.Quote(path.Dir(src)) +
		" " + sh.Quote("./"+path.Base(src)) + "\n" +
		fmt.Sprintf(`elif [ -e "$p" ]; then exit %d; else exit %d; fi`, exitSpecial, exitMissing)
}

// partialError is a folder that came, but not all of it.
type partialError struct{ msg string }

func (p *partialError) Error() string { return p.msg }

// CopyOut copies src, an absolute path in a running machine, to name in the folder dir of this computer. Only force
// replaces a file there; nothing replaces or adds to a folder. A copy that fails leaves nothing behind, except that
// a folder of which the machine could not read everything stays, with an error that says so.
func CopyOut(ctx context.Context, base string, e *Env, src, dir, name string, force bool) (Copied, error) {
	return copyOut(ctx, e.SSH(base, false, copyOutScript(src)), e.Name+":"+src, dir, name, force)
}

func copyOut(ctx context.Context, c *exec.Cmd, what, dir, name string, force bool) (Copied, error) {
	said := &tail{}
	c.Stdin, c.Stderr = nil, said
	c.WaitDelay = 5 * time.Second
	out, err := c.StdoutPipe()
	if err != nil {
		return Copied{}, err
	}
	if err := c.Start(); err != nil {
		return Copied{}, err
	}
	defer context.AfterFunc(ctx, func() { _ = c.Process.Kill() })()
	ended := false
	end := func() error {
		ended = true
		// tar fills its last block; more than that is not tar
		if n, _ := io.CopyN(io.Discard, out, 1<<20); n == 1<<20 {
			_ = c.Process.Kill()
			_ = c.Wait()
			return fmt.Errorf("%s: the machine sent more than the copy", what)
		}
		err := c.Wait()
		var x *exec.ExitError
		if err == nil || !errors.As(err, &x) {
			return err
		}
		switch x.ExitCode() {
		case exitMissing:
			return fmt.Errorf("no such file or folder: %s", what)
		case exitSpecial:
			return fmt.Errorf("%s is not a file or a folder", what)
		case 1, 2:
			return &partialError{fmt.Sprintf("not all of %s could be read: %s", what, said)}
		}
		return fmt.Errorf("copying %s: %v: %s", what, err, said)
	}
	got, err := takeCopy(out, dir, name, force, func() (int64, error) { return freeSpace(dir) }, end)
	if !ended {
		// do not read on: a hostile machine could send for ever
		_ = c.Process.Kill()
		_ = c.Wait()
		if err != nil {
			err = fmt.Errorf("copying %s: %w", what, err)
			if s := said.String(); s != "" {
				err = fmt.Errorf("%w (it said: %s)", err, s)
			}
		}
	}
	if ctx.Err() != nil {
		return got, ctx.Err()
	}
	return got, err
}

func freeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * st.Bsize, nil
}

// maxNames bounds the memory a stream's names can take here (more than a million ordinary files).
const maxNames = 256 << 20

// taking is one copy out of a machine while it runs.
type taking struct {
	Copied
	t         *tar.Reader
	free      func() (int64, error)
	unchecked int64 // written since the free space was last looked at
}

// takeCopy reads one file or folder from a machine's tar stream and writes it as name in dir. end is called when the
// stream has ended and before the copy counts as done; it returns how the sender ended.
func takeCopy(r io.Reader, dir, name string, force bool, free func() (int64, error), end func() error) (Copied, error) {
	k := &taking{t: tar.NewReader(r), free: free}
	if name != filepath.Base(name) || !filepath.IsLocal(name) || name == "." {
		return k.Copied, fmt.Errorf("not a file name: %q", name)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return k.Copied, err
	}
	defer root.Close()
	h, err := k.t.Next()
	if err == io.EOF {
		if err := end(); err != nil {
			return k.Copied, err
		}
		return k.Copied, errors.New("the machine sent nothing")
	}
	if err != nil {
		return k.Copied, err
	}
	switch {
	case h.Typeflag == tar.TypeDir && path.Clean(h.Name) == ".":
		err = k.folder(root, name, h, end)
	case h.Typeflag == tar.TypeReg:
		err = k.file(root, name, h, force, end)
	default:
		err = errors.New("the machine sent neither a file nor a folder")
	}
	return k.Copied, err
}

func (k *taking) file(root *os.Root, name string, h *tar.Header, force bool, end func() error) error {
	target := name
	if st, err := root.Lstat(name); err == nil {
		if st.IsDir() || !force {
			return fmt.Errorf("%s exists in %s", name, root.Name())
		}
		// the old one stays until the new one is complete; a link is replaced, not written through
		target = ".vmgen-cp-" + rand.Text()
	}
	if err := k.write(root, target, h); err != nil {
		return err
	}
	err := func() error {
		if _, err := k.t.Next(); err == nil {
			return errors.New("the machine sent more than the one file asked for")
		} else if err != io.EOF {
			return err
		}
		if err := end(); err != nil {
			return err
		}
		if target != name {
			return root.Rename(target, name)
		}
		return nil
	}()
	if err != nil {
		_ = root.Remove(target)
		k.Copied = Copied{}
	}
	return err
}

// write makes a new file from the stream; it never opens one that is there.
func (k *taking) write(root *os.Root, name string, h *tar.Header) (err error) {
	if free, err := k.free(); err == nil && h.Size > free-minFreeToResume {
		return errNoRoom
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = root.Remove(name)
			return
		}
		k.times(root, name, h)
	}()
	if _, err := io.Copy(io.MultiWriter(f, k), k.t); err != nil {
		return err
	}
	if f.Chmod(mode(h)) != nil {
		k.Unset++
	}
	k.Files++
	return nil
}

var errNoRoom = errors.New("stopped: it would leave less than 1 GiB free on this computer's disk")

// Write counts what goes to the disk and stops before the disk is full: that would pause every machine.
func (k *taking) Write(b []byte) (int, error) {
	k.Bytes += int64(len(b))
	return len(b), k.room(int64(len(b)))
}

func (k *taking) room(n int64) error {
	if k.unchecked += n; k.unchecked < 64<<20 {
		return nil
	}
	k.unchecked = 0
	if free, err := k.free(); err == nil && free < minFreeToResume {
		return errNoRoom
	}
	return nil
}

// mode is what a file or folder gets here: never setuid, setgid or sticky.
func mode(h *tar.Header) fs.FileMode { return fs.FileMode(h.Mode & 0o777) }

func (k *taking) times(root *os.Root, name string, h *tar.Header) {
	if root.Chtimes(name, h.ModTime, h.ModTime) != nil {
		k.Unset++
	}
}

func (k *taking) folder(parent *os.Root, name string, top *tar.Header, end func() error) (err error) {
	if _, err := parent.Lstat(name); err == nil {
		return fmt.Errorf("%s exists in %s", name, parent.Name())
	}
	if err := parent.Mkdir(name, 0o700); err != nil {
		return err
	}
	var partial *partialError
	defer func() {
		if err != nil && !errors.As(err, &partial) {
			// it was made just now, and only this copy wrote in it
			_ = parent.RemoveAll(name)
			k.Copied = Copied{}
		}
	}()
	root, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer root.Close()
	type entry struct {
		name string
		h    *tar.Header
	}
	dirs, links := []entry{{".", top}}, []entry{}
	// every name once (true: a folder made here), so nothing is ever written through a link or over a file
	seen := map[string]bool{".": true}
	names := 0
	for {
		h, err := k.t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		n := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if !filepath.IsLocal(n) || n != path.Clean(n) || n == "." || len(n) > 4096 || len(h.Linkname) > 4096 {
			return fmt.Errorf("the machine sent a name that is not in the folder: %.200q", h.Name)
		}
		if _, twice := seen[n]; twice || !seen[path.Dir(n)] {
			return fmt.Errorf("the machine sent %.200q twice, or without its folder", n)
		}
		seen[n] = h.Typeflag == tar.TypeDir
		if names += len(n) + len(h.Linkname) + 128; names > maxNames {
			return errors.New("too many files in one copy")
		}
		if err := k.room(4096); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			// open to you until everything is in it
			if err := root.Mkdir(n, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, entry{n, h})
		case tar.TypeReg:
			if err := k.write(root, n, h); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if linkInside(n, h.Linkname) {
				links = append(links, entry{n, h})
			} else {
				k.leave(n, "a link that leads out of the folder")
			}
		default:
			k.leave(n, "not a file, folder or link")
		}
	}
	ended := end()
	if ended != nil && !errors.As(ended, &partial) {
		return ended
	}
	for _, l := range links {
		if err := root.Symlink(l.h.Linkname, l.name); err != nil {
			return err
		}
		k.Files++
	}
	// the inner ones first: a folder may end up closed to you too
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		k.times(root, d.name, d.h)
		if root.Chmod(d.name, mode(d.h)) != nil {
			k.Unset++
		}
	}
	return ended
}

// linkInside reports whether a link called name leads to somewhere in the copied folder. ".." counts only at the
// start, where the folders it leaves are real ones: after another link, "x/.." can be anywhere. What follows goes
// down through real folders and links this same rule let in.
func linkInside(name, target string) bool {
	if target == "" || path.IsAbs(target) || strings.ContainsRune(target, 0) {
		return false
	}
	up, down := 0, false
	for _, part := range strings.Split(target, "/") {
		switch part {
		case "", ".":
		case "..":
			if down {
				return false
			}
			up++
		default:
			down = true
		}
	}
	return up <= strings.Count(name, "/")
}

// copyProbeScript runs inside and says what is at dst: "dir" and then for each name what is there under it, or "file",
// "none", or "noparent" when its folder is missing too.
func copyProbeScript(dst string, names []string) string {
	return `kind() { if [ -d "$1" ]; then echo dir; elif [ -e "$1" ] || [ -L "$1" ]; then echo file; else echo none; fi; }` +
		"\np=" + sh.Quote(dst) + "\n" +
		`if [ -d "$p" ]; then echo dir; for n in ` + sh.QuoteAll(names) + `; do kind "$p/$n"; done` + "\n" +
		`elif [ -e "$p" ] || [ -L "$p" ] || [ -d ` + sh.Quote(path.Dir(dst)) + ` ]; then kind "$p"; else echo noparent; fi`
}

// copyTargets reads what copyProbeScript said and returns the folder and the name in it for each source.
func copyTargets(said, dst string, names []string, needDir, force bool) (dir string, as []string, err error) {
	kinds := strings.Fields(said)
	switch {
	case len(kinds) == len(names)+1 && kinds[0] == "dir":
		dir, as, kinds = dst, names, kinds[1:]
	case len(kinds) != 1 || kinds[0] == "dir":
		return "", nil, errors.New("the machine did not say what is there")
	case kinds[0] == "noparent", needDir:
		return "", nil, fmt.Errorf("no such folder inside: %s", dst)
	default:
		dir, as = path.Dir(dst), []string{path.Base(dst)}
	}
	for i, kind := range kinds {
		if err := mayReplace(path.Join(dir, as[i]), kind == "dir", kind == "file", force); err != nil {
			return "", nil, err
		}
	}
	return dir, as, nil
}

func mayReplace(p string, isDir, isFile, force bool) error {
	if isDir {
		return fmt.Errorf("%s is a folder that exists; vmgen cp does not add to one: remove it first or give another name", p)
	}
	if isFile && !force {
		return fmt.Errorf("%s exists (--force replaces it)", p)
	}
	return nil
}

// CopyTarget is where a copy to dst on this computer goes: into dst when it is a folder, otherwise dst is the new name.
func CopyTarget(dst string, names []string, force bool) (dir string, as []string, err error) {
	needDir := len(names) > 1 || strings.HasSuffix(dst, "/")
	if st, serr := os.Stat(dst); serr == nil && st.IsDir() {
		dir, as = dst, names
	} else {
		if dst, err = filepath.Abs(dst); err != nil {
			return "", nil, err
		}
		dir, as = filepath.Dir(dst), []string{filepath.Base(dst)}
		if st, err := os.Stat(dir); needDir || err != nil || !st.IsDir() {
			if !needDir {
				dst = dir
			}
			return "", nil, fmt.Errorf("no such folder: %s", dst)
		}
	}
	for _, n := range as {
		p := filepath.Join(dir, n)
		if st, err := os.Lstat(p); err == nil {
			if err := mayReplace(p, st.IsDir(), true, force); err != nil {
				return "", nil, err
			}
		}
	}
	return dir, as, nil
}

// CopyTo copies files and folders of this computer to dst, an absolute path in a running machine: into it when it is a
// folder (it must be one with needDir), otherwise as it. names are the sources' own names.
func CopyTo(ctx context.Context, base string, e *Env, srcs, names []string, dst string, needDir, force bool) (Copied, error) {
	return copyTo(ctx, func(script string) *exec.Cmd { return e.SSH(base, false, script) }, e.Name, srcs, names, dst, needDir, force)
}

func copyTo(ctx context.Context, run func(string) *exec.Cmd, machine string, srcs, names []string, dst string, needDir, force bool) (Copied, error) {
	var done Copied
	said := &tail{}
	c := run(copyProbeScript(dst, names))
	var b capped
	c.Stdin, c.Stdout, c.Stderr = nil, &b, said
	c.WaitDelay = 5 * time.Second
	if err := c.Start(); err != nil {
		return done, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Process.Kill() })
	err := c.Wait()
	stop()
	if ctx.Err() != nil {
		return done, ctx.Err()
	}
	if err != nil {
		return done, fmt.Errorf("looking at %s:%s: %v: %s", machine, dst, err, said)
	}
	dir, as, err := copyTargets(string(b.b), dst, names, needDir || len(srcs) > 1, force)
	if err != nil {
		return done, fmt.Errorf("%s: %w", machine, err)
	}
	said = &tail{}
	c = run("exec tar -x -p --no-same-owner -C " + sh.Quote(dir))
	c.Stdin, c.Stdout, c.Stderr = nil, io.Discard, said
	c.WaitDelay = 5 * time.Second
	in, err := c.StdinPipe()
	if err != nil {
		return done, err
	}
	if err := c.Start(); err != nil {
		return done, err
	}
	defer context.AfterFunc(ctx, func() { _ = c.Process.Kill() })()
	t := tar.NewWriter(in)
	var werr error
	for i, src := range srcs {
		if werr = done.send(t, src, as[i]); werr != nil {
			break
		}
	}
	if werr == nil {
		werr = t.Close()
	}
	in.Close()
	err = c.Wait()
	switch {
	case ctx.Err() != nil:
		return done, ctx.Err()
	case err != nil && !errors.Is(werr, errHere):
		return done, fmt.Errorf("writing in %s:%s: %v: %s (part of the copy may be there)", machine, dir, err, said)
	case werr != nil:
		return done, fmt.Errorf("%w (part of the copy may be in %s:%s)", werr, machine, dir)
	}
	return done, nil
}

// errHere marks a source that could not be read, as against a machine that stopped listening.
var errHere = errors.New("cannot read it here")

// send adds a file or folder of this computer to the stream as name. A link given by name is followed, one inside a
// folder is copied as a link. The folder may be one that a running machine changes meanwhile, so it is read through
// os.Root: a file that turns into a link leads nowhere outside.
func (c *Copied) send(t *tar.Writer, src, name string) error {
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return errors.Join(errHere, err)
	}
	st, err := os.Stat(real)
	if err != nil {
		return errors.Join(errHere, err)
	}
	if !st.IsDir() {
		root, err := os.OpenRoot(filepath.Dir(real))
		if err != nil {
			return errors.Join(errHere, err)
		}
		defer root.Close()
		return c.sendFile(t, root, filepath.Base(real), name)
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return errors.Join(errHere, err)
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Join(errHere, err)
		}
		st, err := root.Lstat(p)
		if err != nil {
			return errors.Join(errHere, err)
		}
		as := path.Join(name, p)
		switch {
		case st.IsDir():
			return header(t, st, as+"/", "")
		case st.Mode()&fs.ModeSymlink != 0:
			link, err := root.Readlink(p)
			if err != nil {
				return errors.Join(errHere, err)
			}
			c.Files++
			return header(t, st, as, link)
		case st.Mode().IsRegular():
			return c.sendFile(t, root, p, as)
		}
		c.leave(as, "not a file, folder or link")
		return nil
	})
}

func header(t *tar.Writer, st fs.FileInfo, name, link string) error {
	h, err := tar.FileInfoHeader(st, link)
	if err != nil {
		return errors.Join(errHere, err)
	}
	h.Name, h.Uid, h.Gid, h.Uname, h.Gname = name, 0, 0, "", ""
	h.Mode &= 0o777
	h.AccessTime, h.ChangeTime = time.Time{}, time.Time{}
	h.Format = tar.FormatPAX // keeps parts of a second
	return t.WriteHeader(h)
}

func (c *Copied) sendFile(t *tar.Writer, root *os.Root, p, name string) error {
	// not waiting, should it have become a pipe
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errors.Join(errHere, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return errors.Join(errHere, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a file or a folder", errHere, name)
	}
	if err := header(t, st, name, ""); err != nil {
		return err
	}
	// a file that grows meanwhile is copied as long as it was
	n, err := io.Copy(t, io.LimitReader(f, st.Size()))
	if err != nil {
		return err
	}
	if n < st.Size() {
		return fmt.Errorf("%w: %s became shorter while it was copied", errHere, name)
	}
	c.Files++
	c.Bytes += n
	return nil
}

// capped is an answer of a machine that should be short; writing more ends the command. The buffer is not embedded:
// io.Copy would use its ReadFrom, which has no limit.
type capped struct{ b []byte }

func (c *capped) Write(p []byte) (int, error) {
	if len(c.b)+len(p) > 1<<20 {
		return 0, errors.New("the machine's answer is too long")
	}
	c.b = append(c.b, p...)
	return len(p), nil
}

// tail keeps the last of what a command says, which can be endless.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	const most = 2000
	t.b = append(t.b, p[max(0, len(p)-most):]...)
	t.b = t.b[max(0, len(t.b)-most):]
	return len(p), nil
}

func (t *tail) String() string { return string(bytes.TrimSpace(t.b)) }
