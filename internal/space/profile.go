package space

import (
	"fmt"
	"sort"
	"strings"
)

// A Profile is a ready-made starting set for "vmgen space new --profile NAME": toolchains, language servers,
// packages, services and optionally a kind (c, kernel) with the distro it needs. Anything the user passes
// explicitly (-t, -p, --svc, --lsp, -d, --kind) is added to it or wins over it; nothing is taken away.
type Profile struct {
	Name     string
	Desc     string
	Tools    []string
	LSP      string // "auto" asks for the language servers of the tools
	Packages []string
	Services []string
	Kind     string // "" or "c", "kernel" or "mcu"
	Distro   string // used only when the user gave none ("" keeps the normal default)
}

var profiles = []Profile{
	{Name: "web", Desc: "Node.js with pnpm and the TypeScript language server", Tools: []string{"node"}, LSP: "auto"},
	{Name: "go", Desc: "Go toolchain with gopls", Tools: []string{"golang"}, LSP: "auto"},
	{Name: "rust", Desc: "Rust and Cargo with rust-analyzer", Tools: []string{"rust"}, LSP: "auto"},
	{Name: "python", Desc: "Python via uv with pyright", Tools: []string{"python"}, LSP: "auto"},
	{Name: "c", Desc: "C/C++: compiler, CMake, Ninja, clangd, then the crux installer", Kind: "c"},
	{Name: "mcu", Desc: "microcontrollers: Node, PlatformIO and Ghostboard (needs GHOSTBOARD_DIR)", Tools: []string{"node"}, Kind: "mcu"},
	{Name: "kernel", Desc: "kernel and driver work: cross compiler, QEMU, gdb (Ubuntu 24.04; pick --arch)", Kind: "kernel", Distro: "ubuntu:24.04"},
}

// Profiles returns the profiles sorted by name.
func Profiles() []Profile {
	out := append([]Profile(nil), profiles...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// GetProfile finds a profile by name.
func GetProfile(name string) (Profile, error) {
	for _, p := range profiles {
		if p.Name == name {
			return p, nil
		}
	}
	var names []string
	for _, p := range Profiles() {
		names = append(names, p.Name)
	}
	return Profile{}, fmt.Errorf("unknown profile %q (have: %s)", name, strings.Join(names, ", "))
}

// Selection is the part of "space new" that a profile can fill in. Lists are space separated.
type Selection struct {
	Tools, Packages, Services, LSP, Kind, Distro string
	NoDetect                                     bool // do not guess toolchains from the folder: the profile decided
}

// Apply merges the profile into sel. Explicit values stay: tools, packages and services are added to (without
// duplicates); lsp, kind and distro are only filled in when empty. A different explicit --kind is an error.
func (p Profile) Apply(sel *Selection) error {
	if p.Kind != "" && sel.Kind != "" && sel.Kind != p.Kind && !(p.Kind == "c" && sel.Kind == "cpp") {
		return fmt.Errorf("--profile %s is kind %q but --kind %q was given", p.Name, p.Kind, sel.Kind)
	}
	sel.Tools = mergeWords(p.Tools, sel.Tools)
	sel.Packages = mergeWords(p.Packages, sel.Packages)
	sel.Services = mergeWords(p.Services, sel.Services)
	if sel.LSP == "" {
		sel.LSP = p.LSP
	}
	if sel.Kind == "" {
		sel.Kind = p.Kind
	}
	if sel.Distro == "" {
		sel.Distro = p.Distro
	}
	if len(p.Tools) > 0 || p.Kind != "" {
		sel.NoDetect = true
	}
	return nil
}

// mergeWords returns the profile's words followed by the user's, without repeats.
func mergeWords(first []string, second string) string {
	seen := map[string]bool{}
	var out []string
	for _, w := range append(append([]string(nil), first...), strings.Fields(second)...) {
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}
