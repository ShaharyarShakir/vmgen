package cli

import (
	"context"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdCp, "cp", "copy") }

const cpUsage = `usage: vmgen cp [--force] SRC... DST

  Copy files and folders between this computer and a machine. NAME:PATH is a path in the machine NAME; the other
  side is here. It starts the machine when it is stopped.

  vmgen cp notes.txt web:              into the project folder of web
  vmgen cp ~/data web:/tmp/data        a folder, whole
  vmgen cp try-repo:dist/app.js .      out of a try machine
  vmgen cp web:/var/log/a.log web:/etc/hosts ./here

  Paths inside start in the project folder; ~/ is your home there. When DST is a folder, the copy goes into it under
  its own name; otherwise DST is the new name. A file here called a:b is ./a:b.
  Modes and times are kept, setuid is not. A link you name is followed; one in a folder is copied as a link, and
  coming out only when it stays in that folder.
  A file that exists is replaced only with --force. A folder that exists is never added to.

  What comes out of a try machine is still a stranger's: look before you run it, or use git in it.`

// cpSide splits NAME:PATH. A path of this computer has name "".
func cpSide(a string) (name, p string) {
	if n, rest, ok := strings.Cut(a, ":"); ok && envs.ValidName(n) {
		return n, rest
	}
	return "", a
}

type cpPlan struct {
	machine string
	out     bool // from the machine to here
	force   bool
	srcs    []string
	dst     string
}

func parseCp(args []string) (p cpPlan, err error) {
	var sides []string
	for i, a := range args {
		if a == "--" {
			sides = append(sides, args[i+1:]...)
			break
		}
		switch {
		case a == "-f" || a == "--force":
			p.force = true
		case a == "-r" || a == "-R" || a == "-a" || a == "-p": // what cp needs for what this always does
		case strings.HasPrefix(a, "-"):
			return p, ui.Die("%s", cpUsage)
		default:
			sides = append(sides, a)
		}
	}
	if len(sides) < 2 {
		return p, ui.Die("%s", cpUsage)
	}
	for _, s := range sides {
		if s == "" {
			return p, ui.Die("an empty path")
		}
	}
	last := len(sides) - 1
	to, dst := cpSide(sides[last])
	p.machine, p.dst = to, dst
	for i, s := range sides[:last] {
		from, src := cpSide(s)
		switch {
		case from != "" && to != "":
			return p, ui.Die("one side must be on this computer: copy it here first, then into %s", to)
		case from == "" && to == "":
			return p, ui.Die("neither side is in a machine: write NAME:PATH for the one that is")
		case i > 0 && from != p.machine && to == "":
			return p, ui.Die("copy from one machine at a time")
		case from != "":
			p.machine, p.out = from, true
		}
		p.srcs = append(p.srcs, src)
	}
	return p, nil
}

// cpNames are the names the sources get in a folder: the last part of what you typed.
func cpNames(paths []string) ([]string, error) {
	var names []string
	seen := map[string]bool{}
	for _, p := range paths {
		n := path.Base(p)
		if n == "/" || n == "." || n == ".." {
			return nil, ui.Die("cannot copy %s whole", p)
		}
		if seen[n] {
			return nil, ui.Die("two of these are called %s", n)
		}
		seen[n] = true
		names = append(names, n)
	}
	return names, nil
}

func cmdCp(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		return ui.Die("%s", cpUsage)
	}
	p, err := parseCp(args)
	if err != nil {
		return err
	}
	base := registry.Base()
	e, err := envs.Load(base, p.machine)
	if err != nil {
		return ui.Die("%v; a file here with a colon in its name is written ./%s:...", err, p.machine)
	}
	// look at this computer's side first: starting a machine for nothing takes seconds
	srcs := make([]string, len(p.srcs))
	for i, s := range p.srcs {
		if p.out {
			srcs[i], err = e.MachinePath(s)
		} else {
			srcs[i], err = filepath.Abs(s)
		}
		if err != nil {
			return ui.Die("%v", err)
		}
		if p.out {
			continue
		}
		if st, err := os.Stat(s); os.IsNotExist(err) {
			return ui.Die("no such file or folder here: %s", s)
		} else if err != nil {
			return ui.Die("%v", err)
		} else if !st.IsDir() && !st.Mode().IsRegular() {
			return ui.Die("%s is not a file or a folder", s)
		}
	}
	names, err := cpNames(srcs)
	if err != nil {
		return err
	}
	var dir string
	var as []string
	if p.out {
		dir, as, err = envs.CopyTarget(p.dst, names, p.force)
	} else {
		dir, err = e.MachinePath(p.dst)
	}
	if err != nil {
		return ui.Die("%v", err)
	}
	if err := envs.Start(base, e, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	// Ctrl-C ends the copy, which then removes what is half done here
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if !p.out {
		done, err := envs.CopyTo(ctx, base, e, srcs, names, dir, strings.HasSuffix(p.dst, "/"), p.force)
		return cpDone(ctx, done, err, e.Name+":"+dir)
	}
	for i, src := range srcs {
		done, err := envs.CopyOut(ctx, base, e, src, dir, as[i], p.force)
		if err := cpDone(ctx, done, err, filepath.Join(dir, as[i])); err != nil {
			return err
		}
	}
	return nil
}

// cpDone tells what was copied. Names and messages can be a machine's own, so they are cleaned.
func cpDone(ctx context.Context, c envs.Copied, err error, to string) error {
	if len(c.Left) > 0 {
		ui.Warn("not copied: %s", clean(strings.Join(c.Left, ", ")))
		if c.More > 0 {
			ui.Warn("and %d more", c.More)
		}
	}
	if c.Unset > 0 {
		ui.Warn("the mode or time of %d could not be set there", c.Unset)
	}
	if ctx.Err() != nil {
		return &ui.Fatal{Msg: "stopped", Code: 130}
	}
	if err != nil {
		return ui.Die("%s", clean(err.Error()))
	}
	files := "files"
	if c.Files == 1 {
		files = "file"
	}
	ui.OK("copied %d %s (%s) to %s", c.Files, files, formatBytes(c.Bytes), clean(to))
	return nil
}
