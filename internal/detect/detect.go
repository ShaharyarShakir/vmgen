// Package detect reads a project folder and proposes a vmgen.yaml for it: which tools its files ask for, which
// services its compose file runs, and what its devcontainer.json says. It only reads files, runs nothing, and
// cannot be led out of the folder by a link. What it takes from a file is checked by a pattern first, as the
// project may be a stranger's.
package detect

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"

	"vmgen/internal/envs"
	"vmgen/internal/sh"
)

// Found is the proposal.
type Found struct {
	Project envs.Project
	Why     [][2]string // what, and the file that says so
	Notes   []string    // what the project has that is not carried over
	tools   []tool
}

type tool struct{ name, version, why string }

type finder struct {
	*Found
	root *os.Root
	dirs []string // "." and the folders below that hold a project of their own
}

var version = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)

// Folder looks at a project.
func Folder(dir string) (*Found, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f := &finder{Found: &Found{}, root: root}
	f.findDirs()
	for _, d := range f.dirs {
		f.node(d)
		f.python(d)
		f.rust(d)
		f.others(d)
	}
	f.versionFiles()
	for _, n := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		if f.compose(n) {
			break
		}
	}
	f.devcontainer()
	// of a tool named twice the last version counts, so the presets go before what the project says itself
	bundle := func(t tool) bool { return t.version == "" && len(envs.Sets[t.name].Tools) > 1 }
	slices.SortStableFunc(f.tools, func(a, b tool) int {
		switch {
		case bundle(a) == bundle(b):
			return 0
		case bundle(a):
			return -1
		}
		return 1
	})
	why := [][2]string{}
	for _, t := range f.tools {
		s := t.name
		if t.version != "" {
			s += "@" + t.version
		}
		f.Project.With = append(f.Project.With, s)
		why = append(why, [2]string{s, t.why})
	}
	f.Why = append(why, f.Why...)
	return f.Found, nil
}

// read returns a plain file's text, or "". os.Root refuses links that lead out of the project.
func (f *finder) read(name string) string {
	h, err := f.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer h.Close()
	if st, err := h.Stat(); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(h, 1<<20))
	return string(b)
}

func (f *finder) has(name string) bool {
	st, err := f.root.Stat(name)
	return err == nil && st.Mode().IsRegular()
}

var markers = []string{"package.json", "go.mod", "Cargo.toml", "pyproject.toml", "requirements.txt", "build.zig",
	"CMakeLists.txt", "meson.build", "pom.xml", "build.gradle", "build.gradle.kts", "foundry.toml", "Anchor.toml"}

var skipDirs = []string{"node_modules", "target", "vendor", "dist", "build", "venv", "third_party", "testdata",
	"examples", "example", "docs", "test", "tests", "fixtures"}

// maxDirs is how many projects a folder may hold to count as one. Above it, it is a collection of projects,
// and a machine with the tools of all of them is not what anyone wants.
const maxDirs = 6

func (f *finder) findDirs() {
	f.dirs = []string{"."}
	var below []string
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		h, err := f.root.Open(d)
		if err != nil {
			return
		}
		list, _ := h.ReadDir(2000)
		h.Close()
		sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
		for _, x := range list {
			n := x.Name()
			if !x.IsDir() || strings.HasPrefix(n, ".") || slices.Contains(skipDirs, n) {
				continue
			}
			p := path.Join(d, n)
			if slices.ContainsFunc(markers, func(m string) bool { return f.has(path.Join(p, m)) }) {
				below = append(below, p)
			}
			if depth < 2 {
				walk(p, depth+1)
			}
		}
	}
	walk(".", 1)
	if len(below) > maxDirs {
		f.note("it holds %d projects in folders below; only the top folder was looked at", len(below))
		return
	}
	f.dirs = append(f.dirs, below...)
}

func (f *finder) note(format string, a ...any) {
	if n := fmt.Sprintf(format, a...); !slices.Contains(f.Notes, n) {
		f.Notes = append(f.Notes, n)
	}
}

// tool adds a tool. The first file to name a version decides it; with over, this one does.
func (f *finder) tool(name, v, why string, over bool) {
	for i, t := range f.tools {
		if t.name == name {
			if v != "" && (t.version == "" || over) {
				f.tools[i].version, f.tools[i].why = v, why
			}
			return
		}
	}
	f.tools = append(f.tools, tool{name, v, why})
}

func (f *finder) setup(dir, cmd, why string) {
	if dir != "." {
		cmd = "cd " + sh.Quote(dir) + " && " + cmd
	}
	f.Project.Setup = append(f.Project.Setup, cmd)
	f.Why = append(f.Why, [2]string{"setup: " + cmd, why})
}

var number = regexp.MustCompile(`[0-9]+(\.[0-9]+){0,2}`)

// atLeast turns a range into a version: the default when the range allows it, otherwise the range's first number.
// major is how many parts of a version pick a release line: 1 for Node.js (22), 2 for Python (3.12).
func atLeast(rng, def string, parts int) string {
	n := number.FindString(rng)
	if n == "" {
		return def
	}
	p := strings.Split(n, ".")
	line := strings.Join(p[:min(len(p), parts)], ".")
	r := strings.TrimSpace(rng)
	if strings.HasPrefix(r, ">") && !strings.Contains(r, "<") && !newer(line, def) {
		return def
	}
	if len(p) < parts {
		return def
	}
	return line
}

func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

const nodeDefault, pythonDefault = "22", "3.12"

var packageManager = regexp.MustCompile(`^(pnpm|yarn|bun)@([0-9]+\.[0-9]+\.[0-9]+)`)

func (f *finder) node(d string) {
	file := path.Join(d, "package.json")
	text := f.read(file)
	if text == "" {
		return
	}
	var p struct {
		PackageManager string `json:"packageManager"`
		Engines        struct {
			Node string `json:"node"`
		} `json:"engines"`
		Workspaces any `json:"workspaces"`
	}
	_ = json.Unmarshal([]byte(text), &p)
	v := nodeDefault
	if p.Engines.Node != "" {
		v = atLeast(p.Engines.Node, nodeDefault, 1)
	}
	f.tool("node", v, file, false)
	// a folder below without a lock of its own belongs to the workspace at the top
	manager, mv, why := "", "", file
	if m := packageManager.FindStringSubmatch(p.PackageManager); m != nil {
		manager, mv = m[1], m[2]
	}
	for _, l := range [][2]string{{"pnpm-lock.yaml", "pnpm"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"yarn.lock", "yarn"}, {"package-lock.json", "npm"}} {
		if f.has(path.Join(d, l[0])) {
			if manager == "" {
				manager, why = l[1], path.Join(d, l[0])
			}
			break
		}
	}
	if manager == "" {
		if d != "." {
			return
		}
		manager = "npm"
	}
	if manager != "npm" {
		f.tool(manager, mv, why, false)
	}
	install := manager + " install"
	if manager == "npm" && f.has(path.Join(d, "package-lock.json")) {
		install = "npm ci"
	}
	// your node_modules, if there are any, stay as they are
	f.setup(d, "[ -d node_modules ] || "+install, why)
}

var requiresPython = regexp.MustCompile(`(?m)^\s*requires-python\s*=\s*["']([^"'\n]+)["']`)

func (f *finder) python(d string) {
	project, reqs := path.Join(d, "pyproject.toml"), path.Join(d, "requirements.txt")
	text := f.read(project)
	if text == "" && !f.has(reqs) {
		return
	}
	v, why := pythonDefault, project
	if text == "" {
		why = reqs
	}
	if m := requiresPython.FindStringSubmatch(text); m != nil {
		v = atLeast(m[1], pythonDefault, 2)
	}
	if own := strings.TrimSpace(f.read(path.Join(d, ".python-version"))); version.MatchString(own) {
		v, why = own, path.Join(d, ".python-version")
	}
	f.tool("python", v, why, false)
	f.tool("uv", "", why, false)
	if st, err := f.root.Stat(path.Join(d, ".venv")); err == nil && st.IsDir() {
		f.note("%s was made on this computer; if it does not work inside, delete it and run setup again", path.Join(d, ".venv"))
	}
	switch {
	case f.has(path.Join(d, "uv.lock")):
		f.setup(d, "[ -d .venv ] || uv sync", path.Join(d, "uv.lock"))
	case f.has(reqs):
		f.setup(d, "[ -d .venv ] || { uv venv && uv pip install -r requirements.txt; }", reqs)
	}
}

var (
	rustChannel = regexp.MustCompile(`(?m)^\s*channel\s*=\s*["']([^"'\n]+)["']`)
	rustVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+(\.[0-9]+)?|nightly(-[0-9]{4}-[0-9]{2}-[0-9]{2})?|beta|stable)$`)
	gpuiDep     = regexp.MustCompile(`(?m)^\s*gpui\s*(=|\.)`)
)

func (f *finder) rust(d string) {
	cargo := path.Join(d, "Cargo.toml")
	if !f.has(cargo) {
		return
	}
	text := f.read(cargo)
	switch {
	case f.has(path.Join(d, "tauri.conf.json")):
		f.tool("tauri", "", path.Join(d, "tauri.conf.json"), false)
	case gpuiDep.MatchString(text):
		f.tool("gpui", "", cargo, false)
	}
	f.tool("rust", "", cargo, false)
	for _, n := range []string{"rust-toolchain.toml", "rust-toolchain"} {
		text := f.read(path.Join(d, n))
		c := strings.TrimSpace(text)
		if m := rustChannel.FindStringSubmatch(text); m != nil {
			c = m[1]
		}
		if rustVersion.MatchString(c) && c != "stable" {
			f.tool("rust", c, path.Join(d, n), false)
		}
	}
}

var zigMinimum = regexp.MustCompile(`(?m)^\s*\.minimum_zig_version\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"`)

func (f *finder) others(d string) {
	at := func(n string) string { return path.Join(d, n) }
	for _, x := range [][2]string{{"go.mod", "go"}, {"build.zig", "zig"}, {"CMakeLists.txt", "c"}, {"meson.build", "c"},
		{"pom.xml", "java"}, {"build.gradle", "java"}, {"build.gradle.kts", "java"}, {"foundry.toml", "ethereum"}, {"Anchor.toml", "solana"}} {
		if f.has(at(x[0])) {
			f.tool(x[1], "", at(x[0]), false)
		}
	}
	if m := zigMinimum.FindStringSubmatch(f.read(at("build.zig.zon"))); m != nil {
		f.tool("zig", m[1], at("build.zig.zon"), false)
	}
	if f.has(at("pom.xml")) && !f.has(at("mvnw")) {
		f.tool("maven", "", at("pom.xml"), false)
	}
	if (f.has(at("build.gradle")) || f.has(at("build.gradle.kts"))) && !f.has(at("gradlew")) {
		f.tool("gradle", "", at("build.gradle"), false)
	}
	for _, x := range [][2]string{{"Gemfile", "Ruby"}, {"composer.json", "PHP"}} {
		if f.has(at(x[0])) {
			f.note("%s: vmgen has no preset for %s; add what it needs under apt", at(x[0]), x[1])
		}
	}
}

var (
	miseTools = regexp.MustCompile(`(?ms)^\[tools\]\s*$(.*?)(^\[|\z)`)
	miseLine  = regexp.MustCompile(`(?m)^\s*"?([a-z][a-z0-9_-]*)"?\s*=\s*["']([0-9][A-Za-z0-9.+-]*|latest|lts)["']`)
	toolLine  = regexp.MustCompile(`(?m)^([a-z][a-z0-9_-]*)[ \t]+([0-9][A-Za-z0-9.+-]*)`)
	otherName = map[string]string{"nodejs": "node", "golang": "go"}
)

// versionFiles: files whose only purpose is to say a version win over what other files allow.
func (f *finder) versionFiles() {
	for _, n := range []string{".node-version", ".nvmrc"} {
		if v := strings.TrimPrefix(strings.TrimSpace(f.read(n)), "v"); version.MatchString(v) {
			f.tool("node", v, n, true)
		}
	}
	add := func(file string, found [][]string) {
		for _, m := range found {
			name := m[1]
			if o := otherName[name]; o != "" {
				name = o
			}
			f.tool(name, m[2], file, true)
		}
	}
	add(".tool-versions", toolLine.FindAllStringSubmatch(f.read(".tool-versions"), -1))
	for _, n := range []string{".mise.toml", "mise.toml"} {
		if m := miseTools.FindStringSubmatch(f.read(n)); m != nil {
			add(n, miseLine.FindAllStringSubmatch(m[1], -1))
		}
	}
}

// known are the images vmgen has a service for.
var known = map[string]string{"postgres": "postgres", "redis": "redis", "mariadb": "mariadb", "mongo": "mongodb",
	"mysql": "mysql", "rabbitmq": "rabbitmq", "nats": "nats", "axllent/mailpit": "mailpit",
	"getmeili/meilisearch": "meilisearch", "rustfs/rustfs": "rustfs", "minio/minio": "rustfs", "quay.io/minio/minio": "rustfs"}

var plainImage = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]*$`)

// compose takes the services vmgen has of a compose file. The rest of it is the project itself, or needs containers.
func (f *finder) compose(file string) bool {
	text := f.read(file)
	if text == "" {
		return false
	}
	var c struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(text), &c); err != nil {
		f.note("%s could not be read", file)
		return true
	}
	names := make([]string, 0, len(c.Services))
	for n := range c.Services {
		names = append(names, n)
	}
	sort.Strings(names)
	var not []string
	for _, n := range names {
		image := c.Services[n].Image
		if image == "" {
			continue // built from the project
		}
		if !plainImage.MatchString(image) {
			not = append(not, strconv.QuoteToASCII(n))
			continue
		}
		whole := strings.TrimPrefix(strings.TrimPrefix(strings.SplitN(image, "@", 2)[0], "docker.io/"), "library/")
		name, tag, _ := strings.Cut(whole, ":")
		s := known[name]
		if s == "" {
			not = append(not, image)
			continue
		}
		if !slices.Contains(f.Project.Services, s) {
			if err := envs.CheckServices(append(slices.Clone(f.Project.Services), s)); err != nil {
				f.note("%s also runs %s, which is left out: %v", file, image, err)
				continue
			}
			f.Project.Services = append(f.Project.Services, s)
			f.Why = append(f.Why, [2]string{s, file})
			f.note("%s runs as %s here (%s has %s); check the user, password and version your project expects",
				s, envs.Services[s].About, file, strings.TrimSuffix(name+":"+tag, ":"))
		}
	}
	if len(not) > 0 {
		f.note("%s also runs %s: vmgen has no service for it (write one, or use Podman: with containers)", file, strings.Join(not, ", "))
	}
	return true
}
