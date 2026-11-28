package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/space"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

// Logins of coding agents, saved once on this computer and handed to the spaces you choose. They are never
// given to "vmgen agent" runs, which use temporary gateway keys.

func init() { register(cmdLogin, "login") }

// Claude's long-lived token from "claude setup-token".
var claudeTokenRe = regexp.MustCompile(`^sk-ant-oat[A-Za-z0-9_-]{70,}$`)

func loginFile(base, name string) string { return filepath.Join(base, ".logins", name) }

func readLogin(base, name string) string {
	b, err := os.ReadFile(loginFile(base, name))
	t := strings.TrimSpace(string(b))
	if err != nil || !claudeTokenRe.MatchString(t) {
		return ""
	}
	return t
}

func saveLogin(base, name, token string) error {
	if err := os.MkdirAll(filepath.Dir(loginFile(base, name)), 0o700); err != nil {
		return err
	}
	_ = os.Remove(loginFile(base, name)) // so the new file gets mode 0600
	return os.WriteFile(loginFile(base, name), []byte(token+"\n"), 0o600)
}

const loginUsage = `usage: vmgen login claude    save the token printed by "claude setup-token" (needs a Claude subscription)
       vmgen login ls
       vmgen login rm claude
Spaces get saved logins only when you ask: vmgen space new FOLDER --agents, or vmgen space agents NAME on`

func cmdLogin(args []string) error {
	base := registry.Base()
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "-h", "--help":
		fmt.Println(loginUsage)
		return nil
	case "ls":
		state := "not saved"
		if readLogin(base, "claude") != "" {
			state = "saved"
		}
		fmt.Println("claude  " + state)
		return nil
	case "rm":
		if len(args) != 1 || args[0] != "claude" {
			return ui.Die("usage: vmgen login rm claude")
		}
		if err := os.Remove(loginFile(base, "claude")); err != nil && !os.IsNotExist(err) {
			return err
		}
		ui.OK("removed. Running spaces keep it until: vmgen space agents NAME on (or off)")
		return nil
	case "claude":
		if len(args) != 0 {
			return ui.Die("do not put the token on the command line: run  vmgen login claude  and paste it")
		}
		var t string
		if ui.IsTerminal() {
			fmt.Println("In another terminal run:  claude setup-token   then paste the token here (it is not shown).")
			t = readSecret("token: ")
		} else {
			b := make([]byte, 512)
			n, _ := os.Stdin.Read(b)
			t = strings.TrimSpace(string(b[:n]))
		}
		if !claudeTokenRe.MatchString(t) {
			return ui.Die("that is not a whole token from claude setup-token (it starts with sk-ant-oat and is one long line; a wrapped copy gets cut off)")
		}
		if err := saveLogin(base, "claude", t); err != nil {
			return err
		}
		ui.OK("saved on this computer. Give it to a space: vmgen space agents NAME on")
		return nil
	}
	return ui.Die("%s", loginUsage)
}

// agentCLIs are installed once into the shared tool store.
var agentCLIs = []struct{ tool, bin string }{
	{"node", ""},
	{"npm:@anthropic-ai/claude-code", "claude"},
	{"npm:opencode-ai", "opencode"},
}

const agentsEnvLine = `[ -f "$HOME/.vmgen-agents.env" ] && . "$HOME/.vmgen-agents.env"`

// agentsScript runs inside the space as its user. paths are the store's bin folders, in agentCLIs order.
// It prints VMGEN:CHANGED when the environment changed, after stopping a running T3 server so that the next
// connection starts one that sees it.
func agentsScript(paths []string, token string) string {
	var env strings.Builder
	env.WriteString("# written by vmgen (space agents); do not edit\n")
	env.WriteString(`export PATH="$HOME/.local/bin:$PATH:` + paths[0] + "\"\n")
	env.WriteString("export DISABLE_AUTOUPDATER=1\n") // the tool store is read-only
	if token != "" {
		env.WriteString("export CLAUDE_CODE_OAUTH_TOKEN=" + sh.Quote(token) + "\n")
	}
	var links strings.Builder
	for i, a := range agentCLIs {
		if a.bin == "" {
			continue
		}
		// a copy you installed yourself is left alone
		fmt.Fprintf(&links, "if [ -L \"$HOME/.local/bin/%[1]s\" ] || [ ! -e \"$HOME/.local/bin/%[1]s\" ]; then ln -sfn %[2]s \"$HOME/.local/bin/%[1]s\"; fi\n",
			a.bin, sh.Quote(paths[i]+"/"+a.bin))
	}
	return fmt.Sprintf(`set -eu
umask 077
mkdir -p "$HOME/.local/bin"
%sf="$HOME/.vmgen-agents.env"
new=$(echo %s | base64 -d)
old=$(cat "$f" 2>/dev/null || true)
printf '%%s\n' "$new" >"$f"
chmod 600 "$f"
for p in .zprofile .profile .bash_profile; do
  [ "$p" = .bash_profile ] && [ ! -f "$HOME/$p" ] && continue
  grep -qsF .vmgen-agents.env "$HOME/$p" || printf '\n%%s\n' %s >>"$HOME/$p"
done
if [ "$new" != "$old" ]; then
  echo VMGEN:CHANGED
  %s
fi
`, links.String(), b64(env.String()), sh.Quote(agentsEnvLine), stopT3Script)
}

// stopT3Script ends a T3 Code server that was started over ssh (spaces have no ps or pkill).
const stopT3Script = `for p in /proc/[0-9]*; do
    case "$(tr '\0' ' ' <"$p/cmdline" 2>/dev/null)" in "$HOME"/.t3/runtime/*" serve "*) kill "${p#/proc/}" 2>/dev/null || true ;; esac
  done`

const agentsOffScript = `set -u
for b in claude opencode; do
  case "$(readlink "$HOME/.local/bin/$b" 2>/dev/null)" in /opt/vmgen-tools/*) rm -f "$HOME/.local/bin/$b" ;; esac
done
if [ -f "$HOME/.vmgen-agents.env" ]; then
  rm -f "$HOME/.vmgen-agents.env"
  ` + stopT3Script + `
fi
`

// asSpaceUser runs a script in the space as its user. The script goes on stdin: it can hold a login, which
// must not show up in process lists or the hub's sudo log.
func asSpaceUser(base string, sp *space.Space, script string) (string, error) {
	if wait, err := space.HubSSH(base, sp.Hub, false, machineReadyScript(sp.Machine)); err == nil {
		_ = wait.Run()
	}
	c, err := space.HubSudo(base, sp.Hub, false, "systemd-run", "--quiet", "--wait", "--collect", "--pipe", "-M", sp.Machine,
		"--uid="+spaceMachineUser(base, sp), "/bin/bash", "-s")
	if err != nil {
		return "", err
	}
	c.Stdin = strings.NewReader(script)
	out, err := c.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func spaceAgentsApply(base string, sp *space.Space) error {
	var paths []string
	var tools []string
	for _, a := range agentCLIs {
		tools = append(tools, a.tool)
	}
	paths, err := storePaths(base, tools)
	if err != nil { // first time: install into the shared store
		ui.Info("installing the agents into the shared tool store (once)")
		if err := toolchain.Install(base, tools, os.Stderr, os.Stderr); err != nil {
			return err
		}
		if paths, err = storePaths(base, tools); err != nil {
			return err
		}
	}
	out, err := asSpaceUser(base, sp, agentsScript(paths, readLogin(base, "claude")))
	if err == nil && strings.Contains(out, "VMGEN:CHANGED") {
		ui.Info("%s: agents updated; reconnect in T3 Code if it was open", sp.Name)
	}
	return err
}

// vmgen space agents NAME on|off
func spaceAgents(base string, sp *space.Space, args []string) error {
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		return ui.Die("usage: vmgen space agents %s on|off", sp.Name)
	}
	if _, err := startMachineOnly(sp); err != nil {
		return err
	}
	if args[0] == "off" {
		if _, err := asSpaceUser(base, sp, agentsOffScript); err != nil {
			return ui.Die("%v", err)
		}
		sp.Agents = ""
		if err := sp.Save(base); err != nil {
			return err
		}
		ui.OK("the saved logins are no longer in %s (a sign-in made inside the space stays)", sp.Name)
		return nil
	}
	if err := spaceAgentsApply(base, sp); err != nil {
		return ui.Die("%v", err)
	}
	sp.Agents = "1"
	if err := sp.Save(base); err != nil {
		return err
	}
	if readLogin(base, "claude") == "" {
		ui.Warn("no Claude login saved yet: run  vmgen login claude  once, then  vmgen space agents %s on", sp.Name)
	} else {
		ui.OK("%s has your Claude login. Anything running in it can read that token", sp.Name)
	}
	return nil
}
