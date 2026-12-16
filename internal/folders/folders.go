// Package folders finds the folders a person picks from instead of typing a path: project folders on this
// computer, and the folders inside one project.
package folders

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	repoDepth = 5     // how far below the home folder a Git repository is looked for
	repoDirs  = 20000 // most folders looked into for that
	subDepth  = 10    // how far below a project its subfolders are listed
	subMax    = 20000 // most subfolders listed
)

// skipped are folders nobody opens a project in: dependencies and build output.
var skipped = map[string]bool{"node_modules": true, "target": true, "vendor": true, "dist": true, "build": true,
	"__pycache__": true, "venv": true, "__MACOSX": true}

func skip(name string) bool { return strings.HasPrefix(name, ".") || skipped[name] }

// Projects lists likely project folders below home: first the ones zoxide knows, most used first, then the
// other Git repositories. usable says whether vmgen accepts a folder.
func Projects(home string, usable func(string) bool) []string {
	return merge(home, zoxide(), repos(home), usable)
}

// merge puts history before the repositories found, drops what cannot be a project, and lists a folder of a
// repository as the repository, which is what "vmgen new" would make of it.
func merge(home string, history, found []string, usable func(string) bool) []string {
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range append(history, found...) {
		if r, err := filepath.EvalSymlinks(f); err == nil {
			f = r
		}
		f = repoRoot(home, f)
		rel, ok := below(home, f)
		// ~/.cache, ~/.local and the like hold other programs' repositories
		if !ok || rel == "." || strings.HasPrefix(rel, ".") || seen[f] || !usable(f) {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func zoxide() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "zoxide", "query", "--list")
	cmd.Env = append(os.Environ(), "_ZO_DOCTOR=0")
	out, err := cmd.Output()
	if err != nil {
		return nil // not installed, or no history yet
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' })
}

func isRepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// repoRoot is the nearest folder at or above f, below home, that holds .git; f itself when none does.
func repoRoot(home, f string) string {
	for d := f; ; d = filepath.Dir(d) {
		if rel, ok := below(home, d); !ok || rel == "." {
			return f
		}
		if isRepo(d) {
			return d
		}
	}
}

// below gives f relative to root, when f is root or inside it.
func below(root, f string) (string, bool) {
	rel, err := filepath.Rel(root, f)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// walk visits the folders below root, the nearest first. into says whether to look inside one.
func walk(root string, depth, most int, into func(path string) bool) {
	level, visited := []string{root}, 0
	for d := 0; d < depth && len(level) > 0; d++ {
		var next []string
		for _, dir := range level {
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				// a link is not a dir here, so the walk cannot leave root or go round
				if e.Type()&fs.ModeDir == 0 || skip(e.Name()) {
					continue
				}
				if visited++; visited > most {
					return
				}
				if p := filepath.Join(dir, e.Name()); into(p) {
					next = append(next, p)
				}
			}
		}
		level = next
	}
}

func repos(home string) []string {
	var out []string
	walk(home, repoDepth, repoDirs, func(p string) bool {
		if isRepo(p) {
			out = append(out, p)
			return false
		}
		return true
	})
	return out
}

// Subfolders lists the folders inside root relative to it, nearest first. "." (root itself) is not in it.
func Subfolders(root string) []string {
	var out []string
	walk(root, subDepth, subMax, func(p string) bool {
		rel, _ := filepath.Rel(root, p)
		if safe(rel) {
			out = append(out, rel)
			return true
		}
		return false
	})
	return out
}

// safe refuses the characters vmgen does not take in a project folder either.
func safe(path string) bool { return !strings.ContainsAny(path, "\n\r\x1b\"'`$\\") }

// Inside reports whether wd is root or a folder in it.
func Inside(root, wd string) bool {
	if r, err := filepath.EvalSymlinks(wd); err == nil {
		wd = r
	}
	_, ok := below(root, wd)
	return ok
}

// Current is where wd is inside root, "." when it is root or somewhere else.
func Current(root, wd string) string {
	if r, err := filepath.EvalSymlinks(wd); err == nil {
		wd = r
	}
	if rel, ok := below(root, wd); ok && safe(rel) {
		return rel
	}
	return "."
}

// First puts first at the head of list, once: a picker starts on its first line.
func First(first string, list []string) []string {
	out := []string{first}
	for _, v := range list {
		if v != first {
			out = append(out, v)
		}
	}
	return out
}

// Choices are what a project's folder picker offers: where you are now, the top (".") and the rest.
// It is empty when there is nothing but the top.
func Choices(root, wd string) []string {
	subs := Subfolders(root)
	if len(subs) == 0 {
		return nil
	}
	return First(Current(root, wd), append([]string{"."}, subs...))
}

// Resolve turns a typed path into a folder inside root. A relative path is taken from wd when wd is in the
// project and has it, otherwise from the top of the project.
func Resolve(root, wd, path string) (string, bool) {
	try := []string{path}
	if !filepath.IsAbs(path) {
		try = []string{filepath.Join(root, path)}
		if r, err := filepath.EvalSymlinks(wd); err == nil {
			if _, in := below(root, r); in {
				try = []string{filepath.Join(r, path), try[0]}
			}
		}
	}
	for _, p := range try {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		rel, in := below(root, r)
		if st, err := os.Stat(r); err == nil && st.IsDir() && in && safe(rel) {
			return filepath.Join(root, rel), true
		}
	}
	return "", false
}

// Tilde shortens a folder below home, and Expand is its opposite.
func Tilde(home, f string) string {
	if rel, ok := below(home, f); ok && home != "" && rel != "." {
		return "~/" + rel
	}
	return f
}

func Expand(home, f string) string {
	if rest, ok := strings.CutPrefix(f, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return f
}
