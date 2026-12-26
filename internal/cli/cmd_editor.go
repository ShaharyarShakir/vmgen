package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/ui"
)

func init() {
	register(cmdSSHConfig, "ssh-config")
	register(cmdCode, "code", "vscode")
	register(cmdZed, "zed")
}

const includeLine = "Include ~/.ssh/vmgen.config"

func sshDir() string { h, _ := os.UserHomeDir(); return filepath.Join(h, ".ssh") }

// writeSSHConfig writes vmgen's own ssh file: one "Host NAME.vmgen" per environment.
func writeSSHConfig() (string, error) {
	if sh.EnvUser() == "" {
		// a "User" line without a name makes ssh refuse the whole config, for every host
		return "", fmt.Errorf("$USER is not set to a plain user name")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	path := filepath.Join(sshDir(), "vmgen.config")
	if err := os.MkdirAll(sshDir(), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path+".tmp", []byte(envs.SSHConfig(registry.Base(), exe)), 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(path+".tmp", path)
}

// refreshSSHConfig keeps the file current after new and rm; it never touches ~/.ssh/config.
func refreshSSHConfig() {
	if _, err := writeSSHConfig(); err != nil {
		ui.Warn("could not update ~/.ssh/vmgen.config: %v", err)
	}
}

func sshIncluded() bool {
	b, _ := os.ReadFile(filepath.Join(sshDir(), "config"))
	return addInclude(string(b)) == string(b)
}

// addInclude puts the Include line first in an ssh config. ssh only reads Include outside Host blocks when it comes
// before them, and it keeps the first value it finds: a setting for every host above the line (AddKeysToAgent yes,
// ForwardAgent yes) would win over what vmgen sets for its machines. So a line that is lower down is moved up.
// The text is returned unchanged when only comments and blank lines come before it.
func addInclude(cfg string) string {
	for _, l := range strings.Split(cfg, "\n") {
		l = strings.TrimSpace(l)
		if l == includeLine {
			return cfg
		}
		if l != "" && !strings.HasPrefix(l, "#") {
			break
		}
	}
	return includeNote + includeLine + "\n\n" + removeInclude(cfg)
}

const includeNote = "# vmgen environments (vmgen ssh-config --remove takes this out)\n"

func removeInclude(cfg string) string {
	cfg = strings.Replace(cfg, includeNote+includeLine+"\n\n", "", 1)
	var out []string
	for _, l := range strings.Split(cfg, "\n") {
		if strings.TrimSpace(l) != includeLine {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func editConfig(fn func(string) string) error {
	path := filepath.Join(sshDir(), "config")
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	next := fn(string(b))
	if next == string(b) {
		return nil
	}
	if len(b) > 0 {
		if err := os.WriteFile(path+".vmgen-backup", b, 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path+".tmp", []byte(next), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func cmdSSHConfig(args []string) error {
	opt := ""
	if len(args) > 0 {
		opt = args[0]
	}
	switch opt {
	case "--print":
		exe, _ := os.Executable()
		fmt.Print(envs.SSHConfig(registry.Base(), exe))
		return nil
	case "--remove":
		if err := editConfig(removeInclude); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("took the vmgen line out of ~/.ssh/config")
		return nil
	case "", "--install":
	default:
		return ui.Die("usage: vmgen ssh-config [--install|--remove|--print]")
	}
	path, err := writeSSHConfig()
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("wrote %s", path)
	if opt == "--install" {
		if err := editConfig(addInclude); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("~/.ssh/config includes it (the old file is at ~/.ssh/config.vmgen-backup)")
	} else if !sshIncluded() {
		ui.Info("ssh does not read it yet; run: vmgen ssh-config --install")
	}
	return nil
}

// openEditor starts the environment, makes sure ssh knows NAME.vmgen, and opens the editor on a folder of
// the project.
func openEditor(args []string, usage string, prepare func(e *envs.Env) error, command func(e *envs.Env, folder string) []string) error {
	e, folder, err := editorTarget(args, usage)
	if err != nil {
		return err
	}
	if _, err := writeSSHConfig(); err != nil {
		return ui.Die("%v", err)
	}
	if !sshIncluded() {
		if err := editConfig(addInclude); err != nil {
			return ui.Die("%v", err)
		}
		ui.Info("added %q to ~/.ssh/config so editors find %s.vmgen", includeLine, e.Name)
	}
	if err := envs.Start(registry.Base(), e, os.Stderr); err != nil {
		return ui.Die("%v", err)
	}
	if prepare != nil {
		if err := prepare(e); err != nil {
			return ui.Die("%v", err)
		}
	}
	warnAgent(e)
	noteFile(e)
	argv := command(e, folder)
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return ui.Die("%s: %v", argv[0], err)
	}
	return nil
}

func firstOnPath(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func cmdCode(args []string) error {
	bin := firstOnPath("code", "codium")
	if bin == "" {
		return ui.Die("VS Code (code) is not on PATH")
	}
	prepare := func(e *envs.Env) error { return e.InstallExtensions(registry.Base()) }
	return openEditor(args, "vmgen code [NAME] [PATH]", prepare, func(e *envs.Env, folder string) []string {
		return []string{bin, "--remote", "ssh-remote+" + e.Name + ".vmgen", folder}
	})
}

func cmdZed(args []string) error {
	bin := firstOnPath("zed", "zeditor")
	if bin == "" {
		return ui.Die("Zed (zed or zeditor) is not on PATH")
	}
	prepare := func(e *envs.Env) error { return e.PrepareZed(registry.Base(), bin, os.Stderr) }
	return openEditor(args, "vmgen zed [NAME] [PATH]", prepare, func(e *envs.Env, folder string) []string {
		return []string{bin, "ssh://" + e.Name + ".vmgen" + folder}
	})
}
