package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"vmgen/internal/sh"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var envVarRegex = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=[^\n]*$`)

func cmdProvision(args []string) error {
	var pos, envv []string

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--env":
			i++
			if i >= len(args) {
				return ui.Die("missing argument for --env")
			}
			val := args[i]
			if !envVarRegex.MatchString(val) {
				k := strings.SplitN(val, "=", 2)[0]
				return ui.Die("bad --env '%s' (use KEY=VALUE, KEY letters/digits/_, one line)", k)
			}
			envv = append(envv, val)
		case "-h", "--help":
			fmt.Println("usage: vmgen provision [VM] SCRIPT [--env KEY=VALUE]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			pos = append(pos, a)
		}
		i++
	}

	base := registry.Base()
	var vm, file string

	if len(pos) > 0 && registry.Exists(base, pos[0]) {
		vm = pos[0]
		pos = pos[1:]
	} else if ui.IsTerminal() && len(pos) > 0 {
		if st, err := os.Stat(pos[0]); err == nil && !st.IsDir() {
			var err error
			vm, err = pickVM(base, "", "ssh", "run the script on")
			if err != nil {
				return err
			}
		}
	}

	if vm == "" || len(pos) == 0 {
		return ui.Die("usage: vmgen provision [VM] SCRIPT [--env KEY=VALUE]")
	}
	file = pos[0]

	m, err := registry.Load(base, vm)
	if err != nil {
		return ui.Die("no such VM: %s", vm)
	}
	if m.VMUser == "" {
		return ui.Die("%s has no ssh user configured", vm)
	}

	if !vmrun.Listening(m) {
		if m.IdleOn() {
			ui.Info("starting %s (it was stopped while idle)", vm)
			if err := cmdStart([]string{vm}); err != nil {
				return err
			}
			if m, err = registry.Load(base, vm); err != nil {
				return err
			}
		}
		if !vmrun.Listening(m) {
			return ui.Die("%s is not running (start it: vmgen start %s)", vm, vm)
		}
	}

	if err := scriptPrepare(file); err != nil {
		return err
	}

	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}

	var scriptBody bytes.Buffer
	if !bytes.HasPrefix(content, []byte("#!")) {
		scriptBody.WriteString("#!/bin/bash\n")
	}
	scriptBody.Write(content)

	remote := "sudo env"
	for _, e := range envv {
		parts := strings.SplitN(e, "=", 2)
		remote += fmt.Sprintf(" %s=%s", parts[0], sh.Quote(parts[1]))
	}
	remote += " bash -s"

	ui.Info("running %s in %s as root", filepath.Base(file), vm)

	sshArgs := []string{
		"-p", m.Port,
		"-i", m.KeyPath(),
		"-o", "BatchMode=yes",
	}
	sshArgs = append(sshArgs, vmrun.SSHOpts...)
	sshArgs = append(sshArgs, fmt.Sprintf("%s@localhost", m.VMUser), remote)

	cmd := exec.Command("ssh", sshArgs...)
	cmd.Stdin = &scriptBody
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ui.Die("script exited with status %d", ee.ExitCode())
		}
		return ui.Die("script execution failed: %v", err)
	}

	ui.OK("script finished")
	return nil
}
