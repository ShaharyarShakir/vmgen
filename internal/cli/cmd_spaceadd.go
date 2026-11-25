package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/kernel"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

// Two ways in, one set of choices: "vmgen space wizard" creates a space by asking, "vmgen space add NAME"
// adds things to a space that exists. Every question has a flag, so nothing needs the screen:
// the wizard prints the command line it ends up running.

const spaceAddUsage = `usage: vmgen space add [NAME] [--profile P] [--tools a,b] [--lsp gopls,pyright|auto] [--pkg "a b"]
                       [--svc postgres16,redis] [--ext publisher.name] [--port 3000] [--extras] [--editor] [--ssh] [--dry-run]

Adds to a space that already exists; what is already there is skipped. With no options on a terminal it asks.
  --extras  ripgrep, fzf, neovim, gcc, make, unzip      --editor  the browser editor (code-server)
  --ssh     ssh entry for VS Code Remote-SSH and Zed    --profile web|go|rust|python|c|kernel|mcu`

// toolChoices are the toolchains offered by the pickers ("name<TAB>what it is").
var toolChoices = []string{
	"node\tNode.js (node, npm, npx)",
	"golang\tGo toolchain (compiler, gopls)",
	"rust\tRust & Cargo",
	"python\tPython via uv",
	"zig\tZig compiler",
	"c/cpp\tC/C++ (clang, cmake, lldb)",
	"c#\tC# / .NET SDK (dotnet)",
	"java\tJava JDK 21",
}

func choiceName(s string) string { return strings.SplitN(s, "\t", 2)[0] }

func choiceNames(l []string) []string {
	var out []string
	for _, s := range l {
		out = append(out, choiceName(s))
	}
	return out
}

// ------------------------------------------------------------------------------------------------ space add

func cmdSpaceAdd(args []string) error {
	var name string
	var r space.AddRequest
	dry, anyOption := false, false
	list := func(i *int, what string) (string, error) {
		if *i+1 >= len(args) {
			return "", ui.Die("%s needs a value", what)
		}
		*i++
		anyOption = true
		return strings.ReplaceAll(args[*i], ",", " "), nil
	}
	for i := 0; i < len(args); i++ {
		var err error
		switch a := args[i]; a {
		case "-h", "--help":
			fmt.Println(spaceAddUsage)
			return nil
		case "--dry-run", "-n":
			dry = true
		case "--extras":
			r.Extras, anyOption = true, true
		case "--editor":
			r.Editor, anyOption = true, true
		case "--ssh":
			r.SSH, anyOption = true, true
		case "--profile":
			r.Profile, err = list(&i, a)
		case "--tools", "-t":
			r.Tools, err = list(&i, a)
		case "--lsp":
			r.LSP, err = list(&i, a)
		case "--pkg", "-p":
			r.Packages, err = list(&i, a)
		case "--svc":
			r.Services, err = list(&i, a)
		case "--ext", "-x":
			r.Exts, err = list(&i, a)
		case "--port":
			r.Ports, err = list(&i, a)
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s\n%s", a, spaceAddUsage)
			}
			if name != "" {
				return ui.Die("unexpected argument: %s", a)
			}
			name = a
		}
		if err != nil {
			return err
		}
	}
	base := registry.Base()
	spName, err := resolveSpaceName(base, name, "add to")
	if err != nil {
		return err
	}
	sp, err := space.Load(base, spName)
	if err != nil {
		return ui.Die("%v", err)
	}
	if !anyOption {
		if !ui.IsTerminal() {
			return ui.Die("nothing to add: pass options\n%s", spaceAddUsage)
		}
		r, err = askAdd(sp)
		if err != nil {
			return err
		}
	}
	steps, err := space.PlanAdd(sp, r)
	if err != nil {
		return ui.Die("%v", err)
	}
	if len(steps) == 0 {
		ui.OK("%s already has all of that; nothing to do", spName)
		return nil
	}
	ui.Info("adding to %s:", spName)
	for _, s := range steps {
		fmt.Printf("    %-13s %s\n", s.Kind, s.What)
	}
	if dry {
		ui.Info("dry run: nothing was changed")
		return nil
	}
	return applyAdd(base, spName, steps)
}

func applyAdd(base, spName string, steps []space.AddStep) error {
	failed := 0
	for _, st := range steps {
		sp, err := space.Load(base, spName)
		if err != nil {
			return ui.Die("%v", err)
		}
		ui.Info("%s: %s", st.Kind, st.What)
		if err := applyStep(base, sp, st); err != nil {
			ui.Warn("%s failed: %v", st.Kind, err)
			failed++
		}
	}
	if failed > 0 {
		return ui.Die("%d step(s) failed (the others are done; run the same command again to retry)", failed)
	}
	_ = cmdSSHConfig([]string{"--write"})
	ui.OK("%s is updated", spName)
	return nil
}

func applyStep(base string, sp *space.Space, st space.AddStep) error {
	name := sp.Name
	switch st.Kind {
	case "profile-kind":
		return applyKind(base, sp, st.What)
	case "tools":
		return addTools(base, sp, strings.Fields(st.What))
	case "packages", "extras":
		return cmdSpacePkg(append([]string{"add", name}, strings.Fields(st.What)...))
	case "service":
		return SpaceSvcAdd(base, sp, st.What)
	case "port":
		return cmdSpacePorts([]string{name, "add", st.What})
	case "editor":
		return cmdSpaceEditor([]string{name, "on"})
	case "extensions":
		return cmdSpaceExt(append([]string{"add", name}, strings.Fields(st.What)...))
	case "ssh":
		return prepareSpaceSSH(name, false)
	}
	return fmt.Errorf("unknown step %q", st.Kind)
}

// applyKind does what "space new --kind K" does after the machine exists.
func applyKind(base string, sp *space.Space, kind string) error {
	switch kind {
	case "mcu":
		return mcuSetup(base, sp)
	case "c", "kernel":
		pk, err := kindPackages(kind, "", sp.DistroFamily())
		if err != nil {
			return err
		}
		if pk != "" {
			if err := cmdSpacePkg(append([]string{"add", sp.Name}, strings.Fields(pk)...)); err != nil {
				return err
			}
		}
		if kind == "c" {
			if err := cmdSpaceShell([]string{sp.Name, "bash", "-c", CruxInstallScript}); err != nil {
				ui.Warn("crux was not installed (x86_64 Linux only); the compiler, CMake, Ninja and clangd are ready")
			}
		}
		return nil
	}
	return fmt.Errorf("unknown kind %q", kind)
}

// addTools installs toolchains into the shared store, records them in the space, installs the system
// packages they need and refreshes the shims inside the machine.
func addTools(base string, sp *space.Space, tools []string) error {
	if err := toolchain.Install(base, tools, os.Stdout, os.Stderr); err != nil {
		ui.Warn("could not install some toolchains: %v", err)
	}
	if err := toolchain.WritePins(base, sp.Machine, tools); err != nil {
		ui.Warn("could not record tool versions for %s: %v", sp.Name, err)
	}
	ensureHubToolShares(base, sp.Hub)
	var pk []string
	for _, t := range tools {
		if p := space.ToolPackages(sp.DistroFamily(), t); p != "" {
			pk = append(pk, strings.Fields(p)...)
		}
	}
	if len(pk) > 0 {
		if err := cmdSpacePkg(append([]string{"add", sp.Name}, pk...)); err != nil {
			ui.Warn("system packages for the tools: %v", err)
		}
		sp, _ = space.Load(base, sp.Name)
	}
	sp.Tools = strings.TrimSpace(sp.Tools + " " + strings.Join(tools, " "))
	if err := sp.Save(base); err != nil {
		return err
	}
	if space.MachineState(base, sp.Hub, sp.Machine) != "running" {
		if _, err := startMachineOnly(sp); err != nil {
			return err
		}
	}
	_, err := spaceRoot(base, sp, spaceToolShimsScript(sp.Tools), false)
	return err
}

// askAdd asks what to add to a space (Bubble Tea pickers on a terminal).
func askAdd(sp *space.Space) (space.AddRequest, error) {
	var r space.AddRequest
	prompt.Box(fmt.Sprintf("Add to %s\n%s", sp.Name, spaceSummary(sp)))
	var menu []string
	menu = append(menu, "profile\ta ready-made set (web, go, rust, python, c, kernel, mcu)")
	menu = append(menu, "tools\ttoolchains and language servers")
	menu = append(menu, "services\tpostgres, pgvector, redis, ...")
	menu = append(menu, "packages\tsystem packages")
	menu = append(menu, "extras\tripgrep, fzf, neovim, gcc, make, unzip")
	if !sp.HasEditor() {
		menu = append(menu, "editor\tthe browser editor (code-server)")
	} else {
		menu = append(menu, "extensions\teditor extensions")
	}
	menu = append(menu, "ssh\tssh entry for VS Code Remote-SSH and Zed")
	menu = append(menu, "ports\tforward more ports")
	picked := prompt.MultiChoose("What do you want to add? (Space to toggle, Enter to confirm, Esc to cancel)", menu, nil)
	if len(picked) == 0 {
		return r, ui.Die("cancelled")
	}
	for _, p := range picked {
		switch choiceName(p) {
		case "profile":
			var names []string
			for _, pr := range space.Profiles() {
				names = append(names, pr.Name+"\t"+pr.Desc)
			}
			r.Profile = choiceName(prompt.Choose("Profile:", names))
		case "tools":
			var avail []string
			for _, t := range toolChoices {
				if !containsWord(sp.Tools, choiceName(t)) {
					avail = append(avail, t)
				}
			}
			r.Tools = strings.Join(choiceNames(prompt.MultiChoose("Toolchains to add:", avail, nil)), " ")
			r.LSP = prompt.Input("Language servers (gopls, pyright, rust-analyzer, clangd, ... or auto; empty for none)", "")
		case "services":
			var avail []string
			for _, s := range space.SvcList {
				if !containsWord(sp.Services, s) {
					avail = append(avail, s)
				}
			}
			r.Services = strings.Join(choiceNames(prompt.MultiChoose("Services to add (one PostgreSQL variant per space):", avail, nil)), " ")
		case "packages":
			r.Packages = prompt.Input("Packages (space separated)", "")
		case "extras":
			r.Extras = true
		case "editor":
			r.Editor = true
		case "extensions":
			r.Exts = prompt.Input("Extensions (publisher.name, space separated)", "")
		case "ssh":
			r.SSH = true
		case "ports":
			r.Ports = prompt.Input("Ports to forward (1024-65535, space separated)", "")
		}
	}
	return r, nil
}

func spaceSummary(sp *space.Space) string {
	orNone := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return "none"
		}
		return s
	}
	ed := "off"
	if sp.HasEditor() {
		ed = "on"
	}
	return fmt.Sprintf("folder %s\ntools %s · services %s · browser editor %s", sp.Folder, orNone(sp.Tools), orNone(sp.Services), ed)
}

// ------------------------------------------------------------------------------------------------ wizard

// WizardAnswers is what the creation wizard collects.
type WizardAnswers struct {
	Folder, Name, Distro, Profile string
	Tools, Services, Packages     []string
	LSP                           string
	Editor, Extras, SSH           bool
}

// Args turns the answers into the "space new" command line (the wizard prints it, so it can be repeated).
func (a WizardAnswers) Args() []string {
	args := []string{a.Folder, "-y"}
	if a.Name != "" {
		args = append(args, "-n", a.Name)
	}
	if a.Distro != "" {
		args = append(args, "-d", a.Distro)
	}
	if a.Profile != "" {
		args = append(args, "--profile", a.Profile)
	}
	if len(a.Tools) > 0 {
		args = append(args, "-t", strings.Join(a.Tools, ","))
	}
	if a.LSP != "" {
		args = append(args, "--lsp", strings.ReplaceAll(strings.TrimSpace(a.LSP), " ", ","))
	}
	if len(a.Services) > 0 {
		args = append(args, "--svc", strings.Join(a.Services, ","))
	}
	if len(a.Packages) > 0 {
		args = append(args, "-p", strings.Join(a.Packages, " "))
	}
	if a.Editor {
		args = append(args, "--editor")
	}
	if a.Extras {
		args = append(args, "--extras")
	}
	if a.SSH {
		args = append(args, "--ssh")
	}
	return args
}

var wizardNameRe = regexp.MustCompile(`[^a-z0-9-]+`)

// DefaultSpaceName makes a space name from a folder name.
func DefaultSpaceName(folder string) string {
	n := wizardNameRe.ReplaceAllString(strings.ToLower(filepath.Base(folder)), "-")
	n = strings.Trim(n, "-")
	if len(n) > 25 {
		n = strings.Trim(n[:25], "-")
	}
	return n
}

func cmdSpaceWizard(args []string) error {
	if !ui.IsTerminal() {
		return ui.Die("the wizard needs a terminal; use flags: vmgen space new FOLDER -t ... (vmgen space new --help)")
	}
	cwd, _ := os.Getwd()
	prompt.Box("New space\nSteps: folder · look · tools · services · extras. Nothing is installed unless you pick it.")
	var a WizardAnswers
	a.Folder = prompt.Input("Project folder", cwd)
	if a.Folder == "" {
		return ui.Die("cancelled")
	}
	a.Name = prompt.Input("Space name", DefaultSpaceName(a.Folder))

	a.Distro = choiceName(prompt.Choose("Image:", []string{"fedora\tFedora (default)", "ubuntu:24.04\tUbuntu 24.04", "debian:12\tDebian 12", "arch\tArch Linux"}))

	profiles := []string{"none\tpick everything yourself"}
	for _, p := range space.Profiles() {
		profiles = append(profiles, p.Name+"\t"+p.Desc)
	}
	if p := choiceName(prompt.Choose("Start from a profile?", profiles)); p != "" && p != "none" {
		a.Profile = p
	}

	// Always offered: a profile only sets a starting point, you can combine languages on top of it.
	hdr := "Toolchains (Space to toggle, Enter to confirm; none is fine):"
	if a.Profile != "" {
		hdr = "More toolchains on top of the " + a.Profile + " profile (Space to toggle, Enter to confirm; none is fine):"
	}
	a.Tools = choiceNames(prompt.MultiChoose(hdr, toolChoices, nil))
	a.LSP = prompt.Input("Language servers (gopls, pyright, ... or auto; empty for none)", "")
	var svc []string
	for _, s := range space.SvcList {
		svc = append(svc, s)
	}
	a.Services = choiceNames(prompt.MultiChoose("Services (databases and friends; none is the default):", svc, nil))
	opts := prompt.MultiChoose("Extras (all off by default):", []string{
		"editor\tbrowser editor (code-server); skip it if you use VS Code or Zed",
		"extras\tripgrep, fzf, neovim, gcc, make, unzip",
		"ssh\tssh entry for VS Code Remote-SSH and Zed",
	}, nil)
	for _, o := range opts {
		switch choiceName(o) {
		case "editor":
			a.Editor = true
		case "extras":
			a.Extras = true
		case "ssh":
			a.SSH = true
		}
	}
	if p := strings.TrimSpace(prompt.Input("Extra packages (space separated; empty for none)", "")); p != "" {
		a.Packages = strings.Fields(p)
	}

	cmd := a.Args()
	ui.Info("this is what will run (repeat it any time without the wizard):")
	fmt.Printf("    vmgen space new %s\n", strings.Join(quoteForDisplay(cmd), " "))
	if !prompt.Confirm("Create the space?") {
		return ui.Die("cancelled")
	}
	_ = kernel.Names // the kernel board is chosen with --arch when the kernel profile is used
	return cmdSpaceCreate(cmd)
}

func quoteForDisplay(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t'\"$`\\;&|<>()*?") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		out[i] = a
	}
	return out
}
