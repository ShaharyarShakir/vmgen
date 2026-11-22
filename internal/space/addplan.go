package space

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"vmgen/internal/sh"
	"vmgen/internal/toolchain"
)

// AddRequest is what a user wants to add to a space that already exists (the same things "space new" can
// start with). Lists are space separated. Nothing is added that is already there.
type AddRequest struct {
	Profile  string
	Tools    string
	LSP      string // "gopls pyright", or "auto" for the language servers of the space's tools
	Packages string
	Exts     string
	Services string
	Ports    string
	Extras   bool // ripgrep, fzf, neovim, gcc, make, unzip
	Editor   bool // the browser editor (code-server)
	SSH      bool // ssh entry for VS Code Remote and Zed
}

// AddStep is one thing PlanAdd decided to do.
type AddStep struct {
	Kind string // profile-kind, tools, packages, extras, extensions, service, port, editor, ssh
	What string
}

// ExtrasPackages is what the extras are.
const ExtrasPackages = "ripgrep fzf neovim gcc make unzip"

var toolRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+#._/@-]{0,40}$`)

func words(s string) []string { return strings.Fields(strings.ReplaceAll(s, ",", " ")) }

func has(list string, w string) bool {
	for _, x := range strings.Fields(list) {
		if x == w {
			return true
		}
	}
	return false
}

// PlanAdd validates the request against the space and returns the steps, in a sensible order (tools and
// packages before the services and editor that may need them). It changes nothing.
func PlanAdd(sp *Space, r AddRequest) ([]AddStep, error) {
	tools, lsp, pkgs, exts, svcs, ports := words(r.Tools), words(r.LSP), words(r.Packages), words(r.Exts), words(r.Services), words(r.Ports)
	var steps []AddStep

	if r.Profile != "" {
		p, err := GetProfile(r.Profile)
		if err != nil {
			return nil, err
		}
		tools = append(append([]string{}, p.Tools...), tools...)
		pkgs = append(append([]string{}, p.Packages...), pkgs...)
		svcs = append(append([]string{}, p.Services...), svcs...)
		if p.LSP == "auto" && len(lsp) == 0 {
			lsp = []string{"auto"}
		}
		if p.Kind != "" {
			steps = append(steps, AddStep{"profile-kind", p.Kind})
		}
	}

	// language servers are tools in the shared store
	if len(lsp) > 0 {
		names, unknown := toolchain.LSPTools(strings.Join(lsp, " "), strings.TrimSpace(sp.Tools+" "+strings.Join(tools, " ")))
		if len(unknown) > 0 {
			return nil, fmt.Errorf("unknown language server or language: %s", strings.Join(unknown, ", "))
		}
		tools = append(tools, names...)
	}

	var newTools []string
	seen := map[string]bool{}
	for _, t := range tools {
		if !toolRe.MatchString(t) {
			return nil, fmt.Errorf("bad toolchain name %q", t)
		}
		if !has(sp.Tools, t) && !seen[t] {
			seen[t] = true
			newTools = append(newTools, t)
		}
	}
	if len(newTools) > 0 {
		steps = append(steps, AddStep{"tools", strings.Join(newTools, " ")})
	}

	var newPkgs []string
	for _, p := range pkgs {
		if !sh.PkgWord(p) {
			return nil, fmt.Errorf("bad package name %q", p)
		}
		if !has(sp.Packages, p) {
			newPkgs = append(newPkgs, p)
		}
	}
	if len(newPkgs) > 0 {
		steps = append(steps, AddStep{"packages", strings.Join(newPkgs, " ")})
	}
	if r.Extras {
		var missing []string
		for _, p := range strings.Fields(ExtrasPackages) {
			if !has(sp.Packages, p) {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 {
			steps = append(steps, AddStep{"extras", strings.Join(missing, " ")})
		}
	}

	for _, s := range svcs {
		if _, ok := SvcLookup(s); !ok {
			return nil, fmt.Errorf("unknown service %q (available: %s)", s, strings.Join(SvcList, " "))
		}
		if has(sp.Services, s) {
			continue
		}
		for _, w := range strings.Fields(sp.Services) {
			if SvcFamily(w) == SvcFamily(s) {
				return nil, fmt.Errorf("%s already has %s, which sets the same variables as %s", sp.Name, w, s)
			}
		}
		steps = append(steps, AddStep{"service", s})
	}

	for _, p := range ports {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1024 || n > 65535 {
			return nil, fmt.Errorf("bad port %q (1024 to 65535)", p)
		}
		if !has(sp.Ports, p) {
			steps = append(steps, AddStep{"port", p})
		}
	}

	if r.Editor && !sp.HasEditor() {
		steps = append(steps, AddStep{"editor", "code-server"})
	}
	var newExts []string
	for _, x := range exts {
		if !sh.ExtID(x) {
			return nil, fmt.Errorf("bad extension id %q (publisher.name)", x)
		}
		if !has(sp.Extensions, x) {
			newExts = append(newExts, x)
		}
	}
	if len(newExts) > 0 {
		if !sp.HasEditor() && !r.Editor {
			return nil, fmt.Errorf("extensions need the browser editor in %s: add it too (--editor)", sp.Name)
		}
		steps = append(steps, AddStep{"extensions", strings.Join(newExts, " ")})
	}
	if r.SSH {
		steps = append(steps, AddStep{"ssh", "ssh entry"})
	}
	return steps, nil
}
