package envs

// Presets (--with) and services (--service) are small files of "key: value" lines: the built-in ones in
// presets/ and services/ here, and the user's own in $VMGEN_HOME/presets and $VMGEN_HOME/services.

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

//go:embed presets/*.preset services/*.service
var builtin embed.FS

// Set is a preset: a named group of tools from the shared store, Debian packages and services.
type Set struct {
	About    string
	Tools    []string
	Packages []string
	Services []string
	GPU      bool     // the machine gets a GPU
	Checks   []string // commands "vmgen doctor --presets" runs inside to see the preset still works
	include  []string
}

// Service is a container that runs inside a machine.
type Service struct {
	About  string
	Image  string
	Port   int
	Ports  []int    // more ports, such as a web page
	Env    []string // KEY=VALUE
	Volume string   // folder in the container whose content is kept
}

// AllPorts is the main port, then the others.
func (s Service) AllPorts() []int { return append([]int{s.Port}, s.Ports...) }

// Sets and Services are what --with and --service know by name.
var Sets, Services = mustBuiltin()

var (
	imageRE  = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/:@-]*$`)
	envRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=[^\n]*$`)
	volumeRE = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
)

func mustBuiltin() (map[string]Set, map[string]Service) {
	s, v := map[string]Set{}, map[string]Service{}
	if err := load(builtin, s, v); err != nil {
		panic(err)
	}
	return s, v
}

// LoadUser adds the user's own presets and services; one with a built-in name replaces it. A file with a
// mistake is left out and reported, the others still load.
func LoadUser(base string) error { return load(os.DirFS(base), Sets, Services) }

func load(dir fs.FS, sets map[string]Set, services map[string]Service) error {
	var wrong []string
	read := func(pattern string, use func(name string, lines [][2]string) error) {
		files, _ := fs.Glob(dir, pattern)
		for _, f := range files {
			name := strings.TrimSuffix(path.Base(f), path.Ext(f))
			lines, err := fileLines(dir, f)
			if err == nil && !nameRE.MatchString(name) {
				err = fmt.Errorf("name it with small letters, digits and -")
			}
			if err == nil {
				err = use(name, lines)
			}
			if err != nil {
				wrong = append(wrong, f+": "+err.Error())
			}
		}
	}
	read("services/*.service", func(name string, lines [][2]string) error {
		var s Service
		for _, kv := range lines {
			switch kv[0] {
			case "about":
				s.About = kv[1]
			case "image":
				s.Image = kv[1]
			case "port":
				s.Port, _ = strconv.Atoi(kv[1])
			case "ports":
				for _, w := range strings.Fields(kv[1]) {
					p, err := strconv.Atoi(w)
					if err != nil || p < 1024 || p > 65535 {
						return fmt.Errorf("ports wants numbers from 1024 to 65535 with spaces between, not %q", w)
					}
					s.Ports = append(s.Ports, p)
				}
			case "env":
				if !envRE.MatchString(kv[1]) {
					return fmt.Errorf("env wants KEY=VALUE, not %q", kv[1])
				}
				s.Env = append(s.Env, kv[1])
			case "volume":
				if !volumeRE.MatchString(kv[1]) {
					return fmt.Errorf("volume wants a folder path, not %q", kv[1])
				}
				s.Volume = kv[1]
			default:
				return fmt.Errorf("unknown key %q", kv[0])
			}
		}
		if !imageRE.MatchString(s.Image) || s.Port < 1024 || s.Port > 65535 {
			return fmt.Errorf("needs image: and port: (1024 to 65535)")
		}
		if all := s.AllPorts(); len(union(nil, all)) != len(all) {
			return fmt.Errorf("a port is there twice")
		}
		services[name] = s
		return nil
	})
	added := map[string]Set{}
	read("presets/*.preset", func(name string, lines [][2]string) error {
		var s Set
		for _, kv := range lines {
			words := strings.Fields(kv[1])
			switch kv[0] {
			case "about":
				s.About = kv[1]
			case "tools":
				for _, t := range words {
					if !specRE.MatchString(t) {
						return fmt.Errorf("not a mise tool: %q", t)
					}
				}
				s.Tools = append(s.Tools, words...)
			case "apt":
				for _, p := range words {
					if !pkgRE.MatchString(p) {
						return fmt.Errorf("not a Debian package name: %q", p)
					}
				}
				s.Packages = append(s.Packages, words...)
			case "services":
				for _, n := range words {
					if _, ok := services[n]; !ok {
						return fmt.Errorf("no service %q", n)
					}
				}
				s.Services = append(s.Services, words...)
			case "gpu":
				if kv[1] != "yes" {
					return fmt.Errorf("gpu wants yes, not %q", kv[1])
				}
				s.GPU = true
			case "check":
				s.Checks = append(s.Checks, kv[1])
			case "include":
				s.include = append(s.include, words...)
			default:
				return fmt.Errorf("unknown key %q", kv[0])
			}
		}
		added[name] = s
		return nil
	})
	for name, s := range added {
		sets[name] = s
	}
	// put what "include" names into each preset, so the rest of vmgen sees plain lists
	var flat func(name string, seen []string) (Set, error)
	flat = func(name string, seen []string) (Set, error) {
		s, ok := sets[name]
		if !ok || slices.Contains(seen, name) {
			return s, fmt.Errorf("include %q: no such preset, or it includes itself", name)
		}
		out := Set{About: s.About}
		for _, i := range s.include {
			sub, err := flat(i, append(seen, name))
			if err != nil {
				return out, err
			}
			out.add(sub)
		}
		out.add(s)
		return out, nil
	}
	whole := map[string]Set{}
	for name := range added {
		s, err := flat(name, nil)
		if err != nil {
			wrong = append(wrong, "presets/"+name+".preset: "+err.Error())
			delete(sets, name)
			continue
		}
		whole[name] = s
	}
	for name, s := range whole {
		sets[name] = s
	}
	if len(wrong) > 0 {
		sort.Strings(wrong)
		return fmt.Errorf("left out: %s", strings.Join(wrong, "; "))
	}
	return nil
}

func (s *Set) add(o Set) {
	s.GPU = s.GPU || o.GPU
	s.Tools = union(s.Tools, o.Tools)
	s.Packages = union(s.Packages, o.Packages)
	s.Services = union(s.Services, o.Services)
	s.Checks = union(s.Checks, o.Checks)
}

// union appends what list does not have yet.
func union[T comparable](list, more []T) []T {
	for _, v := range more {
		if !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

func fileLines(dir fs.FS, name string) ([][2]string, error) {
	b, err := fs.ReadFile(dir, name)
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			return nil, fmt.Errorf("want \"key: value\", not %q", l)
		}
		out = append(out, [2]string{strings.TrimSpace(k), strings.TrimSpace(v)})
	}
	return out, nil
}

func names[V any](m map[string]V) []string {
	var n []string
	for k := range m {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// SetNames and ServiceNames list what is known, sorted.
func SetNames() []string     { return names(Sets) }
func ServiceNames() []string { return names(Services) }

func lastVersions(tools []string) []string {
	var out []string
	for i, t := range tools {
		if !slices.ContainsFunc(tools[i+1:], func(x string) bool { return toolName(x) == toolName(t) }) {
			out = append(out, t)
		}
	}
	return out
}

// expand turns preset names and mise specs into tool specs, packages and services, without duplicates.
// Of a tool named twice, as in "node,node@24", the last version counts.
func expand(items []string) (all Set, err error) {
	defer func() { all.Tools = lastVersions(all.Tools) }()
	for _, item := range items {
		for _, w := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ' ' }) {
			if s, ok := Sets[w]; ok {
				all.add(s)
				continue
			}
			if !specRE.MatchString(w) {
				return Set{}, fmt.Errorf("not a preset or a mise tool: %q (presets: %s)", w, strings.Join(SetNames(), ", "))
			}
			if !strings.Contains(w, "@") {
				w += "@latest"
			}
			all.add(Set{Tools: []string{w}})
		}
	}
	return all, nil
}
