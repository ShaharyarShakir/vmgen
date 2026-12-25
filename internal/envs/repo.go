package envs

// --repo: git inside a machine whose project is a Git worktree. Its history is in the main repository's .git folder,
// outside the project, so that folder is shared too, at the same path, for reading only. Writable in it are the
// parts a commit writes: objects, refs, logs and the worktree's own folder. Hooks, settings and the other
// worktrees' folders are not: git here runs programs those name.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vmgen/internal/sh"
)

// repoWritable are the folders in .git the machine writes, besides worktrees/NAME.
var repoWritable = []string{"objects", "refs", "logs"}

// worktreeGitDir is the git folder a worktree's .git file names, or "" when there is no such file.
func worktreeGitDir(folder string) string {
	b, err := readFile(filepath.Join(folder, ".git"))
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if err != nil || !ok {
		return ""
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(folder, dir)
	}
	return filepath.Clean(dir)
}

// WorktreeOutside says whether a folder is a Git worktree whose repository is elsewhere. Inside a machine, which has
// only the folder, git then finds no repository.
func WorktreeOutside(folder string) bool {
	dir := worktreeGitDir(folder)
	return dir != "" && !strings.HasPrefix(dir, folder+"/")
}

// FindRepo is the git folder of the repository a worktree belongs to, and the worktree's name in it. It is asked only
// when you give a machine the repository, and the answer is kept: the .git file it starts from is in the project,
// so a machine can write it and could name another repository later. The repository must name the worktree too.
func FindRepo(folder string) (repo, name string, err error) {
	dir := worktreeGitDir(folder)
	if dir == "" || strings.HasPrefix(dir, folder+"/") {
		return "", "", fmt.Errorf("%s is not a Git worktree of a repository elsewhere", folder)
	}
	repo, name = filepath.Dir(filepath.Dir(dir)), filepath.Base(dir)
	if filepath.Base(filepath.Dir(dir)) != "worktrees" {
		return "", "", fmt.Errorf("%s belongs to %s, which is not a worktree's folder in a repository (a submodule?)", folder, dir)
	}
	if err := checkRepo(repo, name); err != nil {
		return "", "", err
	}
	b, err := readFile(filepath.Join(dir, "gitdir"))
	if err != nil {
		return "", "", err
	}
	back := strings.TrimSpace(string(b))
	if !filepath.IsAbs(back) {
		back = filepath.Join(dir, back)
	}
	if r, err := filepath.EvalSymlinks(back); err != nil || r != filepath.Join(folder, ".git") {
		return "", "", fmt.Errorf("the repository %s does not name %s as its worktree %s (git worktree repair)", repo, folder, name)
	}
	return repo, name, nil
}

// checkRepo looks at what is about to be shared. No part may be a link: a machine that has the main repository as
// its project can write there, and could lead another machine's share to any folder.
func checkRepo(repo, name string) error {
	if !filepath.IsAbs(repo) || filepath.Clean(repo) != repo || strings.ContainsAny(repo, "\n\"'`$\\") {
		return fmt.Errorf("the repository's path has characters vmgen does not pass into the machine: %q", repo)
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\n") {
		return fmt.Errorf("not a worktree's name: %q", name)
	}
	for _, d := range []string{"objects", "refs", filepath.Join("worktrees", name)} {
		p := filepath.Join(repo, d)
		if r, err := filepath.EvalSymlinks(p); err != nil {
			return fmt.Errorf("%s is not a Git repository with the worktree %s: %w", repo, name, err)
		} else if r != p {
			return fmt.Errorf("%s leads through a link to %s", p, r)
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			return fmt.Errorf("%s is not a folder", p)
		}
	}
	// there from the first commit on; it may not be a link either
	if st, err := os.Lstat(filepath.Join(repo, "logs")); err == nil && !st.IsDir() {
		return fmt.Errorf("%s is not a folder", filepath.Join(repo, "logs"))
	}
	return nil
}

// repoServer is virtiofsd for the repository, in a mount namespace of its own where all but the writable parts is
// read-only. When a mount fails, everything is. The paths go in as arguments, not into the script.
func repoServer(repo, name string, args []string) *exec.Cmd {
	const script = `r=$1 w=$2; shift 2
parts() {
  mount --bind "$r" "$r" || return
  for d in ` + "%s" + ` "worktrees/$w"; do
    [ ! -d "$r/$d" ] || mount --bind "$r/$d" "$r/$d" || return
  done
  mount -o remount,bind,ro,nosuid,nodev "$r"
}
parts || { echo "vmgen: the repository is shared read-only: its mounts failed"; set -- "$@" --readonly; }
exec unshare --user --map-user="$UID_" --map-group="$GID_" virtiofsd "$@"`
	a := []string{"--user", "--map-root-user", "--mount", "--", "sh", "-c", fmt.Sprintf(script, strings.Join(repoWritable, " ")), "sh", repo, name}
	c := exec.Command("unshare", append(a, args...)...)
	c.Env = append(os.Environ(), fmt.Sprintf("UID_=%d", os.Getuid()), fmt.Sprintf("GID_=%d", os.Getgid()))
	return c
}

// repoMount goes into env.conf, which vmgen-boot reads as root before ssh starts, so bases made before --repo have
// it too. A clone may have a link where the repository's parent folder was the source's project (oldFolderLink).
//
// Git makes lock files in .git itself, packed-refs.lock even to end a merge or cherry-pick. So inside the machine
// that folder is one in memory, with links to the read-only files, which stay what they are here at any moment, and
// the shared objects, refs, logs and worktrees mounted in it. (An overlay does not do: it fails with "stale file
// handle" once git here replaces a file.) A lock for a linked file is made beside the file the link leads to, and git
// follows five links to find it (MAXDEPTH in its lockfile.c), so packed-refs is a chain of six: the lock lands beside
// the last, in memory. Writing a new packed-refs must fail, as git then deletes the real refs it holds; a folder with
// the name of its temporary file sees to that. vmgen doctor checks both.
func (e *Env) repoMount() string {
	if e.Repo == "" {
		return ""
	}
	return "REPO=" + sh.Quote(e.Repo) + "\n" + repoScript
}

const repoScript = `if ! mountpoint -q "$REPO"; then
  up=$(dirname "$REPO") D=/run/vmgen-repo
  [ ! -L "$up" ] || rm "$up"
  runuser -u "$VMUSER" -- mkdir -p "$REPO" 2>/dev/null || mkdir -p "$REPO"
  mkdir -p $D/share $D/git $D/refs/5.new/vmgen
  if mountpoint -q $D/share || mount -t virtiofs repo $D/share; then
    for f in HEAD config config.worktree index info hooks shallow $(ls $D/share); do
      case $f in objects | refs | logs | worktrees | packed-refs | *.lock | gc.pid) ;; *) ln -sfn "$D/share/$f" "$D/git/$f" ;; esac
    done
    ln -sfn $D/refs/1 $D/git/packed-refs
    for i in 1 2 3 4; do ln -sfn $D/refs/$((i + 1)) $D/refs/$i; done
    ln -sfn $D/share/packed-refs $D/refs/5
    chown "$VMUSER" $D/git $D/refs
    mount --bind $D/git "$REPO"
    for d in objects refs logs worktrees; do
      [ ! -d $D/share/$d ] || { mkdir -p "$REPO/$d" && mount --bind $D/share/$d "$REPO/$d"; }
    done
  fi
fi
`
