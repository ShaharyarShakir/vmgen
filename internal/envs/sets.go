package envs

import (
	"fmt"
	"sort"
	"strings"
)

// Set is a named group of tools from the shared store and Debian packages.
type Set struct {
	About    string
	Tools    []string
	Packages []string
}

// Sets are the built-in groups. Anything else given to --with is taken as a mise spec (any tool mise knows).
// Versions are pinned where "latest" has broken: agave publishes a release before its files are uploaded.
var Sets = map[string]Set{
	"node":   {About: "Node.js 22 and pnpm", Tools: []string{"node@22", "pnpm@latest"}},
	"bun":    {About: "Bun", Tools: []string{"bun@latest"}},
	"python": {About: "Python 3.12 and uv", Tools: []string{"python@3.12", "uv@latest"}},
	"rust":   {About: "Rust (stable) with cargo", Tools: []string{"rust@stable"}},
	"go":     {About: "Go", Tools: []string{"go@latest"}},
	"c":      {About: "clang, gdb, cmake, ninja (gcc and make are always there)", Packages: []string{"clang", "clangd", "gdb", "cmake", "ninja-build"}},
	"zig":    {About: "Zig", Tools: []string{"zig@latest"}},
	"java":   {About: "Java 21", Tools: []string{"java@21"}},
	"gui": {About: "windows on this desktop, with OpenGL and Vulkan drawn by the CPU (Wayland apps)", Packages: []string{
		"waypipe", "libgl1", "libegl1", "libgl1-mesa-dri", "libvulkan1", "mesa-vulkan-drivers",
		"libwayland-client0", "libwayland-cursor0", "libwayland-egl1", "libxkbcommon0", "libxkbcommon-x11-0",
		"libfontconfig1", "fonts-dejavu-core"}},
	"mic": {About: "this computer's microphone, only while a program inside is recording", Packages: []string{
		"pulseaudio", "pulseaudio-utils", "libasound2-plugins"}},
	"ethereum": {About: "Foundry (forge, cast, anvil) and Node.js 22", Tools: []string{"node@22", "foundry@latest"}},
	"solana":   {About: "Rust, Node.js 22, solana CLI (agave) and anchor", Tools: []string{"rust@stable", "node@22", "github:anza-xyz/agave@4.4.2", "github:solana-foundation/anchor@1.2.2"}},
}

// SetNames lists the built-in sets, sorted.
func SetNames() []string {
	var n []string
	for k := range Sets {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// expand turns set names and mise specs into tool specs and packages, without duplicates.
func expand(items []string) (tools, pkgs []string, err error) {
	seen := map[string]bool{}
	add := func(list *[]string, v string) {
		if !seen[v] {
			seen[v] = true
			*list = append(*list, v)
		}
	}
	for _, item := range items {
		for _, w := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ' ' }) {
			if s, ok := Sets[w]; ok {
				for _, t := range s.Tools {
					add(&tools, t)
				}
				for _, p := range s.Packages {
					add(&pkgs, p)
				}
				continue
			}
			if !specRE.MatchString(w) {
				return nil, nil, fmt.Errorf("not a set or a mise tool: %q (sets: %s)", w, strings.Join(SetNames(), ", "))
			}
			if !strings.Contains(w, "@") {
				w += "@latest"
			}
			add(&tools, w)
		}
	}
	return tools, pkgs, nil
}
