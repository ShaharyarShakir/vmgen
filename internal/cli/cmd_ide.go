package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"vmgen/internal/ide"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// vmgen zed [NAME] [PATH] [--print]
func cmdIDEZed(args []string) error {
	var name, subpath string
	var printOnly bool

	for _, a := range args {
		switch {
		case a == "--print":
			printOnly = true
		case a == "-h" || a == "--help":
			fmt.Println("usage: vmgen zed [NAME] [PATH] [--print]")
			return nil
		case strings.HasPrefix(a, "-"):
			return ui.Die("unknown option: %s", a)
		case name == "":
			name = a
		case subpath == "":
			subpath = a
		default:
			return ui.Die("unexpected argument: %s", a)
		}
	}

	base := registry.Base()
	if name == "" {
		// Try current directory as space
		if pwd, err := os.Getwd(); err == nil && pwd != "" {
			if sp := space.ByFolder(base, pwd); sp != nil {
				name = sp.Name
			}
		}
	}

	if name == "" {
		// Pick among running VMs and spaces
		var candidates []string
		for _, n := range registry.Names(base) {
			candidates = append(candidates, "vm:"+n)
		}
		for _, s := range space.Names(base) {
			candidates = append(candidates, "space:"+s)
		}
		if len(candidates) == 0 {
			return ui.Die("no virtual machines or workspaces found")
		}
		sel := prompt.Choose("Pick an instance to open in Zed:", candidates)
		if sel == "" {
			return ui.Die("cancelled")
		}
		parts := strings.SplitN(sel, ":", 2)
		name = parts[1]
	}

	// If it's a space, hand off to cmdSpaceZed
	if space.Exists(base, name) {
		spaceArgs := []string{name}
		if subpath != "" {
			spaceArgs = append(spaceArgs, subpath)
		}
		if printOnly {
			spaceArgs = append(spaceArgs, "--print")
		}
		return cmdSpaceZed(spaceArgs)
	}

	// Must be a VM
	if !registry.Exists(base, name) {
		return ui.Die("no virtual machine or workspace named %q", name)
	}

	m, err := registry.Load(base, name)
	if err != nil {
		return err
	}
	if m.VMUser == "" {
		return ui.Die("virtual machine %s has no SSH user configured", name)
	}

	if !printOnly && !vmrun.Listening(m) {
		ui.Info("booting %s ...", name)
		if err := vmrun.Start(base, m); err != nil {
			return ui.Die("failed to start %s: %v", name, err)
		}
		if !vmrun.WaitSSH(m) {
			return ui.Die("%s started but SSH is not responding yet", name)
		}
	}

	sshAutosync(base)

	targetPath := "/home/" + m.VMUser
	if subpath != "" {
		if strings.HasPrefix(subpath, "/") {
			targetPath = subpath
		} else {
			targetPath = "/home/" + m.VMUser + "/" + subpath
		}
	}

	targetURI := ide.ZedVMURI(name, m.VMUser, m.Port, targetPath)
	if printOnly {
		fmt.Println(targetURI)
		return nil
	}

	zedBin := ide.FindZed()
	if zedBin == "" {
		return ui.Die("Zed was not found in PATH or VMGEN_ZED. Install it or use --print to get the SSH URI.")
	}

	cmd := exec.Command(zedBin, targetURI)
	if err := cmd.Start(); err != nil {
		return ui.Die("failed to launch Zed: %v", err)
	}

	ui.OK("opening %s in Zed: %s", name, targetURI)
	return nil
}

// vmgen vscode [NAME] [PATH] [--print]
func cmdIDEVSCode(args []string) error {
	var name, subpath string
	var printOnly bool

	for _, a := range args {
		switch {
		case a == "--print":
			printOnly = true
		case a == "-h" || a == "--help":
			fmt.Println("usage: vmgen vscode [NAME] [PATH] [--print]")
			return nil
		case strings.HasPrefix(a, "-"):
			return ui.Die("unknown option: %s", a)
		case name == "":
			name = a
		case subpath == "":
			subpath = a
		default:
			return ui.Die("unexpected argument: %s", a)
		}
	}

	base := registry.Base()
	if name == "" {
		// Try current directory as space
		if pwd, err := os.Getwd(); err == nil && pwd != "" {
			if sp := space.ByFolder(base, pwd); sp != nil {
				name = sp.Name
			}
		}
	}

	if name == "" {
		var candidates []string
		for _, n := range registry.Names(base) {
			candidates = append(candidates, "vm:"+n)
		}
		for _, s := range space.Names(base) {
			candidates = append(candidates, "space:"+s)
		}
		if len(candidates) == 0 {
			return ui.Die("no virtual machines or workspaces found")
		}
		sel := prompt.Choose("Pick an instance to open in VS Code:", candidates)
		if sel == "" {
			return ui.Die("cancelled")
		}
		parts := strings.SplitN(sel, ":", 2)
		name = parts[1]
	}

	// If it's a space, hand off to cmdSpaceVSCode
	if space.Exists(base, name) {
		spaceArgs := []string{name}
		if subpath != "" {
			spaceArgs = append(spaceArgs, subpath)
		}
		if printOnly {
			spaceArgs = append(spaceArgs, "--print")
		}
		return cmdSpaceVSCode(spaceArgs)
	}

	// Must be a VM
	if !registry.Exists(base, name) {
		return ui.Die("no virtual machine or workspace named %q", name)
	}

	m, err := registry.Load(base, name)
	if err != nil {
		return err
	}
	if m.VMUser == "" {
		return ui.Die("virtual machine %s has no SSH user configured", name)
	}

	if !printOnly && !vmrun.Listening(m) {
		ui.Info("booting %s ...", name)
		if err := vmrun.Start(base, m); err != nil {
			return ui.Die("failed to start %s: %v", name, err)
		}
		if !vmrun.WaitSSH(m) {
			return ui.Die("%s started but SSH is not responding yet", name)
		}
	}

	sshAutosync(base)

	targetPath := "/home/" + m.VMUser
	if subpath != "" {
		if strings.HasPrefix(subpath, "/") {
			targetPath = subpath
		} else {
			targetPath = "/home/" + m.VMUser + "/" + subpath
		}
	}

	remoteArg := fmt.Sprintf("ssh-remote+%s", name)
	if printOnly {
		fmt.Printf("code --remote %s %s\n", remoteArg, targetPath)
		return nil
	}

	codeBin := ide.FindCode()
	if codeBin == "" {
		return ui.Die("VS Code (code/codium) was not found in PATH or VMGEN_CODE. Use --print to get the command.")
	}

	cmd := exec.Command(codeBin, "--remote", remoteArg, targetPath)
	if err := cmd.Start(); err != nil {
		return ui.Die("failed to launch VS Code: %v", err)
	}

	ui.OK("opening %s in VS Code (%s)", name, remoteArg)
	return nil
}
