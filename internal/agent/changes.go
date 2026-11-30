// The sandbox's changes: what the folder looked like when a run started, what the agent's copy-on-write
// layer holds, and applying approved parts of it to the real folder.
//
// Everything that comes out of the sandbox is untrusted: names, contents, modes and links.

package agent

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Entry is the state of one file or link of the real folder when the run started.
type Entry struct {
	Size  int64  `json:"s"`
	MTime int64  `json:"m"`
	Mode  uint32 `json:"p"`
	Hash  string `json:"h,omitempty"` // small files only
	Link  string `json:"l,omitempty"` // symlink target
}

// Manifest maps slash paths below the folder to their state. Folders are not listed; .git is left out.
type Manifest map[string]Entry

const hashLimit = 4 << 20

// stateOf describes one path inside root; ok is false when there is no file or link there.
func stateOf(root *os.Root, p string) (Entry, bool, error) {
	st, err := root.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	if st.IsDir() {
		return Entry{}, false, nil
	}
	e := Entry{Size: st.Size(), MTime: st.ModTime().UnixNano(), Mode: uint32(st.Mode())}
	switch {
	case st.Mode()&fs.ModeSymlink != 0:
		e.Link, err = root.Readlink(p)
	case st.Mode().IsRegular() && st.Size() <= hashLimit:
		e.Hash, err = hashFile(root, p)
	}
	return e, true, err
}

func hashFile(root *os.Root, p string) (string, error) {
	f, err := root.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// same reports whether a file is still what it was. A rewrite with the same content does not count.
func (e Entry) same(o Entry) bool {
	if e.Mode != o.Mode || e.Link != o.Link || e.Size != o.Size {
		return false
	}
	if e.Hash != "" && o.Hash != "" {
		return e.Hash == o.Hash
	}
	return e.Link != "" || e.MTime == o.MTime
}

// Snapshot records the folder.
func Snapshot(folder string) (Manifest, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	m := Manifest{}
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		e, ok, err := stateOf(root, p)
		if err == nil && ok {
			m[p] = e
		}
		return err
	})
	return m, err
}

// Op is one entry of the sandbox's upper layer, as the target reports it.
type Op struct {
	Kind string `json:"kind"` // "file", "link", "delete" (whiteout), "opaque" (folder replaced)
	Path string `json:"path"`
	Mode uint32 `json:"mode,omitempty"`
	Link string `json:"link,omitempty"`
}

// Limits of what is taken out of a sandbox.
const (
	maxOps   = 20000
	maxBytes = 1 << 30
)

// Layer is the upper layer, unpacked: file contents are plain files below Dir (never links).
type Layer struct {
	Dir     string
	Ops     []Op
	Skipped map[string]int // what was left out, and how many entries
}

// goodPath accepts a clean relative path inside the folder, without control characters.
func goodPath(p string) bool {
	return p != "." && filepath.IsLocal(p) && path.Clean(p) == p && !strings.ContainsFunc(p, unicode.IsControl)
}

// ReadLayer unpacks the target's export: a tar stream with "ops.json" first, then "u/<path>" for every file.
func ReadLayer(r io.Reader, dir string) (*Layer, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	t := tar.NewReader(r)
	h, err := t.Next()
	if err != nil || h.Name != "ops.json" {
		return nil, fmt.Errorf("the sandbox sent no change list (%v)", err)
	}
	var head struct {
		Ops     []Op           `json:"ops"`
		Skipped map[string]int `json:"skipped"`
	}
	if err := json.NewDecoder(io.LimitReader(t, 32<<20)).Decode(&head); err != nil {
		return nil, fmt.Errorf("bad change list: %w", err)
	}
	if len(head.Ops) > maxOps {
		return nil, fmt.Errorf("the sandbox changed more than %d files", maxOps)
	}
	l := &Layer{Dir: dir, Ops: head.Ops, Skipped: head.Skipped}
	files := map[string]bool{}
	for _, o := range l.Ops {
		if !goodPath(o.Path) || slices.Contains(strings.Split(o.Path, "/"), ".git") {
			return nil, fmt.Errorf("the sandbox sent a bad path %q", o.Path)
		}
		switch o.Kind {
		case "file":
			files[o.Path] = true
		case "link", "delete", "opaque":
		default:
			return nil, fmt.Errorf("bad change kind %q", o.Kind)
		}
	}
	var total int64
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		p, ok := strings.CutPrefix(h.Name, "u/")
		if !ok || !files[p] || h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("the sandbox sent an unexpected entry %q", h.Name)
		}
		delete(files, p)
		if total += h.Size; total > maxBytes {
			return nil, errors.New("the sandbox's changes are larger than 1 GB")
		}
		if err := root.MkdirAll(path.Dir(p), 0o700); err != nil {
			return nil, err
		}
		f, err := root.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(f, t)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
	}
	if len(files) > 0 {
		return nil, errors.New("the sandbox's export is incomplete")
	}
	return l, nil
}

// Change is one difference between the sandbox and the real folder.
type Change struct {
	Path      string
	Kind      string // "add", "change", "delete"
	Link      string // new symlink target
	Mode      uint32 // permissions of the new file
	Protected string // why it needs naming, or ""
	Conflict  bool   // the real file changed since the run started
}

// protectedWhy says why a change could widen what an agent (or anything) may do later.
func protectedWhy(p string, mode uint32, isLink, wasExec bool) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		switch s {
		case ".vscode", ".idea", ".claude", ".codex", ".opencode", ".husky":
			return "editor, agent or hook settings"
		case ".github":
			if i+1 < len(parts) && (parts[i+1] == "workflows" || parts[i+1] == "actions") {
				return "CI workflow"
			}
		}
	}
	switch strings.ToLower(parts[len(parts)-1]) {
	case "makefile", "gnumakefile", "justfile", "cmakelists.txt", "package.json", "build.rs", "setup.py", "flake.nix":
		return "runs commands when you build"
	case ".gitlab-ci.yml":
		return "CI workflow"
	case ".envrc", ".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".zshenv", ".profile":
		return "runs in your shell"
	case ".mcp.json", ".gitmodules", ".npmrc", ".pre-commit-config.yaml", "claude.md", "agents.md":
		return "configures tools or agents"
	}
	if isLink {
		return "symbolic link"
	}
	if mode&0o111 != 0 && !wasExec {
		return "new executable"
	}
	return ""
}

// Changes compares the layer with the real folder and the folder's state at the start of the run.
func Changes(folder string, start Manifest, l *Layer) ([]Change, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	staged, err := os.OpenRoot(l.Dir)
	if err != nil {
		return nil, err
	}
	defer staged.Close()

	present := map[string]bool{} // what the layer holds
	gone := map[string]bool{}    // paths of the start state the agent removed
	under := func(dir string, f func(p string)) {
		for p := range start {
			if p == dir || strings.HasPrefix(p, dir+"/") {
				f(p)
			}
		}
	}
	for _, o := range l.Ops {
		if o.Kind == "file" || o.Kind == "link" {
			present[o.Path] = true
		}
	}
	for _, o := range l.Ops {
		switch o.Kind {
		case "delete":
			under(o.Path, func(p string) { gone[p] = true })
		case "opaque": // the folder was replaced: what the layer does not hold is gone
			under(o.Path, func(p string) {
				if p != o.Path && !present[p] {
					gone[p] = true
				}
			})
		case "file", "link": // a folder replaced by a file
			under(o.Path, func(p string) {
				if p != o.Path {
					gone[p] = true
				}
			})
		}
	}

	var out []Change
	add := func(c Change) error {
		now, exists, err := stateOf(root, c.Path)
		if err != nil {
			// the real path leads elsewhere or cannot be read: never write there
			c.Conflict = true
		} else {
			was, existed := start[c.Path]
			c.Conflict = exists != existed || (exists && !now.same(was))
		}
		out = append(out, c)
		return nil
	}
	for _, o := range l.Ops {
		if o.Kind != "file" && o.Kind != "link" {
			continue
		}
		now, exists, _ := stateOf(root, o.Path)
		mode := o.Mode & 0o777
		c := Change{Path: o.Path, Kind: "add", Mode: mode, Link: o.Link}
		wasExec := false
		if exists {
			c.Kind = "change"
			wasExec = now.Link == "" && fs.FileMode(now.Mode).Perm()&0o111 != 0
		}
		if o.Kind == "link" {
			if exists && now.Link == o.Link {
				continue
			}
		} else if exists && now.Link == "" && uint32(fs.FileMode(now.Mode).Perm()) == mode && sameContent(root, staged, o.Path) {
			continue // copied up but not changed, or approved already
		}
		c.Protected = protectedWhy(o.Path, mode, o.Kind == "link", wasExec)
		if err := add(c); err != nil {
			return nil, err
		}
	}
	for p := range gone {
		if _, exists, err := stateOf(root, p); err == nil && !exists {
			continue // already gone
		}
		if err := add(Change{Path: p, Kind: "delete", Protected: protectedWhy(p, 0, false, true)}); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func sameContent(a, b *os.Root, p string) bool {
	x, err1 := hashFile(a, p)
	y, err2 := hashFile(b, p)
	return err1 == nil && err2 == nil && x == y
}

// Select picks the changes to apply. all takes every unprotected one; a path takes that file, or every
// unprotected file below that folder. A protected file is only ever taken by naming it exactly.
func Select(changes []Change, all bool, paths []string) ([]Change, error) {
	if all == (len(paths) > 0) {
		return nil, errors.New("say what to approve: --all, or the paths")
	}
	var out []Change
	used := map[string]bool{}
	for _, c := range changes {
		take := all && c.Protected == ""
		for _, p := range paths {
			p = path.Clean(strings.TrimPrefix(p, "./"))
			exact := c.Path == p
			if exact || (c.Protected == "" && (p == "." || strings.HasPrefix(c.Path, p+"/"))) {
				take, used[p] = true, true
			}
		}
		if take {
			out = append(out, c)
		}
	}
	for _, p := range paths {
		if !used[path.Clean(strings.TrimPrefix(p, "./"))] {
			return nil, fmt.Errorf("no change to approve at %q (protected files must be named one by one)", p)
		}
	}
	return out, nil
}

// Apply writes the chosen changes into the real folder. It refuses the whole set when one of them
// conflicts, and never writes through a link or outside the folder.
func Apply(folder string, l *Layer, chosen []Change) error {
	var bad []string
	for _, c := range chosen {
		if c.Conflict {
			bad = append(bad, c.Path)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("changed in your folder since the run started, nothing applied: %s", strings.Join(bad, ", "))
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	staged, err := os.OpenRoot(l.Dir)
	if err != nil {
		return err
	}
	defer staged.Close()
	// deletions first: a file may take the place of a folder
	for _, c := range chosen {
		if c.Kind != "delete" {
			continue
		}
		if err := root.Remove(c.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete %s: %w", c.Path, err)
		}
		for d := path.Dir(c.Path); d != "."; d = path.Dir(d) { // folders left empty
			if root.Remove(d) != nil {
				break
			}
		}
	}
	for _, c := range chosen {
		if c.Kind == "delete" {
			continue
		}
		if err := root.MkdirAll(path.Dir(c.Path), 0o755); err != nil {
			return fmt.Errorf("%s: %w", c.Path, err)
		}
		// write beside it and rename over it: an existing link is replaced, not followed
		tmp := c.Path + ".vmgen-new"
		_ = root.Remove(tmp)
		if c.Link != "" {
			err = root.Symlink(c.Link, tmp)
		} else {
			err = copyInto(root, staged, tmp, c.Path, fs.FileMode(c.Mode&0o777))
		}
		if err == nil {
			err = root.Rename(tmp, c.Path)
		}
		if err != nil {
			_ = root.Remove(tmp)
			return fmt.Errorf("%s: %w", c.Path, err)
		}
	}
	return nil
}

func copyInto(dst, src *os.Root, to, from string, mode fs.FileMode) error {
	in, err := src.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dst.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(mode)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// Printable removes control characters except newline and tab, so agent output cannot drive the terminal.
func Printable(b []byte) []byte {
	return bytes.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return '?'
		}
		return r
	}, b)
}
