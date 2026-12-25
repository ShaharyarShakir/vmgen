package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/folders"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/ui"
)

func init() {
	register(cmdNew, "new", "create")
	register(cmdLs, "ls", "list")
	register(cmdStart, "start")
	register(cmdStop, "stop")
	register(cmdShell, "shell")
	register(cmdRun, "run")
	register(cmdRm, "rm", "remove")
	register(cmdSets, "sets")
	register(cmdBase, "base")
	register(cmdProxy, "_proxy")
	register(cmdWatch, "_watch")
	register(cmdEnvAlias, "env")
	register(cmdLog, "log")
}

const newUsage = `usage: vmgen new [NAME] [FOLDER] [--with SET,TOOL...] [--apt PKG,...] [--service NAME,...] [--git] [--repo] [-p PORT,...] [-m MiB] [-c CPUS] [--idle MIN]
       vmgen new .            an environment for this folder, named after it
       vmgen new ~/code/app   an environment for that folder, named after it

  NAME          lower case letters, digits and -, up to 31 (default: from the folder's name)
  A vmgen.yaml in the project says what the machine has; what you give here is added to it, and -p, -m, -c and
  --idle win over it. --trust says yes to what the file asks of this computer (vmgen apply --help).

  FOLDER        project folder; the same path inside, also /workspace. Without one, at a terminal you search
                your projects (this folder comes first); in a script it is this folder
  -n, --name    the name, when the folder comes first
  --with        sets (vmgen sets) or any mise tool: node,rust or zig@0.13,github:owner/repo
  --apt         extra Debian packages
  --service     containers that run inside and start with the machine: postgres,redis (vmgen sets)
  --git         your git name, email and defaults inside, and your ssh agent while you are connected, so you
                can push. Keys stay here, but programs inside can use the agent during that time
  --repo        for a Git worktree: share its repository's .git too, so git works inside. Commits, branches and
                history can be written there; hooks, settings and other worktrees only read. At a terminal it
                asks (--no-repo: no)
  -p, --ports   always forward these ports from 127.0.0.1 here (a server on one of them listens on 0.0.0.0).
                Without it, any port a program inside listens on (1024-32767) is forwarded while it listens
  -m, --memory  most memory in MiB (default 2048; what it does not use goes back)
  -c, --cpus    (default 2)
  --idle        stop after this many minutes without logins or connections (default 30, 0 never)`

func cmdEnvAlias(args []string) error {
	if len(args) == 0 {
		return cmdLs(nil)
	}
	if fn, ok := native[args[0]]; ok && args[0] != "env" {
		return fn(args[1:])
	}
	return ui.Die("unknown: vmgen env %s (see: vmgen help)", args[0])
}

func load(args []string, usage string) (*envs.Env, []string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return nil, nil, ui.Die("usage: %s", usage)
	}
	var e *envs.Env
	var err error
	if looksLikeFolder(args[0]) {
		e, err = envAt(args[0])
	} else {
		e, err = envs.Load(registry.Base(), args[0])
	}
	if err != nil {
		return nil, nil, ui.Die("%v", err)
	}
	return e, args[1:], nil
}

// envAt is the environment whose project holds a folder, for "vmgen code ." and the like.
func envAt(path string) (*envs.Env, error) {
	abs, err := filepath.Abs(path)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return nil, fmt.Errorf("no such folder: %s", path)
	}
	var found *envs.Env
	for _, e := range envs.List(registry.Base()) {
		if folders.Inside(e.Folder, abs) && (found == nil || len(e.Folder) > len(found.Folder)) { // the innermost project wins
			found = e
		}
	}
	if found == nil {
		return nil, fmt.Errorf("no environment for %s (make one there: vmgen new .)", abs)
	}
	return found, nil
}

func splitList(v string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, w)
	}
	return out
}

// newOptions is the command line of new, completed by the project's vmgen.yaml and then the defaults.
func newOptions(args []string) (envs.Options, error) {
	o, trust, err := parseNew(args)
	if err != nil {
		return o, err
	}
	p, err := envs.ReadProject(o.Folder)
	if err != nil {
		return o, ui.Die("%v", err)
	}
	if p != nil {
		if err := consent(p, nil, trust); err != nil {
			return o, err
		}
		ui.Info("using %s", filepath.Join(o.Folder, envs.ProjectFile))
	}
	o.FromProject(p)
	for _, d := range []struct {
		v   *int
		def int
	}{{&o.Memory, 2048}, {&o.CPUs, 2}, {&o.Idle, 30}} {
		if *d.v == -1 {
			*d.v = d.def
		}
	}
	return o, nil
}

func parseNew(args []string) (o envs.Options, trust bool, err error) {
	o = envs.Options{Memory: -1, CPUs: -1, Idle: -1} // below zero: not given
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" {
			return o, trust, ui.Die("%s", newUsage)
		}
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if a == "--git" {
			o.Git = true
			continue
		}
		if a == "--repo" || a == "--no-repo" {
			o.Repo, o.NoRepo = a == "--repo", a == "--no-repo"
			continue
		}
		if a == "--trust" {
			trust = true
			continue
		}
		if i+1 >= len(args) {
			return o, trust, ui.Die("%s needs a value", a)
		}
		i++
		v := args[i]
		num := func() (int, error) {
			n, err := strconv.Atoi(v)
			if err != nil {
				return 0, ui.Die("%s wants a number, not %q", a, v)
			}
			return n, nil
		}
		var err error
		switch a {
		case "-n", "--name":
			o.Name = v
		case "-w", "--with", "-t", "--tools":
			o.Sets = append(o.Sets, splitList(v)...)
		case "--apt", "--packages":
			o.Packages = append(o.Packages, splitList(v)...)
		case "--service", "--services":
			o.Services = append(o.Services, splitList(v)...)
		case "-p", "--ports":
			for _, p := range splitList(v) {
				n, err := strconv.Atoi(p)
				if err != nil {
					return o, trust, ui.Die("not a port: %q", p)
				}
				o.Ports = append(o.Ports, n)
			}
		case "-m", "--memory":
			o.Memory, err = num()
		case "-c", "--cpus":
			o.CPUs, err = num()
		case "--idle":
			o.Idle, err = num()
		default:
			return o, trust, ui.Die("unknown option %s\n%s", a, newUsage)
		}
		if err != nil {
			return o, trust, err
		}
	}
	o.Folder = ""
	switch {
	case len(pos) > 2 || (len(pos) == 2 && o.Name != ""):
		return o, trust, ui.Die("%s", newUsage)
	case len(pos) == 2:
		o.Name, o.Folder = pos[0], pos[1]
	case len(pos) == 1 && looksLikeFolder(pos[0]):
		o.Folder = pos[0]
	case len(pos) == 1 && o.Name == "":
		o.Name = pos[0]
	case len(pos) == 1:
		o.Folder = pos[0]
	}
	if o.Folder == "" {
		var err error
		if o.Folder, err = pickProject(); err != nil {
			return o, trust, err
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		o.Folder = folders.Expand(h, o.Folder)
	}
	abs, err := filepath.Abs(o.Folder)
	if err != nil {
		return o, trust, err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if root := envs.ProjectRoot(abs); root != abs {
		ui.Info("%s is in the Git repository %s; the environment is for the whole repository", abs, root)
		abs = root
	}
	o.Folder = abs
	if o.Name == "" {
		if o.Name = envs.NameFor(abs); o.Name == "" {
			return o, trust, ui.Die("cannot make a name from %s; give one: vmgen new NAME %s", abs, abs)
		}
	}
	return o, trust, nil
}

// startDir is where shell and run begin inside: the folder you are in here when it is part of the
// environment's project folder (the same path inside), otherwise the project folder.
func startDir(e *envs.Env) string {
	wd, err := os.Getwd()
	if err != nil {
		return e.Folder
	}
	if r, err := filepath.EvalSymlinks(wd); err == nil {
		wd = r
	}
	if wd == e.Folder || strings.HasPrefix(wd, e.Folder+"/") {
		return wd
	}
	return e.Folder
}

// looksLikeFolder tells a path (".", "~/code/app") from a name ("myapp").
func looksLikeFolder(a string) bool {
	return a == "." || a == ".." || a == "~" || strings.ContainsRune(a, '/')
}

// shareRepo says whether a new environment gets the repository its folder is a worktree of. Without --repo or
// --no-repo it asks at a terminal, and says what to do elsewhere.
func shareRepo(folder string, yes, no bool) (bool, error) {
	if no || !yes && !envs.WorktreeOutside(folder) {
		return false, nil
	}
	repo, _, err := envs.FindRepo(folder)
	if yes {
		if err != nil {
			return false, ui.Die("%v", err)
		}
		return true, nil
	}
	if err != nil {
		ui.Info("git will not work inside: %v", err)
		return false, nil
	}
	if !atTerminal() {
		ui.Info("this is a Git worktree, so git will not work inside: its repository %s is elsewhere (--repo shares it)", clean(repo))
		return false, nil
	}
	return prompt.Confirm(fmt.Sprintf("This is a Git worktree of %s. Share that too, so git works inside? Programs inside could then damage its "+
		"branches and history, but not write its hooks or settings.", clean(repo))), nil
}

func cmdNew(args []string) error {
	o, err := newOptions(args)
	if err != nil {
		return err
	}
	if o.Repo, err = shareRepo(o.Folder, o.Repo, o.NoRepo); err != nil {
		return err
	}
	start := time.Now()
	e, err := envs.Create(registry.Base(), o, os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	refreshSSHConfig()
	if err := envs.RunSetup(registry.Base(), e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	warnAgent(e)
	ui.OK("%s is ready in %s: vmgen shell %s   (editors: vmgen code %s, vmgen zed %s)",
		e.Name, time.Since(start).Round(100*time.Millisecond), e.Name, e.Name, e.Name)
	return nil
}

func cmdLs(args []string) error {
	base := registry.Base()
	for _, a := range args {
		if a == "--json" {
			return lsJSON(base)
		}
		if strings.HasPrefix(a, "-") {
			return ui.Die("usage: vmgen ls [--json]")
		}
	}
	list := envs.List(base)
	if len(list) == 0 {
		ui.Info("no environments yet. In a project folder: vmgen new . --with node")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tWITH\tPORTS\tFOLDER")
	for _, e := range list {
		state := "stopped"
		if e.PID(base) != 0 {
			state = "running"
			// QEMU pauses a machine on a disk error, for example; say so instead of "running"
			if st := e.Status(base); st != "" && st != "running" {
				state = strings.ReplaceAll(envs.Explain(st), "NAME", e.Name)
			}
		}
		ports := e.PortList(base)
		with := strings.Join(e.Sets, ",")
		if e.Git {
			with = strings.TrimPrefix(with+",git", ",")
		}
		if with == "" {
			with = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.Name, state, with, strings.Join(ports, ","), where(e))
	}
	return w.Flush()
}

// where is the project folder of a list line.
func where(e *envs.Env) string {
	if e.Try {
		return e.Folder + " (try: only inside)"
	}
	return e.Folder
}

func cmdStart(args []string) error {
	e, _, err := load(args, "vmgen start NAME")
	if err != nil {
		return err
	}
	if err := envs.Start(registry.Base(), e, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	noteFile(e)
	return nil
}

func cmdStop(args []string) error {
	e, _, err := load(args, "vmgen stop NAME")
	if err != nil {
		return err
	}
	if err := envs.Stop(registry.Base(), e); err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("stopped %s", e.Name)
	return nil
}

// warnAgent says so now, not at the first push inside.
func warnAgent(e *envs.Env) {
	if !e.Git {
		return
	}
	if p := envs.AgentProblem(); p != "" {
		ui.Warn("%s", p)
	}
}

func cmdShell(args []string) error {
	e, _, err := load(args, "vmgen shell NAME")
	if err != nil {
		return err
	}
	base := registry.Base()
	if err := envs.Start(base, e, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	warnAgent(e)
	noteFile(e)
	c := e.Login(base, true, "cd "+sh.Quote(startDir(e))+" && exec bash -l")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return exitCode(c.Run())
}

func cmdRun(args []string) error {
	e, rest, err := load(args, "vmgen run NAME -- COMMAND")
	if err != nil {
		return err
	}
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return ui.Die("usage: vmgen run NAME -- COMMAND")
	}
	base := registry.Base()
	if err := envs.Start(base, e, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	// like ssh: the words are joined and run by bash in the project folder
	remote := "cd " + sh.Quote(startDir(e)) + " && exec bash -lc " + sh.Quote(strings.Join(rest, " "))
	c := e.Login(base, ui.IsTerminal(), remote)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return exitCode(c.Run())
}

func exitCode(err error) error {
	if err == nil {
		return nil
	}
	if x, ok := err.(interface{ ExitCode() int }); ok && x.ExitCode() > 0 {
		return &ui.Fatal{Code: x.ExitCode()}
	}
	return err
}

func cmdRm(args []string) error {
	yes := false
	var names []string
	for _, a := range args {
		if a == "-y" || a == "--yes" {
			yes = true
		} else {
			names = append(names, a)
		}
	}
	if len(names) == 0 {
		return ui.Die("usage: vmgen rm [-y] NAME...")
	}
	base := registry.Base()
	for _, n := range names {
		e, err := envs.Load(base, n)
		if err != nil {
			return ui.Die("%v", err)
		}
		stays := "the folder " + e.Folder + " stays"
		if e.Try {
			stays = "the code in it goes too"
		}
		if !yes && !prompt.Confirm(fmt.Sprintf("delete %s and its disk? (%s)", n, stays)) {
			continue
		}
		if err := envs.Remove(base, e); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("removed %s", n)
	}
	refreshSSHConfig()
	return nil
}

func cmdSets(args []string) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, n := range envs.SetNames() {
		fmt.Fprintf(w, "%s\t%s\n", n, envs.Sets[n].About)
	}
	fmt.Fprintln(w, "\nServices (--service):\t")
	for _, n := range envs.ServiceNames() {
		fmt.Fprintf(w, "%s\t%s\n", n, envs.Services[n].About)
	}
	_ = w.Flush()
	fmt.Println("\nAnything else is a mise tool name: --with zig@0.13,terraform,github:owner/repo (see: mise registry)")
	return nil
}

func cmdBase(args []string) error {
	envs.Refresh = len(args) > 0 && args[0] == "--refresh"
	key, err := envs.EnsureBase(registry.Base(), os.Stdout)
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("base disk %s is ready", key)
	return nil
}

func cmdProxy(args []string) error {
	if len(args) != 1 {
		return ui.Die("usage: vmgen _proxy NAME (used by ssh)")
	}
	e, err := envs.Load(registry.Base(), args[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	return envs.Proxy(registry.Base(), e)
}

func cmdWatch(args []string) error {
	if len(args) != 1 {
		return ui.Die("usage: vmgen _watch NAME (started with the machine)")
	}
	e, err := envs.Load(registry.Base(), args[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	return envs.Watch(registry.Base(), e)
}

var escapes = regexp.MustCompile("\x1b(\\[[0-9;?!]*[a-zA-Z]|\\][^\x07\x1b]*(\x07|\x1b\\\\)|[()][A-Z0-9]|[=>])")

// cmdLog prints the end of an environment's serial console (its boot messages), without terminal escapes.
func cmdLog(args []string) error {
	e, rest, err := load(args, "vmgen log NAME [LINES|start]")
	if err != nil {
		return err
	}
	if len(rest) == 1 && rest[0] == "start" {
		if e.PID(registry.Base()) == 0 {
			return ui.Die("%s is stopped", e.Name)
		}
		c := e.SSH(registry.Base(), false, "sudo journalctl -b --no-pager -o short-precise -n 100 -u 'vmgen-start-*'")
		c.Stdin, c.Stdout, c.Stderr = nil, os.Stdout, os.Stderr
		return exitCode(c.Run())
	}
	n := 40
	if len(rest) > 0 {
		if n, err = strconv.Atoi(rest[0]); err != nil || n < 1 {
			return ui.Die("usage: vmgen log NAME [LINES|start]")
		}
	}
	b, err := os.ReadFile(e.ConsoleLog(registry.Base()))
	if err != nil {
		return ui.Die("%s has no console log yet", e.Name)
	}
	text := strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1 // what is left of control sequences, and carriage returns
		}
		return r
	}, escapes.ReplaceAllString(string(b), ""))
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	fmt.Println(strings.Join(lines, "\n"))
	return nil
}
