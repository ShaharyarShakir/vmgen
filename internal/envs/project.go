package envs

// vmgen.yaml says what a project's machine has; vmgen.lock the exact versions, so everyone gets the same.
// Both are in the project folder, which programs inside the machine can write and strangers can send you.
// So: they are read as data only, never through a link, and what would open this computer to the machine
// or run something here needs a yes first (Project.Asks).

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

const (
	ProjectFile = "vmgen.yaml"
	LockFile    = "vmgen.lock"
)

// words is a list in YAML that may also be written as one value.
type words []string

func (w *words) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*w = nil
		if n.Tag != "!!null" {
			*w = words{n.Value}
		}
		return nil
	}
	return n.Decode((*[]string)(w))
}

// Project is vmgen.yaml.
type Project struct {
	With       words             `yaml:"with,omitempty,flow"`
	Apt        words             `yaml:"apt,omitempty,flow"`
	Services   words             `yaml:"services,omitempty,flow"`
	Ports      []int             `yaml:"ports,omitempty,flow"`
	Allow      []int             `yaml:"allow,omitempty,flow"`
	Memory     int               `yaml:"memory,omitempty"`
	CPUs       int               `yaml:"cpus,omitempty"`
	Idle       *int              `yaml:"idle,omitempty"`
	Env        map[string]string `yaml:"env,omitempty"`
	Setup      words             `yaml:"setup,omitempty"`
	Start      words             `yaml:"start,omitempty"`
	Extensions words             `yaml:"extensions,omitempty"`
}

var (
	varRE       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	extensionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*\.[A-Za-z0-9][A-Za-z0-9._-]*(@[A-Za-z0-9.-]+)?$`)
	ownVars     = []string{"PATH", "HOME", "USER", "SHELL", "LOGNAME"}
)

// readFile reads a project's file. A program inside may have put a link or a pipe there: neither is followed.
func readFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%s is a link; vmgen reads only a plain file there", path)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a plain file", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err == nil && len(b) > 1<<20 {
		err = fmt.Errorf("%s is larger than 1 MB", path)
	}
	return b, err
}

// decode is strict: a misspelled key is an error, not a setting that silently does nothing.
func decode(path string, b []byte, v any) error {
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		msg := strings.TrimPrefix(err.Error(), "yaml: ")
		msg = strings.TrimSpace(strings.TrimPrefix(msg, "unmarshal errors:"))
		msg = strings.ReplaceAll(msg, " not found in type envs.Project", " is not a setting of "+ProjectFile)
		// the text can come from a stranger: no control characters on the terminal
		msg = strings.Map(func(r rune) rune {
			if r < 32 || r == 127 {
				return ' '
			}
			return r
		}, msg)
		return fmt.Errorf("%s: %s", filepath.Base(path), msg)
	}
	return nil
}

// ReadProject reads a folder's vmgen.yaml; nil when there is none.
func ReadProject(folder string) (*Project, error) {
	path := filepath.Join(folder, ProjectFile)
	b, err := readFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := &Project{}
	if err := decode(path, b, p); err != nil {
		return nil, err
	}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("%s: %w", ProjectFile, err)
	}
	return p, nil
}

// Check covers what Options.check does not see.
func (p *Project) Check() error {
	if err := checkAllowed(p.Allow); err != nil {
		return err
	}
	for _, n := range p.Allow {
		if slices.Contains(p.Ports, n) {
			return fmt.Errorf("port %d is in both ports and allow, which go opposite ways", n)
		}
	}
	for k, v := range p.Env {
		if !varRE.MatchString(k) || slices.Contains(ownVars, k) {
			return fmt.Errorf("env: %q cannot be set", k)
		}
		if !plainValue(v) {
			return fmt.Errorf("env: %s has a quote, $, ` or \\ in it, which vmgen does not pass on", k)
		}
	}
	for _, c := range slices.Concat(p.Setup, p.Start) {
		if strings.TrimSpace(c) == "" || strings.ContainsRune(c, 0) {
			return fmt.Errorf("an empty command in setup or start")
		}
	}
	for _, x := range p.Extensions {
		if !extensionRE.MatchString(x) {
			return fmt.Errorf("not a VS Code extension: %q (want PUBLISHER.NAME)", x)
		}
	}
	return nil
}

// Asks lists what the file wants that needs a yes, because it reaches out of the machine. have is the machine
// as it is, or nil: what it has already is not asked again.
func (p *Project) Asks(have *Env) ([]string, error) {
	if have == nil {
		have = &Env{}
	}
	with, err := expand(p.With)
	if err != nil {
		return nil, err
	}
	want := &Env{Sets: p.items(), Packages: union(with.Packages, p.Apt)}
	var out []string
	for _, port := range union(nil, p.Allow) {
		if !slices.Contains(have.Allow, port) {
			out = append(out, fmt.Sprintf("reach port %d of this computer's localhost", port))
		}
	}
	if want.GPU() && !have.GPU() {
		out = append(out, "use this computer's graphics driver")
	}
	if want.GUI() && !have.GUI() {
		out = append(out, "open windows on your desktop, and use its clipboard")
	}
	if want.Mic() && !have.Mic() {
		out = append(out, "record from your microphone")
	}
	for _, w := range want.Sets {
		// mise's own names are looked after by mise; others can be anyone's, and installing runs on this computer
		if _, preset := Sets[w]; !preset && strings.ContainsAny(w, ":/") && !slices.Contains(have.Tools, withVersion(w)) {
			out = append(out, fmt.Sprintf("install %q on this computer (not from mise's own list)", w))
		}
	}
	return out, nil
}

func (p *Project) items() []string {
	var out []string
	for _, w := range p.With {
		out = union(out, splitWords(w))
	}
	return out
}

func splitWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func withVersion(spec string) string {
	if !strings.Contains(spec, "@") {
		spec += "@latest"
	}
	return spec
}

// onto makes the environment what the file says. What the file does not mention of ports, memory, CPUs and
// the idle time stays; its lists are whole. Git is yours, not the project's, so it is never in the file.
func (p *Project) onto(e *Env) error {
	with, err := expand(p.With)
	if err != nil {
		return err
	}
	e.Sets, e.Tools = p.items(), with.Tools
	e.Packages = union(slices.Clone(with.Packages), p.Apt)
	e.Services = union(slices.Clone(with.Services), p.Services)
	e.Vars, e.Setup, e.Start, e.Extensions = maps.Clone(p.Env), p.Setup, p.Start, p.Extensions
	e.Allow = slices.Clone(p.Allow)
	if p.Ports != nil {
		e.Ports = p.Ports
	}
	if p.Memory != 0 {
		e.Memory = p.Memory
	}
	if p.CPUs != 0 {
		e.CPUs = p.CPUs
	}
	if p.Idle != nil {
		e.Idle = *p.Idle
	}
	return nil
}

// projectOf is the file a machine would be made from. A preset of your own is written out, as others do not
// have it.
func projectOf(e *Env) *Project {
	own, _ := mustBuiltin()
	p := &Project{Ports: e.Ports, Allow: e.Allow, Memory: e.Memory, CPUs: e.CPUs, Idle: &e.Idle, Env: e.Vars,
		Setup: e.Setup, Start: e.Start, Extensions: e.Extensions}
	for _, s := range e.Sets {
		b, builtin := own[s]
		if mine, preset := Sets[s]; preset && (!builtin || !slices.Equal(b.Tools, mine.Tools) ||
			!slices.Equal(b.Packages, mine.Packages) || !slices.Equal(b.Services, mine.Services)) {
			p.With = union(p.With, mine.Tools)
			continue
		}
		p.With = union(p.With, []string{s})
	}
	with, err := expand(p.With)
	if a, b := slices.Sorted(slices.Values(with.Tools)), slices.Sorted(slices.Values(e.Tools)); err != nil || !slices.Equal(a, b) {
		// a tool was taken out of a preset: name the tools, and of the presets only what is more than tools
		p.With = slices.Clone(e.Tools)
		if e.GPU() {
			p.With = append(p.With, "gpu")
		}
		with, _ = expand(p.With)
	}
	if e.GPU() && !slices.ContainsFunc(p.With, func(w string) bool { return own[w].GPU }) {
		p.With = append(p.With, "gpu")
		with, _ = expand(p.With)
	}
	left := func(all, not []string) (out []string) {
		for _, x := range all {
			if !slices.Contains(not, x) {
				out = append(out, x)
			}
		}
		return out
	}
	p.Services = left(e.Services, with.Services)
	if len(e.Services) > 0 {
		with.Packages = union(with.Packages, Sets["containers"].Packages)
	}
	p.Apt = left(e.Packages, with.Packages)
	return p
}

// Lock is vmgen.lock.
type Lock struct {
	Version  int                 `yaml:"version"`
	Tools    map[string]LockTool `yaml:"tools,omitempty"`    // by what was asked for: node@22
	Services map[string]string   `yaml:"services,omitempty"` // IMAGE@sha256:...
}

// LockTool is the version a request meant, and the checksum of its download for each platform.
type LockTool struct {
	Version   string            `yaml:"version"`
	Checksums map[string]string `yaml:"checksums,omitempty"`
}

const platform = "linux-x64"

var (
	versionRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	checksumRE = regexp.MustCompile(`^[a-z0-9]+:[0-9a-f]{32,128}$`)
	pinnedRE   = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/:-]*@sha256:[0-9a-f]{64}$`)
)

// readLock reads a folder's vmgen.lock; an empty one when there is none.
func readLock(folder string) (*Lock, error) {
	path := filepath.Join(folder, LockFile)
	l := &Lock{Version: 1}
	b, err := readFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if bytes.Contains(b, []byte("\n<<<<<<< ")) {
		return nil, fmt.Errorf("%s has a merge conflict: take either side, then vmgen apply", LockFile)
	}
	if err := decode(path, b, l); err != nil {
		return nil, err
	}
	if l.Version != 1 {
		return nil, fmt.Errorf("%s is of a newer vmgen (version %d)", LockFile, l.Version)
	}
	for spec, t := range l.Tools {
		if !specRE.MatchString(spec) || !versionRE.MatchString(t.Version) {
			return nil, fmt.Errorf("%s: not a tool and version: %q %q", LockFile, spec, t.Version)
		}
		for _, s := range t.Checksums {
			if !checksumRE.MatchString(s) {
				return nil, fmt.Errorf("%s: not a checksum: %q", LockFile, s)
			}
		}
	}
	for n, i := range l.Services {
		if !pinnedRE.MatchString(i) {
			return nil, fmt.Errorf("%s: %s: not an image with a sha256: %q", LockFile, n, i)
		}
	}
	return l, nil
}

// onto takes the versions the lock has for what the environment asks for. Anything else is found out new.
func (l *Lock) onto(e *Env) {
	e.Pins, e.Images = map[string]string{}, map[string]string{}
	for _, t := range e.Tools {
		if x, ok := l.Tools[t]; ok {
			e.Pins[t] = x.Version
		}
	}
	for _, s := range e.Services {
		// a lock for another image, or another release of it, does not count
		if i := l.Services[s]; strings.HasPrefix(i, Services[s].Image+"@") {
			e.Images[s] = i
		}
	}
}

// verify compares the lock's checksums with those of the downloads now. The publisher may not change a
// version after it was locked. What the lock says is never where a tool is downloaded from.
func (l *Lock) verify(e *Env, sums map[string]string) error {
	for _, t := range e.Tools {
		want, name := l.Tools[t].Checksums[platform], toolName(t)
		if got := sums[name+"@"+e.Pins[t]]; e.Pins[t] == l.Tools[t].Version && want != "" && got != "" && got != want {
			return fmt.Errorf("%s %s is not what %s was made with: its checksum is %s, not %s. If you trust the new one: vmgen upgrade",
				name, e.Pins[t], LockFile, got, want)
		}
	}
	return nil
}

func lockOf(e *Env, sums map[string]string) *Lock {
	l := &Lock{Version: 1, Tools: map[string]LockTool{}, Services: maps.Clone(e.Images)}
	for _, t := range e.Tools {
		v := e.Pins[t]
		if v == "" {
			continue
		}
		x := LockTool{Version: v}
		if s := sums[toolName(t)+"@"+v]; s != "" {
			x.Checksums = map[string]string{platform: s}
		}
		l.Tools[t] = x
	}
	return l
}

// keepSums keeps a checksum the old lock had when it could not be looked up now, and other platforms' ones.
func (l *Lock) keepSums(old *Lock) {
	for t, x := range l.Tools {
		o := old.Tools[t]
		if o.Version != x.Version {
			continue
		}
		sums := maps.Clone(o.Checksums)
		if sums == nil {
			sums = map[string]string{}
		}
		maps.Copy(sums, x.Checksums)
		if len(sums) > 0 {
			x.Checksums = sums
			l.Tools[t] = x
		}
	}
}

// writeProject writes a file into the project folder, unless it says that already. The rename replaces a link
// a program inside may have put there, and does not write through it.
func writeProject(folder, name, head string, v any) error {
	var b bytes.Buffer
	b.WriteString(head)
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeText(folder, name, b.Bytes())
}

func writeText(folder, name string, text []byte) error {
	path := filepath.Join(folder, name)
	if old, err := readFile(path); err == nil && bytes.Equal(old, text) {
		return nil
	}
	if err := writeAtomic(path, text); err != nil {
		return err
	}
	return os.Chmod(path, 0o644)
}

// WriteProject writes a new vmgen.yaml, with comments on top.
func WriteProject(folder string, p *Project, comments []string) error {
	head := projectHead
	for _, c := range comments {
		head += "# " + strings.NewReplacer("\n", " ", "\r", " ").Replace(c) + "\n"
	}
	if len(p.items()) == 0 && len(p.Services) == 0 && len(p.Setup) == 0 {
		// an empty project would be written as {}
		return writeText(folder, ProjectFile, []byte(head+"with: []\n"))
	}
	return writeProject(folder, ProjectFile, head, p)
}

const (
	projectHead = "# This project's development machine: vmgen new . makes it, vmgen apply brings it up to date.\n"
	lockHead    = "# Written by vmgen: the exact versions behind vmgen.yaml. Commit it. vmgen upgrade takes newer ones.\n"
)

// projectSum marks which vmgen.yaml and vmgen.lock a machine was made from.
func projectSum(folder string) string {
	h := sha256.New()
	for _, n := range []string{ProjectFile, LockFile} {
		b, err := readFile(filepath.Join(folder, n))
		if err != nil && n == ProjectFile {
			return ""
		}
		fmt.Fprintf(h, "%d\n%s", len(b), b)
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:16]
}

// FileChanged reports whether the project's vmgen.yaml or lock is not what the machine was made from.
func (e *Env) FileChanged() bool {
	if e.Try {
		return false // its files are only inside, and are not asked
	}
	s := projectSum(e.Folder)
	return s != "" && s != e.FileSum
}
