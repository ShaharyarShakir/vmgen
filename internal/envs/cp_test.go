package envs

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var stamp = time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)

func stream(entries ...tar.Header) *bytes.Buffer {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, h := range entries {
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o755
		}
		h.ModTime = stamp
		if h.Typeflag == tar.TypeReg {
			h.Size = 4
		}
		if err := w.WriteHeader(&h); err != nil {
			panic(err)
		}
		if h.Typeflag == tar.TypeReg {
			io.WriteString(w, "evil")
		}
	}
	w.Close()
	return &b
}

func plenty() (int64, error) { return 1 << 40, nil }
func fine() error            { return nil }

// tree lists everything under a folder, links with where they lead.
func tree(t *testing.T, dir string) (names []string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if p != dir {
			r, _ := filepath.Rel(dir, p)
			if l, err := os.Readlink(p); err == nil {
				r += " -> " + l
			}
			names = append(names, r)
		}
		return nil
	})
	return names
}

var top = tar.Header{Name: "./", Typeflag: tar.TypeDir}

func TestHostileStreamsLeaveNothing(t *testing.T) {
	dir := func(n string) tar.Header { return tar.Header{Name: n, Typeflag: tar.TypeDir} }
	link := func(n, to string) tar.Header { return tar.Header{Name: n, Typeflag: tar.TypeSymlink, Linkname: to} }
	file := func(n string) tar.Header { return tar.Header{Name: n} }
	for what, s := range map[string][]tar.Header{
		"dot dot":                 {top, file("../x")},
		"dot dot in the middle":   {top, dir("a"), file("a/../../x")},
		"absolute":                {top, file("/tmp/vmgen-evil")},
		"absolute after dot":      {top, file(".//tmp/x")},
		"through a planted link":  {top, link("l", "."), file("l/x")},
		"through an outside link": {top, link("l", "/tmp"), file("l/x")},
		"link then file":          {top, link("l", "x"), file("l")},
		"file twice":              {top, file("a"), file("a")},
		"dir over link":           {top, link("l", "."), dir("l")},
		"no folder first":         {top, file("a/b")},
		"second top":              {top, top},
		"folder with a name":      {dir("other/"), file("other/x")},
		"a link as the answer":    {link("asked", "/etc/passwd")},
		"a device as the answer":  {{Name: "asked", Typeflag: tar.TypeBlock}},
		"two files":               {file("asked"), file(".bashrc")},
		"file then folder":        {file("asked"), dir("x")},
		"nothing":                 {},
	} {
		outer := t.TempDir()
		d := filepath.Join(outer, "d")
		os.Mkdir(d, 0o755)
		if _, err := takeCopy(stream(s...), d, "asked", true, plenty, fine); err == nil {
			t.Errorf("%s: accepted", what)
		}
		if got := tree(t, outer); !slices.Equal(got, []string{"d"}) {
			t.Errorf("%s: left %q", what, got)
		}
	}
	if _, err := os.Lstat("/tmp/vmgen-evil"); err == nil {
		t.Error("wrote to /tmp")
	}
}

func TestTakeCopyIgnoresTheMachinesName(t *testing.T) {
	d := t.TempDir()
	if _, err := takeCopy(stream(tar.Header{Name: "../../.bashrc", Mode: 0o6755}), d, "notes", false, plenty, fine); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(d, "notes"))
	if err != nil || len(tree(t, d)) != 1 {
		t.Fatal(err, tree(t, d))
	}
	if st.Mode() != 0o755 || !st.ModTime().Equal(stamp) {
		t.Error(st.Mode(), st.ModTime())
	}
	for _, n := range []string{"", ".", "..", "a/b", "/"} {
		if _, err := takeCopy(stream(tar.Header{Name: "x"}), d, n, false, plenty, fine); err == nil {
			t.Errorf("took %q as a name", n)
		}
	}
}

func TestTakeFolderDropsWhatLeadsOut(t *testing.T) {
	d := t.TempDir()
	l := func(n, to string) tar.Header { return tar.Header{Name: n, Typeflag: tar.TypeSymlink, Linkname: to} }
	c, err := takeCopy(stream(top,
		tar.Header{Name: "./sub/", Typeflag: tar.TypeDir, Mode: 0o2555},
		tar.Header{Name: "./sub/run", Mode: 0o4711},
		l("./ok", "sub/run"), l("./sub/up", "../ok"), l("./self", "."),
		l("./abs", "/etc/passwd"), l("./out", "../x"), l("./sub/out", "../../x"), l("./trick", "self/../x"),
		tar.Header{Name: "./hard", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"},
		tar.Header{Name: "./dev", Typeflag: tar.TypeChar}, tar.Header{Name: "./pipe", Typeflag: tar.TypeFifo},
	), d, "got", false, plenty, fine)
	if err != nil {
		t.Fatal(err)
	}
	if got := tree(t, d); !slices.Equal(got, []string{"got", "got/ok -> sub/run", "got/self -> .", "got/sub", "got/sub/run", "got/sub/up -> ../ok"}) {
		t.Errorf("%q", got)
	}
	if len(c.Left) != 7 {
		t.Errorf("%q", c.Left)
	}
	for p, want := range map[string]fs.FileMode{"got/sub": fs.ModeDir | 0o555, "got/sub/run": 0o711} {
		if st, _ := os.Stat(filepath.Join(d, p)); st.Mode() != want || !st.ModTime().Equal(stamp) {
			t.Error(p, st.Mode(), st.ModTime())
		}
	}
	os.Chmod(filepath.Join(d, "got/sub"), 0o755) // so it can be removed
}

func TestForceReplacesOneFileOnly(t *testing.T) {
	d, victim := t.TempDir(), filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("mine"), 0o600)
	os.Symlink(victim, filepath.Join(d, "link"))
	os.WriteFile(filepath.Join(d, "file"), []byte("mine"), 0o600)
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	one := func() io.Reader { return stream(tar.Header{Name: "x"}) }
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	for _, n := range []string{"link", "file"} {
		if _, err := takeCopy(one(), d, n, false, plenty, fine); err == nil {
			t.Error("replaced without force:", n)
		}
	}
	// a copy that fails keeps the old file
	if _, err := takeCopy(one(), d, "file", true, plenty, func() error { return errors.New("ssh died") }); err == nil || read(filepath.Join(d, "file")) != "mine" {
		t.Error(err, read(filepath.Join(d, "file")))
	}
	for _, n := range []string{"link", "file"} {
		if _, err := takeCopy(one(), d, n, true, plenty, fine); err != nil || read(filepath.Join(d, n)) != "evil" {
			t.Error(n, err)
		}
	}
	if read(victim) != "mine" {
		t.Error("wrote through a link")
	}
	for _, s := range []io.Reader{one(), stream(top, tar.Header{Name: "x"})} {
		if _, err := takeCopy(s, d, "dir", true, plenty, fine); err == nil {
			t.Error("replaced or added to a folder")
		}
	}
	if _, err := takeCopy(stream(top), d, "file", true, plenty, fine); err == nil {
		t.Error("a folder replaced a file")
	}
	if got := tree(t, d); !slices.Equal(got, []string{"dir", "file", "link"}) {
		t.Errorf("%q", got)
	}
}

func TestTakeCopyStops(t *testing.T) {
	whole := stream(top, tar.Header{Name: "a"}).Bytes()
	for what, c := range map[string]struct {
		r    io.Reader
		free int64
		end  error
	}{
		"cut off":      {bytes.NewReader(whole[:len(whole)-1024-510]), 1 << 40, nil},
		"ssh failed":   {bytes.NewReader(whole), 1 << 40, errors.New("exit 255")},
		"disk is full": {bytes.NewReader(whole), minFreeToResume, nil},
	} {
		d := t.TempDir()
		_, err := takeCopy(c.r, d, "x", false, func() (int64, error) { return c.free, nil }, func() error { return c.end })
		if err == nil || len(tree(t, d)) != 0 {
			t.Error(what, err, tree(t, d))
		}
	}
	// the disk fills up while a file comes in
	k := &taking{free: func() (int64, error) { return minFreeToResume - 1, nil }}
	if _, err := k.Write(make([]byte, 64<<20)); err != errNoRoom {
		t.Error(err)
	}
	// what could be read of a folder stays, and it is said
	d := t.TempDir()
	if _, err := takeCopy(bytes.NewReader(whole), d, "x", false, plenty, func() error { return &partialError{"no permission"} }); err == nil || len(tree(t, d)) != 2 {
		t.Error(err, tree(t, d))
	}
}

func TestLinkInside(t *testing.T) {
	for _, c := range []struct {
		name, to string
		want     bool
	}{
		{"a", "b", true}, {"a", "./b//c/", true}, {"d/a", "../b", true}, {"d/e/a", "../../b", true},
		{"a", "..", false}, {"d/a", "../..", false}, {"a", "/x", false}, {"a", "", false}, {"d/a", "b/../c", false},
	} {
		if linkInside(c.name, c.to) != c.want {
			t.Errorf("%s -> %s: want %v", c.name, c.to, c.want)
		}
	}
}

// local runs a script here as ssh would inside: with this computer's sh and tar, no machine. Like Env.SSH it
// comes with a stdin.
func local(script string) *exec.Cmd {
	c := exec.Command("sh", "-c", script)
	c.Stdin = os.Stdin
	return c
}

func TestCopyBothWaysWithRealTar(t *testing.T) {
	ctx, here, inside, back := context.Background(), t.TempDir(), t.TempDir(), t.TempDir()
	name := "-it's $(touch x) *" // reaches a shell on the way
	src := filepath.Join(here, name)
	os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "sub", "run"), []byte("hello"), 0o751)
	os.Chmod(filepath.Join(src, "sub", "run"), 0o751)
	os.WriteFile(filepath.Join(src, ".env"), nil, 0o600)
	os.Symlink("sub/run", filepath.Join(src, "link"))
	os.Symlink("/etc/passwd", filepath.Join(src, "abs"))
	syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600)
	when := time.Date(2021, 1, 2, 3, 4, 5, 678000000, time.UTC)
	os.Chtimes(filepath.Join(src, "sub", "run"), when, when)
	os.Chtimes(filepath.Join(src, "sub"), when, when)
	in := func(dst string, force bool) (Copied, error) {
		return copyTo(ctx, local, "m", []string{src}, []string{name}, dst, false, force)
	}
	if c, err := in(inside, false); err != nil || c.Files != 4 || len(c.Left) != 1 {
		t.Fatal(c, err)
	}
	for _, force := range []bool{false, true} {
		if _, err := in(inside, force); err == nil {
			t.Error("added to a folder inside")
		}
	}
	if _, err := in(filepath.Join(inside, "no", "such"), false); err == nil || !strings.Contains(err.Error(), "no such folder") {
		t.Error(err)
	}
	c, err := copyOut(ctx, local(copyOutScript(filepath.Join(inside, name))), "m:x", back, "new name", false)
	if err != nil || c.Files != 3 || c.Bytes != 5 || len(c.Left) != 1 {
		t.Fatal(c, err)
	}
	if got := tree(t, back); !slices.Equal(got, []string{"new name", "new name/.env", "new name/link -> sub/run", "new name/sub", "new name/sub/run"}) {
		t.Errorf("%q", got)
	}
	for _, p := range []string{"sub", "sub/run"} {
		if st, err := os.Stat(filepath.Join(back, "new name", p)); err != nil || !st.ModTime().Equal(when) || p != "sub" && st.Mode() != 0o751 {
			t.Error(p, err, st)
		}
	}
	// one file, through a link that was named, in and out
	if _, err := copyTo(ctx, local, "m", []string{filepath.Join(src, "link")}, []string{"link"}, filepath.Join(inside, "-f"), false, false); err != nil {
		t.Fatal(err)
	}
	os.Symlink("-f", filepath.Join(inside, "l"))
	if _, err := copyOut(ctx, local(copyOutScript(filepath.Join(inside, "l"))), "m:l", back, "f", false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(back, "f")); string(b) != "hello" {
		t.Error(string(b), err)
	}
	if _, err := copyOut(ctx, local(copyOutScript("/no/such")), "m:/no/such", back, "n", false); err == nil || err.Error() != "no such file or folder: m:/no/such" {
		t.Error(err)
	}
	if _, err := copyOut(ctx, local(copyOutScript("/dev/null")), "m:/dev/null", back, "n", false); err == nil || !strings.Contains(err.Error(), "not a file") {
		t.Error(err)
	}
}

func TestEndlessMachineIsCutOff(t *testing.T) {
	d := t.TempDir()
	done := make(chan error, 1)
	go func() {
		_, err := copyOut(context.Background(), local("tar -c -C / ./etc/passwd; exec cat /dev/zero"), "m:x", d, "x", false)
		if err == nil {
			err = errors.New("accepted")
		} else {
			err = nil
		}
		if _, e := copyOut(context.Background(), local("yes ../../x"), "m:x", d, "x", false); e == nil {
			err = errors.New("accepted noise")
		}
		if _, e := copyTo(context.Background(), func(string) *exec.Cmd { return local("yes dir") }, "m", nil, nil, "/x", false, false); e == nil {
			err = errors.New("accepted an endless answer")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil || len(tree(t, d)) != 0 {
			t.Error(err, tree(t, d))
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still reading")
	}
}

func TestCopyTarget(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "f"), nil, 0o600)
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	for _, c := range []struct {
		dst   string
		names []string
		force bool
		want  string
	}{
		{d, []string{"a", "b"}, false, d + " a b"}, {d + "/new", []string{"a"}, false, d + " new"},
		{d, []string{"f"}, false, ""}, {d, []string{"f"}, true, d + " f"}, {d + "/f", []string{"a"}, false, ""},
		{d, []string{"dir"}, true, ""}, {d + "/new/", []string{"a"}, false, ""}, {d + "/new", []string{"a", "b"}, false, ""},
		{d + "/no/new", []string{"a"}, false, ""},
	} {
		dir, as, err := CopyTarget(c.dst, c.names, c.force)
		got := strings.Join(append([]string{dir}, as...), " ")
		if err != nil {
			got = ""
		}
		if got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}

func TestMachinePath(t *testing.T) {
	e := &Env{Folder: "/p/web"}
	for in, want := range map[string]string{"": "/p/web", ".": "/p/web", "a/": "/p/web/a", "../x": "/p/x", "/tmp//x": "/tmp/x", "~x": "/p/web/~x"} {
		if got, err := e.MachinePath(in); got != want || err != nil {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if got, _ := e.MachinePath("~/x"); !strings.HasPrefix(got, "/home/") || !strings.HasSuffix(got, "/x") {
		t.Error(got)
	}
}
