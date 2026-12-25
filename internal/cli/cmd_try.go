package cli

import (
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"vmgen/internal/detect"
	"vmgen/internal/envs"
	"vmgen/internal/folders"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/ui"
)

func init() { register(cmdTry, "try") }

const tryUsage = `usage: vmgen try URL|FOLDER [--with SET,TOOL...] [--apt PKG,...] [--allow-site HOST,...] [--keep] [-n NAME] [-m MiB] [-c CPUS]

  Run code you do not trust. It gets a machine of its own, with a shell, and the machine is removed when you
  leave that shell (--keep, or running this in a script, keeps it).

  An https URL is cloned inside; a folder is copied in, without node_modules, target, .venv and .env files.
  Nothing on this computer is shared with it: no folder, no writable cache, no git settings or ssh agent, no
  microphone, GPU, windows or localhost ports. Its vmgen.yaml is not followed and its setup commands are not run.

  It reaches only Debian, GitHub and the package registries of npm, PyPI, crates.io, Go, RubyGems, Packagist, Hex
  and NuGet, through a proxy vmgen runs here.
  Programs that do not use the http_proxy variables reach nothing. --allow-site adds a site ("*.example.com"
  for its subdomains); inside a running one: vmgen allow NAME --site HOST. An allowed site can be sent data.

  A server it starts is reachable on localhost here, as with every environment: treat it as a stranger's.`

type tryOptions struct {
	source           string
	name             string
	with, apt, sites []string
	keep             bool
	memory, cpus     int
}

func cmdWeb(name string) error {
	base := registry.Base()
	e, err := envs.Load(base, name)
	if err != nil || !e.Try {
		return ui.Die("vmgen _web is run by a try machine")
	}
	return envs.Web(base, e, os.Stdin, os.Stdout)
}

func parseTry(args []string) (o tryOptions, err error) {
	o.memory, o.cpus = 2048, 2
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--keep":
			o.keep = true
		case a == "-h" || a == "--help":
			return o, ui.Die("%s", tryUsage)
		case !strings.HasPrefix(a, "-"):
			if o.source != "" {
				return o, ui.Die("%s", tryUsage)
			}
			o.source = a
		case i+1 >= len(args):
			return o, ui.Die("%s needs a value", a)
		default:
			i++
			v := args[i]
			switch a {
			case "-n", "--name":
				o.name = v
			case "-w", "--with":
				o.with = append(o.with, splitList(v)...)
			case "--apt":
				o.apt = append(o.apt, splitList(v)...)
			case "--allow-site":
				o.sites = append(o.sites, splitList(v)...)
			case "-m", "--memory":
				o.memory, err = strconv.Atoi(v)
			case "-c", "--cpus":
				o.cpus, err = strconv.Atoi(v)
			default:
				return o, ui.Die("unknown option %s\n%s", a, tryUsage)
			}
			if err != nil {
				return o, ui.Die("%s wants a number, not %q", a, v)
			}
		}
	}
	if o.source == "" {
		return o, ui.Die("%s", tryUsage)
	}
	for _, s := range o.sites {
		if err := envs.CheckSite(s); err != nil {
			return o, ui.Die("%v", err)
		}
	}
	return o, nil
}

// trySource tells a URL from a folder. host is the site a clone needs.
func trySource(s string) (clone, folder, host string, err error) {
	if strings.Contains(s, "://") {
		u, perr := url.Parse(s)
		if perr != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
			return "", "", "", ui.Die("give an https:// address without a user or port, or a folder: %q", s)
		}
		host = strings.ToLower(u.Hostname())
		if err := envs.CheckSite(host); err != nil {
			return "", "", "", ui.Die("%v", err)
		}
		return s, "", host, nil
	}
	if h, herr := os.UserHomeDir(); herr == nil {
		s = folders.Expand(h, s)
	}
	abs, err := filepath.Abs(s)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if st, serr := os.Stat(abs); err != nil || serr != nil || !st.IsDir() {
		return "", "", "", ui.Die("no such folder: %s (or give an https:// address)", s)
	}
	if home, herr := os.UserHomeDir(); abs == "/" || herr == nil && abs == home {
		return "", "", "", ui.Die("copy a project folder, not %s", abs)
	}
	return "", abs, "", nil
}

// tryAllowed are the presets and tools a stranger's project may ask for. A tool of any other name could be one
// whose install runs the publisher's scripts on this computer.
var tryAllowed = []string{"node", "python", "go", "rust", "bun", "deno", "zig", "java", "c", "ethereum", "solana",
	"pnpm", "yarn", "uv", "maven", "gradle", "ruby", "dotnet"}

// tryDebian are presets of Debian packages only. With a version, mise would install the tool with a plugin's scripts.
var tryDebian = []string{"php", "elixir"}

var tryVersion = regexp.MustCompile(`^([0-9]+(\.[0-9]+){0,2}|stable|beta|nightly(-[0-9]{4}-[0-9]{2}-[0-9]{2})?)$`)

// tryWith splits what was found into what the machine gets and what it does not.
func tryWith(found []string) (with, not []string) {
	for _, w := range found {
		name, v, has := strings.Cut(w, "@")
		if slices.Contains(tryAllowed, name) && (!has || tryVersion.MatchString(v)) || slices.Contains(tryDebian, w) {
			with = append(with, w)
		} else {
			not = append(not, w)
		}
	}
	return with, not
}

func cmdTry(args []string) error {
	o, err := parseTry(args)
	if err != nil {
		return err
	}
	clone, folder, host, err := trySource(o.source)
	if err != nil {
		return err
	}
	if host != "" {
		o.sites = append(o.sites, host)
	}
	// closing the terminal or Ctrl-C must not leave the machine behind: what runs in the terminal ends by itself,
	// and this goes on to remove it
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	base := registry.Base()
	if o.name == "" {
		last := strings.TrimSuffix(strings.TrimRight(o.source, "/"), ".git")
		if folder != "" {
			last = folder
		}
		if o.name = freeName(base, "try-"+filepath.Base(last)); o.name == "" {
			o.name = freeName(base, "try")
		}
	}
	e, err := envs.Create(base, envs.Options{Name: o.name, Try: true, Sites: o.sites, Sets: o.with, Packages: o.apt,
		Memory: o.memory, CPUs: o.cpus, Idle: 30}, os.Stdout)
	ready := false
	if e != nil {
		defer func() {
			if !ready && !o.keep {
				_ = envs.Remove(base, e)
				refreshSSHConfig()
			}
		}()
	}
	if err != nil {
		return ui.Die("%v", err)
	}
	refreshSSHConfig()
	if clone != "" {
		ui.Info("cloning %s inside", clone)
		if err := envs.CloneIn(base, e, clone, os.Stdout); err != nil {
			return ui.Die("%v", err)
		}
		tmp, err := os.MkdirTemp("", "vmgen-try-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		if err := envs.FetchProjectFiles(base, e, tmp); err != nil {
			ui.Warn("could not look at what it needs: %v", err)
		}
		tryTools(base, e, tmp)
	} else {
		ui.Info("copying %s in", folder)
		skipped, err := envs.CopyIn(base, e, folder, os.Stdout)
		if err != nil {
			return ui.Die("%v", err)
		}
		if len(skipped) > 0 {
			ui.Info("not copied: %s", clean(strings.Join(skipped[:min(len(skipped), 8)], " ")))
		}
		tryTools(base, e, folder)
	}
	ready = true
	if !atTerminal() {
		ui.OK("%s is ready: vmgen shell %s; remove it with vmgen rm %s", e.Name, e.Name, e.Name)
		return nil
	}
	ui.OK("%s is ready; the code is in %s", e.Name, e.Folder)
	if o.keep {
		ui.Info("it stays when you leave (vmgen rm %s)", e.Name)
	} else {
		ui.Info("leaving this shell removes it, with everything in it")
	}
	shellErr := tryShell(base, e, signals)
	if r := e.Refused(base); len(r) > 0 {
		ui.Info("it was refused these sites: %s", strings.Join(r, " "))
	}
	if o.keep {
		return shellErr
	}
	if err := envs.Remove(base, e); err != nil {
		return ui.Die("%v", err)
	}
	refreshSSHConfig()
	ui.OK("removed %s", e.Name)
	return nil
}

// tryShell is a shell inside that ends when the terminal goes away or vmgen is told to stop. ssh does not end by
// itself then in every case, and the machine is removed only after it.
func tryShell(base string, e *envs.Env, signals <-chan os.Signal) error {
	c := e.Login(base, true, "cd "+sh.Quote(e.Folder)+" && exec bash -l")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	// a Ctrl-C from before the shell is not meant for it
	for len(signals) > 0 {
		<-signals
	}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	for {
		select {
		case err := <-done:
			return exitCode(err)
		case s := <-signals:
			if s != syscall.SIGINT {
				_ = c.Process.Kill()
			}
		}
	}
}

// tryTools adds the presets the project's own files ask for, as far as a stranger may.
func tryTools(base string, e *envs.Env, dir string) {
	found, err := detect.Folder(dir)
	if err != nil {
		ui.Warn("could not look at what it needs: %v", err)
		return
	}
	with, not := tryWith(found.Project.With)
	not = append(not, found.Project.Services...)
	if len(not) > 0 {
		ui.Info("it also names %s: not added to a try machine", clean(strings.Join(not, " ")))
	}
	var apt []string
	for _, p := range found.Project.Apt {
		if p != "waypipe" && p != "pulseaudio" {
			apt = append(apt, p)
		}
	}
	if len(with)+len(apt) > 0 {
		ui.Info("adding %s", clean(strings.Join(slices.Concat(with, apt), " ")))
		if _, err := envs.Update(base, e, envs.Change{With: with, Apt: apt}, os.Stdout); err != nil {
			ui.Warn("could not add them: %v", err)
		}
	}
	if len(found.Project.Setup) > 0 {
		ui.Info("its setup, if you want it (not run):")
		for _, s := range found.Project.Setup {
			ui.Info("  %s", clean(s))
		}
	}
}
