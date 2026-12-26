package cli

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/hostdeps"
	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

// The scripts only ask "vmgen _complete WORD..." and hand the answer to their shell, so what is offered is
// decided here and an installed script does not go out of date.
var (
	//go:embed completion/vmgen.bash
	bashCompletion string
	//go:embed completion/vmgen.zsh
	zshCompletion string
	//go:embed completion/vmgen.fish
	fishCompletion string
)

func init() {
	register(cmdCompletion, "completion")
	register(cmdComplete, "_complete")
}

const completionUsage = `usage: vmgen completion bash|zsh|fish

  Prints the completion script for a shell. To turn it on:
  bash   in ~/.bashrc:  source <(vmgen completion bash)
  zsh    in ~/.zshrc, after compinit:  source <(vmgen completion zsh)
  fish   vmgen completion fish > ~/.config/fish/completions/vmgen.fish
  The Nix package installs them itself.`

func cmdCompletion(args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "bash":
			fmt.Print(bashCompletion)
			return nil
		case "zsh":
			fmt.Print(zshCompletion)
			return nil
		case "fish":
			fmt.Print(fishCompletion)
			return nil
		}
	}
	return ui.Die("%s", completionUsage)
}

// cmdComplete is `vmgen _complete WORD...`: the words after "vmgen" up to the cursor, the last one being
// completed (it may be empty). It prints one "word<TAB>description" per line, or only ":dirs" or ":files" when
// the shell should complete paths. It runs at every press of TAB: it changes no environment, starts no machine, uses
// no network, and says nothing when something is wrong.
func cmdComplete(args []string) error {
	defer func() { _ = recover() }()
	base := registry.Base()
	_ = envs.LoadUser(base)
	list, paths := complete(base, args)
	if paths != "" {
		fmt.Println(paths)
		return nil
	}
	for _, c := range list {
		fmt.Println(c.word + "\t" + c.about)
	}
	return nil
}

type candidate struct{ word, about string }

const (
	dirs  = ":dirs"
	files = ":files"
)

// what a place on the command line takes
type kind int

const (
	nothing    kind = iota
	aCommand        // vmgen's commands
	anEnv           // an environment, by name or by a folder of its project
	anEnvName       // only by name
	aDir            // a folder here
	aLabel          // a snapshot of the environment named before
	aLog            // what log takes after the name
	aShell          // for completion
	aSet            // presets and tools, a comma list
	aService        // services, a comma list
	aPart           // what the environment has and --without takes out, a comma list
	aToolsVerb      // the subcommands of tools
	aCacheVerb      // the subcommand of cache
	aPreset         // presets, one per word
	aSide           // for cp: a file here, or NAME: for one in an environment
)

// spec is what a command takes: one kind for each place, and the options worth offering.
type spec struct {
	args  []kind
	more  bool // the last of args repeats
	flags []string
}

var newFlags = []string{"--name", "--with", "--apt", "--service", "--git", "--repo", "--no-repo", "--ports", "--memory", "--cpus", "--idle", "--trust"}

// specs are the commands known here. A command that is not listed gets what its line in the help says (fromHelp).
var specs = map[string]spec{
	"new":        {args: []kind{aDir, aDir}, flags: newFlags},
	"clone":      {args: []kind{anEnv, aDir}, flags: []string{"--name", "--git", "--repo", "--no-repo"}},
	"up":         {args: []kind{aDir}, flags: []string{"-y", "--git", "--repo", "--trust", "--code", "--zed", "--no-shell"}},
	"try":        {args: []kind{aDir}, flags: []string{"--with", "--apt", "--allow-site", "--keep", "--name", "--memory", "--cpus"}},
	"ls":         {flags: []string{"--json"}},
	"info":       {args: []kind{anEnv}, flags: []string{"--json"}},
	"stats":      {args: []kind{anEnv}, flags: []string{"--json"}},
	"ui":         {},
	"sets":       {},
	"help":       {},
	"search":     {},
	"shell":      {args: []kind{anEnv}},
	"cp":         {args: []kind{aSide}, more: true, flags: []string{"--force"}},
	"start":      {args: []kind{anEnv}},
	"stop":       {args: []kind{anEnv}},
	"run":        {args: []kind{anEnv}},
	"log":        {args: []kind{anEnv, aLog}},
	"rm":         {args: []kind{anEnvName}, more: true, flags: []string{"-y"}},
	"snap":       {args: []kind{anEnv}},
	"snaps":      {args: []kind{anEnv}},
	"restore":    {args: []kind{anEnv, aLabel}, flags: []string{"-y"}},
	"snap-rm":    {args: []kind{anEnv, aLabel}, more: true},
	"set":        {args: []kind{anEnv}, flags: []string{"--with", "--without", "--apt", "--service", "--git", "--repo", "--ports", "--memory", "--cpus", "--idle", "--restart"}},
	"apply":      {args: []kind{anEnv}, flags: []string{"--restart", "--trust"}},
	"save":       {args: []kind{anEnv}, flags: []string{"--force"}},
	"upgrade":    {args: []kind{anEnv}, flags: []string{"--restart"}},
	"allow":      {args: []kind{anEnv}, flags: []string{"--remove", "--site", "--remove-site"}},
	"code":       {args: []kind{anEnv, aDir}},
	"zed":        {args: []kind{anEnv, aDir}},
	"connect":    {args: []kind{nothing, nothing}, flags: []string{"--agent", "--remove"}},
	"ssh-config": {flags: []string{"--install", "--remove", "--print"}},
	"tray":       {flags: []string{"--install", "--remove"}},
	"tools":      {args: []kind{aToolsVerb}},
	"cache":      {args: []kind{aCacheVerb}, flags: []string{"-y"}},
	"base":       {flags: []string{"--refresh"}},
	"doctor":     {flags: []string{"--keep", "--presets"}},
	"reset":      {flags: []string{"-y", "--keep-downloads"}},
	"completion": {args: []kind{aShell}},
}

// abouts are for commands whose line in the help says too little on its own.
var abouts = map[string]string{
	"new":     "make an environment for a project folder",
	"start":   "start an environment",
	"stop":    "stop an environment",
	"restore": "put its disk back to a snapshot",
	"ui":      "the full-screen dashboard",
	"help":    "every command",
}

// valueFlags are the options that take the next word.
var valueFlags = map[string]kind{
	"-w": aSet, "--with": aSet, "-t": aSet, "--tools": aSet, "--without": aPart,
	"--service": aService, "--services": aService, "--apt": nothing, "--packages": nothing,
	"-n": nothing, "--name": nothing, "-p": nothing, "--ports": nothing, "-m": nothing, "--memory": nothing,
	"-c": nothing, "--cpus": nothing, "--idle": nothing, "--allow-site": nothing,
}

// safeWord is what may be offered: a shell puts it on the command line as it is.
var safeWord = regexp.MustCompile(`^[A-Za-z0-9-][A-Za-z0-9@:/._+-]*$`)

// complete gives what fits the last of words, or dirs or files.
func complete(base string, words []string) ([]candidate, string) {
	if len(words) == 0 {
		words = []string{""}
	}
	if len(words) > 1 && words[0] == "env" { // "vmgen env start" is "vmgen start"
		words = words[1:]
	}
	cur := words[len(words)-1]
	if strings.ContainsFunc(cur, func(r rune) bool { return r < ' ' || r == 127 }) {
		return nil, ""
	}
	if len(words) == 1 {
		if strings.HasPrefix(cur, "-") {
			return fit(plain("--help", "--on", "--version"), cur), ""
		}
		return fit(commands(), cur), ""
	}
	// --on HOST COMMAND: the server's command names; its machines and folders are not asked for at a press of TAB
	if words[0] == "--on" {
		if len(words) == 3 && !strings.HasPrefix(cur, "-") {
			return fit(commands(), cur), ""
		}
		return nil, ""
	}
	cmd := words[0]
	if a := aliases[cmd]; a != "" {
		cmd = a
	}
	if _, ok := native[cmd]; !ok || strings.HasPrefix(cmd, "_") {
		return nil, ""
	}
	s, known := specs[cmd]
	other := ""
	if !known {
		s, other = fromHelp(UsageText, cmd)
	}

	var pos, given []string
	value, wantsValue := nothing, false
	for _, w := range words[1 : len(words)-1] {
		switch k, takes := valueFlags[w]; {
		case wantsValue:
			wantsValue = false
		case w == "--":
			return nil, "" // what follows is not vmgen's
		case takes:
			value, wantsValue = k, true
			given = append(given, w)
		case strings.HasPrefix(w, "-"):
			given = append(given, w)
		default:
			pos = append(pos, w)
		}
	}
	at := place{base: base, pos: pos, cur: cur}
	if wantsValue {
		return at.values(value)
	}
	if cmd == "run" && len(pos) > 0 { // a command inside, which only the machine knows
		if len(pos) == 1 && len(given) == 0 {
			return fit(plain("--"), cur), ""
		}
		return nil, ""
	}
	flags := slices.DeleteFunc(plain(s.flags...), func(c candidate) bool { return slices.Contains(given, c.word) })
	if strings.HasPrefix(cur, "-") {
		return fit(flags, cur), ""
	}
	k := nothing
	switch {
	case len(pos) < len(s.args):
		k = s.args[len(pos)]
	case s.more:
		k = s.args[len(s.args)-1]
	case cmd == "tools" && len(pos) > 0 && pos[0] == "add":
		k = aSet
	case cmd == "tools" && len(pos) > 0 && pos[0] == "rm":
		return fit(plain(installed(base)...), cur), ""
	case cmd == "doctor" && slices.Contains(given, "--presets"):
		k = aPreset
	case len(s.args) == 0 && len(pos) == 0 && other == "": // only options: show them without a "-"
		return fit(flags, cur), ""
	}
	list, paths := at.values(k)
	if len(list) == 0 && paths == "" {
		paths = other
	}
	return list, paths
}

// place is where on the command line a word is completed.
type place struct {
	base string
	pos  []string // the words before it that are not options
	cur  string
}

func (p place) values(k kind) ([]candidate, string) {
	switch k {
	case anEnv, anEnvName:
		if k == anEnv && (looksLikeFolder(p.cur) || strings.HasPrefix(p.cur, "~")) {
			return nil, dirs
		}
		var list []candidate
		for _, e := range envs.List(p.base) {
			if slices.Contains(p.pos, e.Name) {
				continue
			}
			state := "stopped"
			if e.PID(p.base) != 0 {
				state = "running"
			}
			list = append(list, candidate{e.Name, state + ", " + where(e)})
		}
		return fit(list, p.cur), ""
	case aDir:
		return nil, dirs
	case aSide:
		if strings.Contains(p.cur, ":") { // a path inside, which only the machine knows
			return nil, ""
		}
		var list []candidate
		for _, e := range envs.List(p.base) {
			list = append(list, candidate{e.Name + ":", "in " + where(e)})
		}
		if list = fit(list, p.cur); p.cur == "" || len(list) == 0 {
			return nil, files
		}
		return list, ""
	case aLabel:
		return fit(p.labels(), p.cur), ""
	case aLog:
		return fit([]candidate{{"start", "output of the project's start commands"}}, p.cur), ""
	case aShell:
		return fit(plain("bash", "zsh", "fish"), p.cur), ""
	case aToolsVerb:
		return fit(plain("ls", "add", "rm", "update", "prune", "caches"), p.cur), ""
	case aCacheVerb:
		return fit(plain("prune"), p.cur), ""
	case aPreset:
		return fit(presets(), p.cur), ""
	case aSet:
		return p.list(func(typed string) []candidate {
			l := append(presets(), plain(installed(p.base)...)...)
			if typed != "" { // about a thousand names: not for an empty word
				l = append(l, miseTools()...)
			}
			return l
		})
	case aService:
		return p.list(func(string) []candidate {
			var l []candidate
			for _, n := range envs.ServiceNames() {
				l = append(l, candidate{n, envs.Services[n].About})
			}
			return l
		})
	case aPart:
		return p.list(func(string) []candidate { return p.parts() })
	}
	return nil, ""
}

// list completes the last item of a comma list, without the ones that are in it.
func (p place) list(items func(typed string) []candidate) ([]candidate, string) {
	head, typed := "", p.cur
	if i := strings.LastIndex(p.cur, ","); i >= 0 {
		head, typed = p.cur[:i+1], p.cur[i+1:]
	}
	have := splitList(head)
	var out []candidate
	for _, c := range fit(items(typed), typed) {
		if !slices.Contains(have, c.word) {
			out = append(out, candidate{head + c.word, c.about})
		}
	}
	return out, ""
}

// env is the environment named first on the command line, or nil.
func (p place) env() *envs.Env {
	if len(p.pos) == 0 {
		return nil
	}
	e, _, err := load(p.pos, "")
	if err != nil {
		return nil
	}
	return e
}

func (p place) labels() []candidate {
	e := p.env()
	if e == nil {
		return nil
	}
	findPrograms()
	snaps, err := envs.Snapshots(p.base, e)
	if err != nil {
		return nil
	}
	var out []candidate
	for _, s := range snaps {
		if !slices.Contains(p.pos[1:], s.Name) {
			out = append(out, candidate{s.Name, s.Date.Format("2006-01-02 15:04")})
		}
	}
	return out
}

// parts are what "set --without" can take out of the environment.
func (p place) parts() []candidate {
	e := p.env()
	if e == nil {
		return nil
	}
	var out []candidate
	for _, n := range e.Sets {
		out = append(out, candidate{n, envs.Sets[n].About})
	}
	for _, n := range e.Services {
		out = append(out, candidate{n, "service"})
	}
	if e.Git {
		out = append(out, candidate{"git", "your git settings and ssh agent"})
	}
	if e.Repo != "" {
		out = append(out, candidate{"repo", "the repository of this Git worktree"})
	}
	return append(out, plain(e.Tools...)...)
}

// fit keeps what starts with typed and is safe to offer, each word once.
func fit(list []candidate, typed string) []candidate {
	var out []candidate
	seen := map[string]bool{}
	for _, c := range list {
		if seen[c.word] || !strings.HasPrefix(c.word, typed) || !safeWord.MatchString(c.word) {
			continue
		}
		seen[c.word] = true
		c.about = clean(c.about) // folders and the user's own preset files are in it
		out = append(out, c)
	}
	return out
}

func plain(words ...string) []candidate {
	var out []candidate
	for _, w := range words {
		out = append(out, candidate{word: w})
	}
	return out
}

func commands() []candidate {
	out := []candidate{{"version", "print the version"}}
	for n := range native {
		if strings.HasPrefix(n, "_") || aliases[n] != "" || n == "env" { // env: the old spelling
			continue
		}
		about := abouts[n]
		if about == "" {
			about = helpFor(UsageText, n).about
		}
		out = append(out, candidate{n, about})
	}
	slices.SortFunc(out, func(a, b candidate) int { return strings.Compare(a.word, b.word) })
	return out
}

func presets() []candidate {
	var out []candidate
	for _, n := range envs.SetNames() {
		out = append(out, candidate{n, envs.Sets[n].About})
	}
	return out
}

// installed are the tools in the shared store.
func installed(base string) []string {
	ents, _ := os.ReadDir(filepath.Join(toolchain.ToolsDir(base), "installs"))
	var out []string
	for _, e := range ents {
		// a tool from elsewhere (github-owner-repo) is not known to mise by its folder's name
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.Contains(e.Name(), "-") {
			out = append(out, e.Name())
		}
	}
	return out
}

// findPrograms puts qemu-img and mise on PATH when they are at hand. nixenv.Ensure could fetch them, which a
// press of TAB must not do.
func findPrograms() {
	hostdeps.AddToolsToPath()
	_ = os.Setenv("PATH", strings.Join(append(nixenv.CachedDirs(), os.Getenv("PATH")), ":"))
}

// miseTools are the tools mise has names for (its built-in list). toolchain.MiseCmd may download mise, so not that.
func miseTools() []candidate {
	findPrograms()
	bin, err := exec.LookPath("mise")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, bin, "registry")
	c.Dir = "/" // the folder you are in may have a mise.toml of its own
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	own := filepath.Join(cache, "vmgen", "mise-names") // mise leaves small files even here: not in the shared store
	c.Env = append(os.Environ(), "MISE_OFFLINE=1", "MISE_DATA_DIR="+own, "MISE_CONFIG_DIR="+own, "MISE_CACHE_DIR="+own, "MISE_STATE_DIR="+own)
	b, err := c.Output()
	if err != nil {
		return nil
	}
	var out []candidate
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 {
			out = append(out, candidate{f[0], f[1]})
		}
	}
	return out
}

type helpLine struct{ args, about string }

// helpFor finds a command in the help: "vmgen start | stop NAME       what it does".
func helpFor(text, cmd string) helpLine {
	var h helpLine
	found := false
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		l, ok := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(l), "usage: "), "vmgen ")
		if !ok {
			continue
		}
		use, about, _ := strings.Cut(l, "  ")
		names, args, _ := strings.Cut(strings.ReplaceAll(use, " | ", "|"), " ")
		if !slices.Contains(strings.Split(names, "|"), cmd) {
			continue
		}
		if !found {
			h.args, found = args, true
		}
		if about = strings.TrimSpace(about); about == "" && i+1 < len(lines) {
			if next := strings.TrimSpace(lines[i+1]); !strings.HasPrefix(next, "vmgen ") {
				about = next // a long usage has it on the next line
			}
		}
		if about != "" {
			if i := strings.IndexAny(about, ":;,("); i > 0 {
				about = about[:i]
			}
			h.about = strings.TrimSpace(about)
			return h
		}
	}
	return h
}

var (
	envPlace  = regexp.MustCompile(`\b(NAME|SRC|ENV)\b`)
	filePlace = regexp.MustCompile(`\b(PATH|FILE|FOLDER|SRC|DST|DEST)\b`)
	helpFlag  = regexp.MustCompile(`(?:^|[\s\[|])(--?[a-z][a-z-]*)`)
)

// fromHelp makes a spec for a command specs does not have, from its line in the help: environments where it
// says NAME, files here where it says PATH, and its options.
func fromHelp(text, cmd string) (spec, string) {
	var s spec
	h := helpFor(text, cmd)
	if envPlace.MatchString(h.args) {
		s.args, s.more = []kind{anEnvName}, true
	}
	for _, m := range helpFlag.FindAllStringSubmatch(h.args, -1) {
		s.flags = append(s.flags, m[1])
	}
	if filePlace.MatchString(h.args) {
		return s, files
	}
	return s, ""
}
