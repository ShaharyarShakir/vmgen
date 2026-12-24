package detect

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/sh"
)

type devcontainer struct {
	Image  string `json:"image"`
	Docker string `json:"dockerFile"`
	Build  struct {
		Dockerfile string `json:"dockerfile"`
	} `json:"build"`
	Compose      any                       `json:"dockerComposeFile"`
	Features     map[string]any            `json:"features"`
	ForwardPorts []any                     `json:"forwardPorts"`
	ContainerEnv map[string]any            `json:"containerEnv"`
	RemoteEnv    map[string]any            `json:"remoteEnv"`
	Extensions   []string                  `json:"extensions"` // where old files have them
	Custom       map[string]map[string]any `json:"customizations"`
	Mounts       []any                     `json:"mounts"`
	RunArgs      []string                  `json:"runArgs"`
	Privileged   bool                      `json:"privileged"`

	Initialize any `json:"initializeCommand"`
	OnCreate   any `json:"onCreateCommand"`
	Update     any `json:"updateContentCommand"`
	PostCreate any `json:"postCreateCommand"`
	PostStart  any `json:"postStartCommand"`
	PostAttach any `json:"postAttachCommand"`
}

// features by the last part of their address. "" is one that needs nothing here.
var features = map[string]string{"node": "node", "python": "python", "go": "go", "rust": "rust", "java": "java", "uv": "uv",
	"bun": "bun", "deno": "deno", "dotnet": "dotnet", "ruby": "ruby", "php": "php", "github-cli": "gh", "terraform": "terraform", "aws-cli": "awscli",
	"zig": "zig", "pnpm": "pnpm", "common-utils": "", "git": "", "sshd": ""}

// images by name in mcr.microsoft.com/devcontainers and on Docker Hub.
var images = map[string]string{"typescript-node": "node", "javascript-node": "node", "node": "node", "python": "python",
	"go": "go", "golang": "go", "rust": "rust", "java": "java", "openjdk": "java", "dotnet": "dotnet", "ruby": "ruby", "php": "php", "elixir": "elixir", "cpp": "c", "bun": "bun"}

var (
	imageVersion = regexp.MustCompile(`^(?:dev-)?(?:[0-9]+-)?([0-9]+(?:\.[0-9]+){0,2})(?:-[a-z][a-z0-9.-]*)?$`)
	fromLine     = regexp.MustCompile(`(?mi)^\s*FROM\s+(?:--\S+\s+)?(\S+)`)
	aptInstall   = regexp.MustCompile(`apt(?:-get)?\s+(?:-\S+\s+)*install\s+([^&;|]*)`)
	debName      = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	workspaces   = regexp.MustCompile(`\$\{(containerWorkspaceFolder|localWorkspaceFolder)\}`)
)

func (f *finder) devcontainer() {
	file := ".devcontainer/devcontainer.json"
	text := f.read(file)
	if text == "" {
		file = ".devcontainer.json"
		text = f.read(file)
	}
	if text == "" {
		return
	}
	var c devcontainer
	if err := json.Unmarshal(plainJSON(text), &c); err != nil {
		f.note("%s could not be read", file)
		return
	}
	f.image(c.Image, file)
	docker := c.Build.Dockerfile
	if docker == "" {
		docker = c.Docker
	}
	if docker != "" {
		f.dockerfile(path.Join(path.Dir(file), docker))
	}
	for _, n := range list(c.Compose) {
		f.compose(path.Join(path.Dir(file), n))
	}
	f.features(c.Features, file)
	for _, p := range c.ForwardPorts {
		// ports up to 32767 come through by themselves while something listens
		if n, ok := p.(float64); ok && n > 32767 && n <= 65535 {
			f.Project.Ports = append(f.Project.Ports, int(n))
		}
	}
	f.env(c.ContainerEnv, file)
	f.env(c.RemoteEnv, file)
	ext := c.Extensions
	if v := c.Custom["vscode"]["extensions"]; v != nil {
		ext = append(ext, list(v)...)
	}
	for _, x := range ext {
		if (&envs.Project{Extensions: []string{x}}).Check() == nil && !slices.Contains(f.Project.Extensions, x) {
			f.Project.Extensions = append(f.Project.Extensions, x)
		}
	}
	if n := len(f.Project.Extensions); n > 0 {
		f.Why = append(f.Why, [2]string{"extensions: " + strings.Join(f.Project.Extensions, " "), file})
	}
	f.commands(c, file)
	if len(c.Mounts) > 0 {
		f.note("%s mounts folders of your computer; only the project folder is there inside", file)
	}
	if c.Privileged || len(c.RunArgs) > 0 {
		f.note("%s passes options to Docker (privileged, runArgs), which mean nothing here", file)
	}
	if c.Initialize != nil {
		f.note("%s has an initializeCommand, which runs on your computer; vmgen does not run it", file)
	}
	if c.PostAttach != nil {
		f.note("%s has a postAttachCommand, which vmgen does not run", file)
	}
}

func (f *finder) image(image, file string) {
	if image == "" || !plainImage.MatchString(image) {
		return
	}
	name, tag, _ := strings.Cut(path.Base(image), ":")
	t, ok := images[name]
	if !ok {
		if name != "base" && name != "debian" && name != "ubuntu" && name != "universal" {
			f.note("%s uses the image %s, which vmgen does not know; add its tools under with or apt", file, image)
		}
		return
	}
	v := ""
	if m := imageVersion.FindStringSubmatch(tag); m != nil && t != "c" && t != "rust" {
		v = m[1]
	}
	if v == "" && t == "node" {
		v = nodeDefault
		f.tool(t, v, file, false)
		return
	}
	f.tool(t, v, file, true)
}

// dockerfile takes the base image. What it installs is listed, not taken: package names of another Debian or
// Ubuntu may not exist here, and one wrong name would fail the machine.
func (f *finder) dockerfile(name string) {
	text := f.read(name)
	if text == "" {
		return
	}
	if m := fromLine.FindAllStringSubmatch(text, -1); len(m) > 0 {
		f.image(m[len(m)-1][1], name)
	}
	var pkgs []string
	for _, m := range aptInstall.FindAllStringSubmatch(strings.ReplaceAll(text, "\\\n", " "), -1) {
		for _, w := range strings.Fields(strings.SplitN(m[1], "\n", 2)[0]) {
			if debName.MatchString(w) && !slices.Contains(pkgs, w) {
				pkgs = append(pkgs, w)
			}
		}
	}
	if len(pkgs) > 0 {
		f.note("%s installs %s; add what you need under apt", name, strings.Join(pkgs, " "))
	} else {
		f.note("%s is not run; add what it installs under apt", name)
	}
}

func (f *finder) features(all map[string]any, file string) {
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var not []string
	for _, k := range keys {
		name, _, _ := strings.Cut(path.Base(k), ":")
		t, ok := features[name]
		if !ok {
			if plainImage.MatchString(k) {
				not = append(not, name)
			}
			continue
		}
		if t == "" {
			continue
		}
		v := ""
		if o, ok := all[k].(map[string]any); ok {
			v, _ = o["version"].(string)
		} else {
			v, _ = all[k].(string)
		}
		if !version.MatchString(v) {
			v = ""
		}
		f.tool(t, v, file, v != "")
		if t == "python" {
			f.tool("uv", "", file, false)
		}
	}
	if len(not) > 0 {
		f.note("%s has features vmgen does not know: %s", file, strings.Join(not, ", "))
	}
}

func (f *finder) env(vars map[string]any, file string) {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, ok := vars[k].(string)
		if !ok {
			continue // null takes a variable away
		}
		v = workspaces.ReplaceAllString(v, "/workspace")
		one := map[string]string{k: v}
		switch {
		case k == "SSH_AUTH_SOCK":
			f.note("%s passes your ssh agent in; vmgen does that with --git", file)
		case (&envs.Project{Env: one}).Check() != nil:
			f.note("%s sets %q to something vmgen does not pass on", file, k)
		default:
			if f.Project.Env == nil {
				f.Project.Env = map[string]string{}
			}
			f.Project.Env[k] = v
			f.Why = append(f.Why, [2]string{"env: " + k, file})
		}
	}
}

func (f *finder) commands(c devcontainer, file string) {
	var setup, start []string
	for _, x := range []any{c.OnCreate, c.Update, c.PostCreate} {
		for _, cmd := range commandLines(x) {
			// left in the background by a setup command, it would be gone after the first stop
			if s := strings.TrimSpace(cmd); strings.HasSuffix(s, "&") && !strings.HasSuffix(s, "&&") {
				start = append(start, strings.TrimSpace(strings.ReplaceAll(strings.TrimSuffix(s, "&"), "nohup ", "")))
				continue
			}
			setup = append(setup, cmd)
		}
	}
	start = append(start, commandLines(c.PostStart)...)
	if len(setup) > 0 {
		// the file says how this project is set up, so the guesses go
		f.Project.Setup = nil
		f.Why = slices.DeleteFunc(f.Why, func(w [2]string) bool { return strings.HasPrefix(w[0], "setup: ") })
		for _, s := range setup {
			f.setup(".", s, file)
		}
	}
	for _, s := range start {
		f.Project.Start = append(f.Project.Start, s)
		f.Why = append(f.Why, [2]string{"start: " + s, file})
	}
}

// commandLines reads a lifecycle command: a line, a program with its arguments, or several of either by name.
func commandLines(v any) []string {
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) == "" || strings.ContainsRune(x, 0) {
			return nil
		}
		return []string{workspaces.ReplaceAllString(x, "/workspace")}
	case []any:
		var q []string
		for _, a := range list(x) {
			q = append(q, sh.Quote(workspaces.ReplaceAllString(a, "/workspace")))
		}
		if len(q) > 0 {
			return []string{strings.Join(q, " ")}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var out []string
		for _, k := range keys {
			out = append(out, commandLines(x[k])...)
		}
		return out
	}
	return nil
}

func list(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, i := range x {
			if s, ok := i.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// plainJSON takes the comments and trailing commas out that devcontainer.json may have.
func plainJSON(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j, len(s)-1)
			out = append(out, s[i:j+1]...)
			i = j
		case strings.HasPrefix(s[i:], "//"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case strings.HasPrefix(s[i:], "/*"):
			e := strings.Index(s[i+2:], "*/")
			if e < 0 {
				return out
			}
			i += e + 3
		case s[i] == '}' || s[i] == ']':
			for k := len(out) - 1; k >= 0; k-- {
				if out[k] == ',' {
					out = append(out[:k], out[k+1:]...)
				} else if strings.IndexByte(" \t\r\n", out[k]) >= 0 {
					continue
				}
				break
			}
			out = append(out, s[i])
		default:
			out = append(out, s[i])
		}
	}
	return out
}
