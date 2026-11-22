package filemgr

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"vmgen/internal/sh"
)

// vmPath cleans a path the browser sent and quotes it for the remote shell.
// It must be absolute and free of NUL and newline characters.
func vmPath(p string) (clean, quoted string, err error) {
	if p == "" || strings.ContainsAny(p, "\x00\n\r") {
		return "", "", errors.New("bad path")
	}
	clean = path.Clean(p)
	if !path.IsAbs(clean) {
		return "", "", errors.New("the path must start with /")
	}
	return clean, sh.Quote(clean), nil
}

// entryName checks a single file or folder name typed or uploaded by the user.
func entryName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00\n\r") {
		return "", errors.New("use a plain name without slashes")
	}
	return n, nil
}

// protectedVM reports paths that must never be deleted from a VM: the root,
// any top-level system folder, /home and a user's whole home folder.
func protectedVM(clean, user string) bool {
	if clean == "/" || strings.Count(clean, "/") == 1 {
		return true
	}
	if clean == "/home/"+user || clean == "/root" {
		return true
	}
	// anyone's home folder, and the first level inside the system trees (/usr/lib, /var/lib, ...)
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	if parts[0] == "home" && len(parts) == 2 {
		return true
	}
	switch parts[0] {
	case "usr", "var", "lib", "lib64", "boot", "bin", "sbin", "dev", "proc", "sys", "run":
		return len(parts) <= 2
	}
	return false
}

// spaceFull maps a "/workspace/..." path to a file inside the project folder.
// It refuses anything that leaves the folder, including through symlinks.
func spaceFull(folder, p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", errors.New("bad path")
	}
	clean := path.Clean("/" + strings.TrimPrefix(p, "/"))
	if clean != "/workspace" && !strings.HasPrefix(clean, "/workspace/") {
		return "", errors.New("the path must be inside /workspace")
	}
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/workspace")))
	// resolve the deepest part that exists, so a symlink cannot lead outside
	probe := full
	for {
		if r, err := filepath.EvalSymlinks(probe); err == nil {
			rel, err := filepath.Rel(root, r)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return "", errors.New("that path leaves the workspace")
			}
			break
		}
		// Something is there but cannot be resolved: a dangling symlink (or a loop). Writing through it
		// would create its target, wherever that is, so refuse.
		if _, lerr := os.Lstat(probe); lerr == nil {
			return "", errors.New("that path is a broken symlink")
		}
		next := filepath.Dir(probe)
		if next == probe {
			return "", errors.New("bad path")
		}
		probe = next
	}
	return full, nil
}
