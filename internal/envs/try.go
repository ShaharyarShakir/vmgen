package envs

// A try machine is for code you do not trust. It shares no folder of yours and no cache it can write, has no way
// out but the site list (web.go), and nothing of yours goes in: no git settings, ssh agent, microphone, GPU,
// windows or localhost ports.

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"vmgen/internal/sh"
)

// checkTry refuses what a try machine must not have.
func (e *Env) checkTry() error {
	if !e.Try {
		if len(e.Sites) > 0 {
			return fmt.Errorf("%s is not a try machine: it reaches every site already", e.Name)
		}
		return nil
	}
	for _, s := range e.Sites {
		if err := CheckSite(s); err != nil {
			return err
		}
	}
	gpu := slices.ContainsFunc(e.Sets, func(s string) bool { return Sets[s].GPU })
	for what, has := range map[string]bool{
		"your git settings and ssh agent": e.Git, "a repository of yours": e.Repo != "", "ports of this computer": len(e.Allow) > 0,
		"fixed forwarded ports": len(e.Ports) > 0, "services": len(e.Services) > 0,
		"the GPU": gpu, "windows on your desktop": slices.Contains(e.Packages, "waypipe"),
		"the microphone": slices.Contains(e.Packages, "pulseaudio"),
	} {
		if has {
			return fmt.Errorf("a try machine does not get %s", what)
		}
	}
	return nil
}

// tryFolder is where the code is inside. It exists only on the machine's disk.
func tryFolder(home, name string) string { return home + "/vmgen-try/" + name }

// netArgs is a try machine's network: cut off, except ssh from here and the site proxy.
func tryNetArgs(vmgen, name string, port int) string {
	// QEMU splits the command like a shell and takes ",," for a comma
	return fmt.Sprintf("user,id=n,restrict=on,ipv6=off,hostfwd=tcp:127.0.0.1:%d-:22,guestfwd=tcp:%s-cmd:%s _web %s",
		port, webGuest, strings.ReplaceAll(sh.Quote(vmgen), ",", ",,"), name)
}

func tryVars(vars map[string]string) map[string]string {
	for _, k := range []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY"} {
		vars = withVar(vars, k, "http://"+webGuest)
	}
	vars = withVar(vars, "no_proxy", "localhost,127.0.0.1")
	vars = withVar(vars, "NO_PROXY", "localhost,127.0.0.1")
	return withVar(vars, "NODE_USE_ENV_PROXY", "1") // Node's own fetch
}

// aptProxy runs inside: sudo drops the proxy variables, so apt has its own setting.
var aptProxy = "echo " + sh.Quote(`Acquire::http::Proxy "http://`+webGuest+`"; Acquire::https::Proxy "http://`+webGuest+`";`) +
	" | sudo tee /etc/apt/apt.conf.d/91vmgen-try >/dev/null"

// noLookups runs inside at every start. Only the proxy looks names up; QEMU drops what the machine sends elsewhere, so
// a program that looks one up itself would wait more than half a minute. Nothing listens on this address: it is told no.
var noLookups = "sudo systemctl mask --runtime --now --quiet systemd-resolved && " + setNameServer("127.0.0.1")

// leftOut is not copied into a try machine: what this computer built, and files that usually hold secrets.
func leftOut(name string, dir bool) bool {
	if dir {
		return name == "node_modules" || name == "target" || name == ".venv"
	}
	return name == ".env" || strings.HasPrefix(name, ".env.") && name != ".env.example"
}

// tarFolder writes a folder's files and links (never what a link points at) and returns what it left out.
func tarFolder(w io.Writer, dir string) (skipped []string, err error) {
	t := tar.NewWriter(w)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if leftOut(d.Name(), d.IsDir()) {
			skipped = append(skipped, rel)
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		switch {
		case st.Mode()&fs.ModeSymlink != 0:
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		case !st.IsDir() && !st.Mode().IsRegular():
			return nil
		}
		h, err := tar.FileInfoHeader(st, link)
		if err != nil {
			return err
		}
		h.Name, h.Uid, h.Gid, h.Uname, h.Gname = rel, 0, 0, "", ""
		if err := t.WriteHeader(h); err != nil || !st.Mode().IsRegular() {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(t, f)
		return err
	})
	if err != nil {
		return nil, err
	}
	return skipped, t.Close()
}

// CopyIn copies a folder of this computer into a try machine.
func CopyIn(base string, e *Env, dir string, out io.Writer) (skipped []string, err error) {
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		var err error
		skipped, err = tarFolder(w, dir)
		w.CloseWithError(err)
		done <- err
	}()
	c := e.SSH(base, false, "tar -x --no-same-owner -C "+sh.Quote(e.Folder))
	c.Stdin, c.Stdout, c.Stderr = r, out, out
	err = c.Run()
	r.CloseWithError(errors.New("copy ended"))
	if werr := <-done; err != nil || werr != nil {
		return nil, fmt.Errorf("copying %s in: %w", dir, errors.Join(werr, err))
	}
	return skipped, nil
}

// CloneIn clones a repository inside a try machine, through the site list.
func CloneIn(base string, e *Env, url string, out io.Writer) error {
	c := e.SSH(base, false, "bash -lc "+sh.Quote("git clone --depth 1 -- "+sh.Quote(url)+" "+sh.Quote(e.Folder)))
	c.Stdin, c.Stdout, c.Stderr = nil, out, out
	if err := c.Run(); err != nil {
		return fmt.Errorf("git clone inside failed: %w", err)
	}
	return nil
}

// projectFiles are the files internal/detect reads (names or patterns), to fetch out of a try machine.
var projectFiles = []string{"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb",
	"go.mod", "Cargo.toml", "rust-toolchain", "rust-toolchain.toml", "pyproject.toml", "requirements.txt", "uv.lock",
	".python-version", "build.zig", "build.zig.zon", "CMakeLists.txt", "meson.build", "pom.xml", "mvnw", "gradlew",
	"build.gradle", "build.gradle.kts", "foundry.toml", "Anchor.toml", "tauri.conf.json", "Gemfile", "composer.json",
	".ruby-version", "mix.exs", "deno.json", "deno.jsonc", "global.json", "*.csproj", "*.fsproj", "*.vbproj", "*.sln", "*.slnx",
	".node-version", ".nvmrc", ".tool-versions", ".mise.toml", "mise.toml", "compose.yaml", "compose.yml",
	"docker-compose.yaml", "docker-compose.yml", "devcontainer.json", ".devcontainer.json", "Dockerfile"}

const maxProjectFiles, maxProjectFile = 200, 1 << 20

func isProjectFile(name string) bool {
	return slices.ContainsFunc(projectFiles, func(p string) bool { ok, _ := path.Match(p, name); return ok })
}

// untar puts plain files into dir. What it reads comes from a machine that is not trusted: names that lead out,
// links and everything else that is not a plain file are dropped, and so is what is too much.
func untar(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	t := tar.NewReader(r)
	for n := 0; n < maxProjectFiles; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if h.Typeflag != tar.TypeReg || h.Size > maxProjectFile || !filepath.IsLocal(name) ||
			!isProjectFile(path.Base(name)) {
			continue
		}
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(t, maxProjectFile))
		if err != nil {
			return err
		}
		if err := root.WriteFile(name, b, 0o600); err != nil {
			return err
		}
		n++
	}
	return nil
}

// FetchProjectFiles copies the files that say what a project needs out of a try machine, into dir.
func FetchProjectFiles(base string, e *Env, dir string) error {
	var names []string
	for _, n := range projectFiles {
		names = append(names, "-name "+sh.Quote(n))
	}
	script := "cd " + sh.Quote(e.Folder) + " && find . -maxdepth 3 -type f \\( " + strings.Join(names, " -o ") +
		" \\) -size -" + strconv.Itoa(maxProjectFile/1024) + "k -print0 | head -z -n " + strconv.Itoa(maxProjectFiles) +
		" | tar --null -T - -c"
	c := e.SSH(base, false, script)
	c.Stdin = nil
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	uerr := untar(io.LimitReader(out, 64<<20), dir)
	_, _ = io.Copy(io.Discard, out)
	return errors.Join(uerr, c.Wait())
}
