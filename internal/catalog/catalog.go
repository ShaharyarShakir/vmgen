// Package catalog is everything that can be added to a machine, and the search over it: vmgen's presets and
// services, the tools mise knows, and Debian's packages. "vmgen search" and the dashboard use it.
package catalog

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/toolchain"
)

// Kinds, in the order results are listed when they match equally well.
const (
	Preset  = "preset"
	Service = "service"
	Tool    = "tool"
	Package = "package"
)

var order = map[string]int{Preset: 0, Service: 1, Tool: 2, Package: 3}

// Item is one thing that can be added.
type Item struct{ Kind, Name, About string }

// Flag is the option of "vmgen new" and "vmgen set" that adds it.
func (i Item) Flag() string {
	switch i.Kind {
	case Service:
		return "--service"
	case Package:
		return "--apt"
	}
	return "--with"
}

// Args turns picked items into options, each option once.
func Args(items []Item) []string {
	byFlag := map[string][]string{}
	for _, i := range items {
		byFlag[i.Flag()] = append(byFlag[i.Flag()], i.Name)
	}
	var out []string
	for _, f := range []string{"--with", "--service", "--apt"} {
		if v := byFlag[f]; len(v) > 0 {
			out = append(out, f, strings.Join(v, ","))
		}
	}
	return out
}

// Ready is what is at hand without waiting: presets and services.
func Ready() []Item {
	var out []Item
	for _, n := range envs.SetNames() {
		out = append(out, Item{Preset, n, envs.Sets[n].About})
	}
	for _, n := range envs.ServiceNames() {
		out = append(out, Item{Service, n, envs.Services[n].About})
	}
	return out
}

// Tools is every tool mise can install, without the names a preset already has.
func Tools(base string) ([]Item, error) {
	cmd, err := toolchain.MiseCmd(base, "registry")
	if err != nil {
		return nil, err
	}
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("mise registry: %w", err)
	}
	return parseRegistry(string(b)), nil
}

func parseRegistry(s string) []Item {
	var out []Item
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if _, isPreset := envs.Sets[f[0]]; !isPreset {
			out = append(out, Item{Tool, f[0], f[1]})
		}
	}
	return out
}

// index is Debian's list of the packages a machine can install (13 MB, fetched at most once a week).
var index = "http://deb.debian.org/debian/dists/trixie/main/binary-amd64/Packages.gz"

const maxAge = 7 * 24 * time.Hour

// Packages is Debian's packages with their one-line descriptions. The copy is kept in .host, which machines
// cannot write. When a new one cannot be fetched, the old one is used.
func Packages(base string) ([]Item, error) {
	file := filepath.Join(base, ".host", "debian-packages.tsv")
	st, statErr := os.Stat(file)
	var fetchErr error
	if statErr != nil || time.Since(st.ModTime()) > maxAge {
		fetchErr = fetchIndex(file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		if fetchErr != nil {
			err = fetchErr
		}
		return nil, fmt.Errorf("Debian package list: %w", err)
	}
	var out []Item
	for _, l := range strings.Split(string(b), "\n") {
		if name, about, ok := strings.Cut(l, "\t"); ok {
			out = append(out, Item{Package, name, about})
		}
	}
	return out, nil
}

func fetchIndex(file string) error {
	c := http.Client{Timeout: 2 * time.Minute}
	r, err := c.Get(index)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", index, r.Status)
	}
	z, err := gzip.NewReader(r.Body)
	if err != nil {
		return err
	}
	list, err := parseIndex(z)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return fmt.Errorf("%s: no packages in it", index)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", []byte(strings.Join(list, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// parseIndex gives "name<TAB>description" for every package.
func parseIndex(r io.Reader) ([]string, error) {
	var out []string
	name := ""
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "Package: "); ok {
			name = v
		} else if v, ok := strings.CutPrefix(s.Text(), "Description: "); ok && name != "" {
			out = append(out, name+"\t"+strings.ReplaceAll(v, "\t", " "))
			name = ""
		}
	}
	return out, s.Err()
}

// Find returns the items that have every word of q in their name or description, best first: the name
// itself, names that start with it, names that hold it, then descriptions.
func Find(items []Item, q string, limit int) []Item {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return nil
	}
	type hit struct {
		i     Item
		score int
	}
	var hits []hit
next:
	for _, i := range items {
		name, about, score := strings.ToLower(i.Name), strings.ToLower(i.About), 0
		for _, w := range words {
			switch {
			case name == w:
			case strings.HasPrefix(name, w):
				score = max(score, 1)
			case strings.Contains(name, w):
				score = max(score, 2)
			case len(w) > 2 && strings.Contains(about, w):
				score = max(score, 3)
			default:
				continue next
			}
		}
		hits = append(hits, hit{i, score})
	}
	sort.SliceStable(hits, func(a, b int) bool {
		x, y := hits[a], hits[b]
		if x.score != y.score {
			return x.score < y.score
		}
		if order[x.i.Kind] != order[y.i.Kind] {
			return order[x.i.Kind] < order[y.i.Kind]
		}
		if len(x.i.Name) != len(y.i.Name) {
			return len(x.i.Name) < len(y.i.Name)
		}
		return x.i.Name < y.i.Name
	})
	out := make([]Item, 0, min(limit, len(hits)))
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, h.i)
	}
	return out
}
