package detect

import (
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"vmgen/internal/envs"
)

// Ruby, PHP, Elixir, .NET and Deno.

var (
	rubyLine     = regexp.MustCompile(`(?m)^\s*ruby[ \t(]+["']([^"'\n]+)["']`)
	dotnetFile   = regexp.MustCompile(`\.(csproj|fsproj|vbproj|sln|slnx)$`)
	dotnetTarget = regexp.MustCompile(`<TargetFrameworks?>[^<]*?\bnet([0-9]+\.[0-9]+)\b`)
	dotnetSDK    = regexp.MustCompile(`"sdk"\s*:\s*\{[^}]*"version"\s*:\s*"([0-9]+\.[0-9]+\.[0-9]+)"`)
)

// oldestRuby: older ones have no prebuilt copy, so mise would compile them on this computer.
const rubyDefault, oldestRuby = "3.4", "3.2.1"

// debianOnly are presets of Debian packages: there is one version.
var debianOnly = []string{"php", "elixir"}

func (f *finder) languages(d string) {
	at := func(n string) string { return path.Join(d, n) }
	if f.has(at("Gemfile")) {
		v, why := "", at("Gemfile")
		if m := rubyLine.FindStringSubmatch(f.read(why)); m != nil {
			v = rubyVersion(m[1])
		}
		if own := strings.TrimPrefix(strings.TrimSpace(f.read(at(".ruby-version"))), "ruby-"); version.MatchString(own) {
			v, why = own, at(".ruby-version")
		}
		f.tool("ruby", v, why, false)
		f.setup(d, "bundle check || bundle install", at("Gemfile"))
	}
	if f.has(at("composer.json")) {
		f.tool("php", "", at("composer.json"), false)
		f.setup(d, "[ -d vendor ] || composer install", at("composer.json"))
	}
	if f.has(at("mix.exs")) {
		f.tool("elixir", "", at("mix.exs"), false)
		f.setup(d, "mix local.hex --force --if-missing && mix local.rebar --force --if-missing && mix deps.get", at("mix.exs"))
	}
	for _, n := range []string{"deno.json", "deno.jsonc"} {
		if f.has(at(n)) {
			f.tool("deno", "", at(n), false)
			break
		}
	}
	if file := f.dotnetProject(d); file != "" {
		f.tool("dotnet", "", file, false)
		if m := dotnetTarget.FindStringSubmatch(f.read(file)); m != nil {
			f.tool("dotnet", m[1], file, false)
		}
	}
	if f.has(at("global.json")) {
		if m := dotnetSDK.FindStringSubmatch(f.read(at("global.json"))); m != nil {
			f.tool("dotnet", m[1], at("global.json"), true)
		}
	}
}

// rubyVersion reads a Gemfile's requirement. "3.3.1" is that version; for a range the release line is enough.
func rubyVersion(req string) string {
	if r := strings.TrimSpace(req); version.MatchString(r) {
		return r
	}
	return atLeast(req, rubyDefault, 2)
}

// dotnetProject returns the folder's .NET project file, or its solution when it has no project, or "".
func (f *finder) dotnetProject(d string) string {
	h, err := f.root.Open(d)
	if err != nil {
		return ""
	}
	defer h.Close()
	list, _ := h.ReadDir(2000)
	var projects, solutions []string
	for _, x := range list {
		m := dotnetFile.FindStringSubmatch(x.Name())
		if m == nil || !x.Type().IsRegular() {
			continue
		}
		if p := path.Join(d, x.Name()); strings.HasPrefix(m[1], "sln") {
			solutions = append(solutions, p)
		} else {
			projects = append(projects, p)
		}
	}
	sort.Strings(projects)
	sort.Strings(solutions)
	if all := append(projects, solutions...); len(all) > 0 {
		return all[0]
	}
	return ""
}

// with is what a tool becomes in vmgen.yaml. A preset that adds Debian packages to its tool stays beside an
// exact version: "ruby, ruby@3.3.1" is that Ruby (the last version counts) with the preset's packages.
func (f *finder) with(t tool) []string {
	has := func(name string) bool {
		return slices.ContainsFunc(f.tools, func(x tool) bool { return x.name == name })
	}
	switch {
	case t.name == "erlang" && has("elixir"):
		f.note("%s asks for Erlang %s; the elixir preset brings Debian's Erlang", t.why, t.version)
		return nil
	case t.version == "":
		return []string{t.name}
	case slices.Contains(debianOnly, t.name):
		f.note("%s asks for %s %s; you get Debian's: %s", t.why, t.name, t.version, envs.Sets[t.name].About)
		return []string{t.name}
	case t.name == "ruby" && newer(oldestRuby, t.version):
		f.note("%s asks for Ruby %s, which has no prebuilt copy (%s is the oldest); you get %s",
			t.why, t.version, oldestRuby, envs.Sets["ruby"].About)
		return []string{t.name}
	}
	spec := t.name + "@" + t.version
	if s := envs.Sets[t.name]; len(s.Tools) > 0 && len(s.Packages) > 0 {
		return []string{t.name, spec}
	}
	return []string{spec}
}
