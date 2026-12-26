package cli

// Machines on your own server (internal/envs/remote.go): --on runs a command there, connect makes one of its
// machines reachable as NAME.HOST.vmgen, and _connect is what connect runs on the server.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/ui"
)

func init() {
	register(cmdConnect, "connect")
	register(cmdConnectServer, "_connect")
}

const onUsage = `usage: vmgen --on HOST COMMAND...`

const connectUsage = `usage: vmgen connect [--agent] [--remove] HOST NAME
  Makes the machine NAME on your server HOST reachable from this computer as "ssh NAME.HOST.vmgen", also for
  VS Code and Zed. Connecting starts it when it is stopped. HOST is a tailnet name, user@name or an alias from
  ~/.ssh/config; "ssh HOST vmgen --version" must work. Make the machine first: vmgen --on HOST new ~/code/app
  This gives that one machine this computer's vmgen public key (no private key leaves either computer), takes its
  host key from the server, and adds it to ~/.ssh/vmgen.config. Run it again when the machine was made anew.
  Ports: ssh -N -L 127.0.0.1:3000:localhost:3000 NAME.HOST.vmgen
  --agent    forward your ssh agent into it, so git inside can push. Programs inside can use it while you are connected
  --remove   take the key away from the machine and forget it here`

// sshRun runs ssh; a test puts its own in.
var sshRun = func(args []string, in io.Reader, out, errw io.Writer) error {
	c := exec.Command("ssh", args...)
	c.Stdin, c.Stdout, c.Stderr = in, out, errw
	return c.Run()
}

// on runs a vmgen command on a server.
func on(host string, args []string, tty bool, in io.Reader, out, errw io.Writer) error {
	a, err := envs.SSHArgs(host, args, tty)
	if err != nil {
		return ui.Die("%v", err)
	}
	err = sshRun(a, in, out, errw)
	var x interface{ ExitCode() int }
	if errors.As(err, &x) && x.ExitCode() == 127 {
		// the shell there already said "not found"; a command inside a machine can end with 127 too
		ui.Info("if it is vmgen that %s does not find: install it there, in ~/.local/bin or on the PATH of ssh commands", host)
	}
	return exitCode(err)
}

func cmdOn(args []string) error {
	if len(args) < 2 {
		return ui.Die(onUsage)
	}
	return on(args[0], args[1:], atTerminal(), os.Stdin, os.Stdout, os.Stderr)
}

// limited keeps the first part of what the server says.
type limited struct{ b bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := 64<<10 - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// readGrant takes the last line that is JSON: a shell's startup files there may print first.
func readGrant(text string) (*envs.Grant, error) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	g := &envs.Grant{}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), g); err != nil {
		return nil, fmt.Errorf("the server did not answer as vmgen does (is its vmgen as new as this one?)")
	}
	return g, nil
}

func cmdConnect(args []string) error {
	agent, remove := false, false
	var pos []string
	for _, a := range args {
		switch {
		case a == "--agent":
			agent = true
		case a == "--remove":
			remove = true
		case strings.HasPrefix(a, "-"):
			return ui.Die("%s", connectUsage)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 2 {
		return ui.Die("%s", connectUsage)
	}
	host, name := pos[0], pos[1]
	if err := envs.CheckDest(host); err != nil {
		return ui.Die("%v", err)
	}
	if !envs.ValidName(name) {
		return ui.Die("not an environment name: %q", name)
	}
	base := registry.Base()
	key, err := envs.OwnPublicKey(base)
	if err != nil {
		return ui.Die("%v", err)
	}
	r := envs.Remote{Dest: host, Name: name, Agent: agent}
	if remove {
		err := on(host, []string{"_connect", "--remove", name, key}, false, nil, os.Stderr, os.Stderr)
		if ferr := envs.ForgetRemote(base, r); ferr != nil {
			return ui.Die("%v", ferr)
		}
		refreshSSHConfig()
		if err != nil {
			return ui.Die("forgotten here, but %s still has this computer's key for %s (try again when it answers)", host, name)
		}
		ui.OK("%s on %s no longer takes this computer's key", name, host)
		return nil
	}
	said := &limited{}
	// no terminal: it would mix the server's progress messages into the answer
	if err := on(host, []string{"_connect", name, key}, false, nil, said, os.Stderr); err != nil {
		return err
	}
	g, err := readGrant(said.b.String())
	if err != nil {
		return ui.Die("%v", err)
	}
	r.User = g.User
	if r.Agent && g.Try {
		return ui.Die("%s is a try machine: it does not get your ssh agent", name)
	}
	if err := envs.SaveRemote(base, r, g.HostKey); err != nil {
		return ui.Die("%s answered with something that is not right: %v", host, err)
	}
	if _, err := writeSSHConfig(); err != nil {
		return ui.Die("%v", err)
	}
	if !sshIncluded() {
		if err := editConfig(addInclude); err != nil {
			return ui.Die("%v", err)
		}
		ui.Info("added %q to ~/.ssh/config", includeLine)
	}
	ui.OK("connected: ssh %s", r.Alias())
	if folder := g.Folder; strings.HasPrefix(folder, "/") && clean(folder) == folder {
		// the server's words: quoted, so a folder cannot add commands to a line that is copied
		fmt.Printf("  VS Code  code --remote ssh-remote+%s %s\n  Zed      zed %s\n",
			r.Alias(), sh.Quote(folder), sh.Quote("ssh://"+r.Alias()+folder))
	}
	return nil
}

// cmdConnectServer is `vmgen _connect [--remove] NAME KEY`, run over ssh by another computer's connect. Only
// the answer goes to stdout.
func cmdConnectServer(args []string) error {
	remove := len(args) > 0 && args[0] == "--remove"
	if remove {
		args = args[1:]
	}
	if len(args) != 2 {
		return ui.Die("usage: vmgen _connect [--remove] NAME KEY (used by vmgen connect)")
	}
	base := registry.Base()
	e, err := envs.Load(base, args[0])
	if err != nil {
		return ui.Die("%v", err)
	}
	if remove {
		if err := envs.RemoveKey(base, e, args[1], os.Stderr); err != nil {
			return ui.Die("%v", err)
		}
		return nil
	}
	g, err := envs.AllowKey(base, e, args[1], os.Stderr)
	if err != nil {
		return ui.Die("%v", err)
	}
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
