// Package envs makes development environments: each is a small Debian VM (QEMU microvm) with its own disk
// on top of a shared base disk, the project folder mounted at the same path as on this computer, and
// tools from the shared mise store at /opt/vmgen-tools.
package envs

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Env is one environment. It is stored as env.json in its folder.
type Env struct {
	Name     string   `json:"name"`
	Folder   string   `json:"folder"`             // project folder on this computer, same path inside
	Sets     []string `json:"sets,omitempty"`     // what was asked for, for display
	Tools    []string `json:"tools,omitempty"`    // mise specs from the shared store
	Packages []string `json:"packages,omitempty"` // extra Debian packages
	Services []string `json:"services,omitempty"` // containers that run inside
	Ports    []int    `json:"ports,omitempty"`    // forwarded from this computer's 127.0.0.1
	Allow    []int    `json:"allow,omitempty"`    // this computer's localhost ports it may reach
	Git      bool     `json:"git,omitempty"`      // your git settings and, while connected, your ssh agent
	Repo     string   `json:"repo,omitempty"`     // the .git folder it is a worktree of, shared too (repo.go)
	Worktree string   `json:"worktree,omitempty"` // its name there
	Keys     []string `json:"keys,omitempty"`     // public keys of computers connected to it (remote.go)
	Try      bool     `json:"try,omitempty"`      // for code you do not trust (try.go); Folder is only inside
	Sites    []string `json:"sites,omitempty"`    // of a try machine: sites it reaches beyond TrySites

	Pins       map[string]string `json:"pins,omitempty"`   // the exact version of each of Tools
	Images     map[string]string `json:"images,omitempty"` // the exact image of a service (from vmgen.lock)
	Vars       map[string]string `json:"vars,omitempty"`   // the project's own variables
	Setup      []string          `json:"setup,omitempty"`  // commands run once, after it is made
	SetupDone  string            `json:"setup_done,omitempty"`
	Start      []string          `json:"start,omitempty"` // commands run in the background at every start
	Extensions []string          `json:"extensions,omitempty"`
	FileSum    string            `json:"file_sum,omitempty"` // the vmgen.yaml and lock it was made from

	Memory  int       `json:"memory"` // MiB; unused memory goes back to this computer
	CPUs    int       `json:"cpus"`
	Idle    int       `json:"idle"` // minutes without logins or connections before it stops; 0 never
	Base    string    `json:"base"` // key of the base disk under it
	Created time.Time `json:"created"`

	noRepo bool // the repository cannot be shared at this start
}

var (
	nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	specRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@:/._+-]*$`)
	pkgRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)
)

// ValidName reports whether s can name an environment (also its host name).
func ValidName(s string) bool { return nameRE.MatchString(s) }

// ProjectRoot is the folder an environment is made for: the top of the Git repository the folder is in,
// so "vmgen new ." in a subfolder gives the whole repository, or the folder itself outside a repository.
// A repository at the home folder or / (dotfiles) does not count: vmgen refuses those as project folders.
func ProjectRoot(folder string) string {
	abs, err := filepath.Abs(folder)
	if err != nil {
		return folder
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	out, err := exec.Command("git", "-C", abs, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return abs
	}
	root := strings.TrimSpace(string(out))
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	home, _ := os.UserHomeDir()
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	if root == "" || root == "/" || root == home || !filepath.IsAbs(root) {
		return abs
	}
	return root
}

// NameFor makes an environment name from a folder's last part: "My_App.v2" becomes "my-app-v2".
// It returns "" when nothing usable is left.
func NameFor(folder string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(filepath.Base(folder)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9' && b.Len() > 0:
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	n := b.String()
	if len(n) > 31 {
		n = n[:31]
	}
	n = strings.TrimRight(n, "-")
	if !ValidName(n) {
		return ""
	}
	return n
}

// Dir is where environments live: $BASE/envs.
func Dir(base string) string { return filepath.Join(base, "envs") }

func (e *Env) dir(base string) string { return filepath.Join(Dir(base), e.Name) }

// Disk is the environment's own disk: only what differs from the base.
func (e *Env) Disk(base string) string { return filepath.Join(e.dir(base), "disk.qcow2") }

// ConsoleLog is the machine's serial console of the last boot.
func (e *Env) ConsoleLog(base string) string { return filepath.Join(e.dir(base), "console.log") }

func (e *Env) guestDir(base string) string { return filepath.Join(e.dir(base), "guest") }

// Load reads one environment.
func Load(base, name string) (*Env, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("not an environment name: %q", name)
	}
	b, err := os.ReadFile(filepath.Join(Dir(base), name, "env.json"))
	if err != nil {
		return nil, fmt.Errorf("no environment %q (see: vmgen ls)", name)
	}
	e := &Env{}
	if err := json.Unmarshal(b, e); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	e.unique() // older versions could store the same thing twice
	return e, nil
}

// unique keeps the first of what a list has more than once.
func (e *Env) unique() {
	for _, l := range []*[]string{&e.Sets, &e.Tools, &e.Packages, &e.Services} {
		*l = union(nil, *l)
	}
	e.Ports, e.Allow = union(nil, e.Ports), union(nil, e.Allow)
}

func (e *Env) save(base string) error {
	b, _ := json.MarshalIndent(e, "", "  ")
	p := filepath.Join(e.dir(base), "env.json")
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// List returns every environment, by name.
func List(base string) []*Env {
	files, _ := filepath.Glob(filepath.Join(Dir(base), "*", "env.json"))
	var out []*Env
	for _, f := range files {
		if e, err := Load(base, filepath.Base(filepath.Dir(f))); err == nil {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// runDir holds the sockets of a running environment. Socket paths are limited to 108 bytes, so it is
// under $XDG_RUNTIME_DIR, not $VMGEN_HOME.
func (e *Env) runDir() string {
	d := os.Getenv("XDG_RUNTIME_DIR")
	if d == "" {
		d = filepath.Join(os.TempDir(), "vmgen-"+strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(d, "vmgen", e.Name)
}

// PID returns the QEMU process of a running environment, or 0.
func (e *Env) PID(base string) int {
	b, err := os.ReadFile(filepath.Join(e.dir(base), "pid"))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 0 {
		return 0
	}
	// a pid file can outlive a reboot, so the process must be the one using this disk
	cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !strings.Contains(string(cmd), e.Disk(base)) {
		return 0
	}
	return pid
}

// SSHPort is the 127.0.0.1 port of a running environment's ssh, or 0.
func (e *Env) SSHPort(base string) int {
	if e.PID(base) == 0 {
		return 0
	}
	b, _ := os.ReadFile(filepath.Join(e.dir(base), "port"))
	p, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return p
}

// Options are what `vmgen new` asks for.
type Options struct {
	Name     string
	Folder   string
	Sets     []string // names from Sets, or mise specs
	Packages []string
	Services []string
	Ports    []int
	Git      bool
	Repo     bool // Folder is a Git worktree: share its repository
	NoRepo   bool // said no to that, so do not ask
	Memory   int
	CPUs     int
	Idle     int
	Allow    []int
	Try      bool
	Sites    []string
	Project  *Project // the vmgen.yaml it is made from; its lists come before those above
}

// check validates everything that reaches a script or a command line.
func (o *Options) check() error {
	if !ValidName(o.Name) {
		return fmt.Errorf("name %q: small letters, digits and -, starting with a letter, at most 31", o.Name)
	}
	for _, p := range o.Packages {
		if !pkgRE.MatchString(p) {
			return fmt.Errorf("not a Debian package name: %q", p)
		}
	}
	if err := checkServices(o.Services); err != nil {
		return err
	}
	for _, p := range o.Ports {
		if p < 1024 || p > 65535 {
			return fmt.Errorf("port %d: use 1024 to 65535", p)
		}
	}
	if o.Memory < 512 || o.Memory > 65536 {
		return fmt.Errorf("memory %d MiB: use 512 to 65536", o.Memory)
	}
	if o.CPUs < 1 || o.CPUs > 64 {
		return fmt.Errorf("cpus %d: use 1 to 64", o.CPUs)
	}
	if o.Idle < 0 {
		return fmt.Errorf("idle minutes cannot be negative")
	}
	return nil
}

// Usable reports whether a folder can be a project folder.
func Usable(f string) bool { _, err := projectFolder(f); return err == nil }

// projectFolder resolves the folder and refuses ones that would hand the machine too much.
func projectFolder(f string) (string, error) {
	abs, err := filepath.Abs(f)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("no such folder: %s", abs)
	}
	home, _ := os.UserHomeDir()
	if abs == "/" || abs == home || !strings.HasPrefix(abs, "/") {
		return "", fmt.Errorf("pick a project folder, not %s: the machine can write everything in it", abs)
	}
	// these words end up in a script line and an fstab-like mount; keep them plain
	if strings.ContainsAny(abs, "\n\"'`$\\") {
		return "", fmt.Errorf("folder path has characters vmgen does not pass into the machine: %s", abs)
	}
	return abs, nil
}
