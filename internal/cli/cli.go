// Package cli is vmgen's command line. Commands that have been ported run here in Go; the rest are handed to the bash version.
package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// Version is printed by `vmgen --version`.
const Version = "4.0-go"

type command func(args []string) error

// native holds all supported CLI commands.
var native = map[string]command{
	"config":      cmdConfig,
	"ls":          cmdLs,
	"list":        cmdLs,
	"inventory":   cmdInventory,
	"info":        cmdInfo,
	"ssh-config":  cmdSSHConfig,
	"stop":        cmdStop,
	"rm":          cmdRm,
	"delete":      cmdRm,
	"ssh":         cmdSSH,
	"snapshot":    cmdSnapshot,
	"snap":        cmdSnapshot,
	"snapshots":   cmdSnapshots,
	"snaps":       cmdSnapshots,
	"restore":     cmdRestore,
	"snapshot-rm": cmdSnapshotRm,
	"forward":     cmdForward,
	"resize":      cmdResize,
	"_meta":       cmdMetaSet,
	"clone":       cmdClone,
	"create":      cmdCreate,
	"start":       cmdStart,
	"share":       cmdShare,
	"setup":       cmdSetup,
	"doctor":      cmdDoctor,
	"serve":       cmdServe,
	"images":      cmdImages,
	"releases":    cmdReleases,
	"eject":       cmdEject,
	"push":        cmdPush,
	"pull":        cmdPull,
	"provision":   cmdProvision,
	"dotfiles":    cmdDotfiles,
	"console":     cmdConsole,
	"space":       cmdSpace,
	"kernel":      cmdKernel,
	"hub":         cmdHub,
	"machine":     cmdMachine,
	"box":         cmdBox,
	"container":   cmdContainer,
	"containers":  cmdContainers,
	"k8s":         cmdK8s,
	"lab":         cmdLab,
	"k9s":         cmdK9s,
	"k89":         cmdK9s,
	"_switch":     cmdSwitch,
	"mvm":         cmdMVM,
	"floci":       cmdFloci,
	"termix":      cmdTermix,
	"menu":        cmdMenu,
	"tools":       cmdTools,
	"prune":       cmdPrune,
	"zed":         cmdIDEZed,
	"vscode":      cmdIDEVSCode,
	"code":        cmdIDEVSCode,
	"app":         cmdApp,
	"desktop":     cmdApp,
}

// register adds ported commands from a module's init(): register(cmdFoo, "foo", "f").
func register(fn command, names ...string) {
	for _, n := range names {
		native[n] = fn
	}
}

// Main runs vmgen and returns the process exit code.
func Main(args []string) int {
	// auto-load ssh-agent if not running and we have an ed25519 key
	autoLoadSSHAgent()

	if len(args) > 0 {
		switch args[0] {
		case "--version", "-V", "version":
			fmt.Println("vmgen " + Version)
			return 0
		case "--help", "-h", "help":
			return finish(cmdHelp(args[1:]))
		}
		nixenv.Ensure()
		if fn, ok := native[args[0]]; ok {
			return finish(fn(args[1:]))
		}
		if strings.HasPrefix(args[0], "-") {
			return finish(cmdCreate(args))
		}
	} else {
		nixenv.Ensure()
		if ui.IsTerminal() {
			if len(registry.Names(registry.Base())) > 0 {
				return finish(cmdMenu([]string{}))
			}
			return finish(cmdCreate([]string{}))
		}
		return finish(cmdHelp([]string{}))
	}
	return finish(ui.Die("unknown command '%s' (see: vmgen --help)", args[0]))
}

// autoLoadSSHAgent starts ssh-agent and adds the default ed25519 key if not already loaded.
// It runs silently and only when SSH_AUTH_SOCK is not set and the key exists.
func autoLoadSSHAgent() {
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		return // agent already loaded
	}
	keyPath := filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519")
	if _, err := os.Stat(keyPath); err != nil {
		return // no key to load
	}
	// check if ssh-agent is already running for this user
	if pgrepSSHAgent() {
		return
	}
	// start ssh-agent and capture its output
	out, err := exec.Command("ssh-agent", "-s").Output()
	if err != nil {
		return
	}
	// parse SSH_AUTH_SOCK and SSH_AGENT_PID from ssh-agent output
	// output format: SSH_AUTH_SOCK=/tmp/ssh-xxx/agent.xxx; export SSH_AUTH_SOCK;
	// SSH_AGENT_PID=1234; export SSH_AGENT_PID;
	for _, line := range strings.Split(string(out), ";") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "SSH_AUTH_SOCK=") {
			val := strings.TrimPrefix(line, "SSH_AUTH_SOCK=")
			val = strings.TrimSuffix(val, "export SSH_AUTH_SOCK")
			val = strings.TrimSpace(val)
			os.Setenv("SSH_AUTH_SOCK", val)
		} else if strings.HasPrefix(line, "SSH_AGENT_PID=") {
			val := strings.TrimPrefix(line, "SSH_AGENT_PID=")
			val = strings.TrimSuffix(val, "export SSH_AGENT_PID")
			val = strings.TrimSpace(val)
			os.Setenv("SSH_AGENT_PID", val)
		}
	}
	// add the key
	_ = exec.Command("ssh-add", keyPath).Run()
}

func pgrepSSHAgent() bool {
	// check if any ssh-agent process is running for this user
	out, err := exec.Command("pgrep", "-u", fmt.Sprint(os.Getuid()), "ssh-agent").Output()
	if err != nil {
		return false
	}
	return len(strings.TrimSpace(string(out))) > 0
}

func finish(err error) int {
	if err == nil {
		return 0
	}
	var f *ui.Fatal
	if errors.As(err, &f) {
		if f.Msg != "" {
			fmt.Fprintln(os.Stderr, "error: "+f.Msg)
		}
		return f.Code
	}
	fmt.Fprintln(os.Stderr, "error: "+err.Error())
	return 1
}
