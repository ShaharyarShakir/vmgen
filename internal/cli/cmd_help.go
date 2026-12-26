package cli

import (
	"fmt"
	"slices"
	"strings"
)

func init() {
	register(cmdHelp, "help")
}

// UsageText is `vmgen help`.
const UsageText = `vmgen - development environments, each a small Debian VM

usage: vmgen                         full-screen dashboard (also: vmgen ui; VMGEN_PLAIN=1 prints this help)
       vmgen up [FOLDER] [-y]        start here: finds out what the project needs (its own files, compose file,
                                     devcontainer.json), shows the plan, makes the machine, opens a shell;
                                     later it starts and updates it (vmgen up --help)
       vmgen try URL|FOLDER          run code you do not trust in a machine that is removed afterwards: no shared
                                     folder or cache, and only package registries and GitHub are reachable
                                     (vmgen try --help)
       vmgen new [NAME] [FOLDER] [--with SET,TOOL...] [--apt PKG...] [--git] [--repo] [-p PORTS] [-m MiB] [-c CPUS] [--idle MIN]
       vmgen new                     no FOLDER: search your projects for one (in a script: this folder)
       vmgen new . --repo            in a Git worktree: share its repository too, so git works inside
       vmgen new .                   an environment for this folder (or its Git repository), named after it (-n NAME).
                                     A vmgen.yaml in the folder says what it has
       vmgen clone NAME FOLDER [-n NEWNAME] [--git] [--repo]   a second environment for another folder (a Git worktree of the
                                     same project), with the settings and disk contents of NAME, which may run
       vmgen ls [--json]             environments and whether they run
       vmgen info [NAME] [--json]    one environment in full: tools and versions, services, ports, limits, snapshots, disk
       vmgen stats [NAME] [--json]   memory, processor, disk and uptime of the running ones now, measured from here
       vmgen shell NAME              a shell inside (starts it when stopped)
       vmgen run NAME -- COMMAND     run one command in the project folder inside
       vmgen cp [--force] SRC... DST copy files and folders in or out; the side in a machine is NAME:PATH
                                     (vmgen cp web:/tmp/log.txt . ; also for try machines; vmgen cp --help)
       vmgen start | stop NAME       stop also happens by itself when idle (--idle, default 30 minutes);
                                     start also resumes a machine QEMU paused (for example on a full disk)
       vmgen snap NAME [LABEL]       save its disk (default label: date and time); works while it runs
       vmgen snaps NAME              its snapshots
       vmgen restore [-y] NAME LABEL put it back to a snapshot (stops it first; the project folder is not in snapshots)
       vmgen snap-rm NAME LABEL...   delete snapshots
       vmgen set NAME [--with ...] [--without ...] [--apt ...] [--git] [--repo] [-p PORTS|none] [-m MiB] [-c CPUS] [--idle MIN] [--restart]
                                     change it later (vmgen set --help)
       vmgen apply [NAME] [--restart]   make it what the project's vmgen.yaml and vmgen.lock say now
       vmgen save [NAME]             write vmgen.yaml and vmgen.lock from it, so others get the same machine
       vmgen upgrade [NAME]          newest versions of its tools and services (they never change by themselves)
       vmgen allow NAME [PORT...]    let it reach these ports of this computer's localhost (it reaches none by
                                     itself); --remove PORT... takes them back. --site HOST: a try machine may reach it
       vmgen log NAME [LINES]        the end of its console (boot messages), when something does not start;
                                     "vmgen log NAME start": output of the project's start commands
       vmgen rm [-y] NAME...         delete the environment and its disk; the project folder stays
       vmgen reset [-y] [--keep-downloads]  delete every environment and all of vmgen's files, to start from scratch
       vmgen search WORD...          find presets, services, tools and Debian packages to add
       vmgen sets                    the ready-made sets for --with (node, python, ruby, c, kernel, embedded, gui...)
       vmgen code|zed [NAME] [PATH]  open the project inside in VS Code or Zed (over ssh; starts it when stopped).
                                     At a terminal you search what is left out: the environment, and the folder
                                     NAME may be a path, here and in shell, run, start, stop, set, log, info, stats and
                                     snap commands (not rm): "vmgen code ." is this folder in its environment
       vmgen ssh-config [--install|--remove|--print]   ~/.ssh/vmgen.config ("ssh NAME.vmgen"); --install adds its
                                     Include line to ~/.ssh/config (code and zed do that themselves)
       vmgen --on HOST COMMAND...    run a vmgen command on your server, over ssh (vmgen --on box ls, vmgen --on box
                                     shell web). HOST is a tailnet name, user@name or ssh alias; paths are the server's
       vmgen connect [--agent] [--remove] HOST NAME   "ssh NAME.HOST.vmgen" and editors for a machine on your server
                                     (vmgen connect --help)
       vmgen tray                    an icon in the system tray (Noctalia, Waybar, KDE): environments, start, stop,
                                     open in VS Code or Zed, shell, logs, add, dashboard, and a notice when one pauses
                                     or stops; stays until you quit it. vmgen tray --install: start at login (systemd), --remove
       vmgen tools ls|add|rm|update|prune|caches   the shared tool store (mise) every environment reads; prune deletes
                                     versions no machine uses
       vmgen cache [prune]           what downloads take (shared cache, each machine's layer); prune deletes them all
       vmgen completion bash|zsh|fish   the script that completes commands, names and options with TAB
       vmgen base [--refresh]        build the shared base disk now (new does it when needed); --refresh: newest Debian
       vmgen doctor [--keep]         make a test environment, check everything, report timings, remove it
       vmgen doctor --presets NAME...  try presets in throwaway environments (a few minutes each)

How it works: one base disk (Debian 13, build tools, your user) is built once. Each environment is a
small disk on top of it plus its own settings; it boots in about 2 seconds. The project folder is at the
same path inside as here (and /workspace). Tools come read-only from the shared store at /opt/vmgen-tools,
downloads (cargo, npm, pnpm, go, uv, apt) go to one shared cache. Memory the machine does not use goes back.
File watchers inside (vite, tsc -w, cargo watch) notice edits you make on this computer too.
--git: your git name, email and defaults inside, and your ssh agent while you are connected (keys stay here).
It cannot reach servers on this computer's localhost, except ports you allow (vmgen allow NAME PORT).
A port a program inside listens on is reachable on localhost here by itself; with --with gui, its Wayland
windows open on this desktop (drawn by the CPU; --with gpu draws Vulkan on this computer's GPU).

Everything lives in $VMGEN_HOME (default ~/.vms): envs/NAME, envs/.bases, .tools, .cache.`

// usages are the commands with a longer help text of their own; the others have their lines in UsageText.
var usages = map[string]string{
	"allow": allowUsage, "apply": applyUsage, "cache": cacheUsage, "clone": cloneUsage, "completion": completionUsage, "connect": connectUsage,
	"cp": cpUsage, "info": infoUsage, "new": newUsage, "reset": resetUsage, "save": saveUsage, "set": setUsage,
	"stats": statsUsage, "tools": toolsUsage, "try": tryUsage, "up": upUsage, "upgrade": upgradeUsage,
}

// commandHelp is what `vmgen CMD --help` prints; "" when there is none. The site's command page is made from it too.
func commandHelp(cmd string) string {
	if a, ok := aliases[cmd]; ok {
		cmd = a
	}
	if u, ok := usages[cmd]; ok {
		return u
	}
	const margin = "       "
	var out []string
	mine := false
	for _, l := range strings.Split(UsageText, "\n") {
		l, isCommand := strings.CutPrefix(strings.TrimPrefix(l, "usage: "), "vmgen ")
		if !isCommand {
			l, isCommand = strings.CutPrefix(l, margin+"vmgen ")
		}
		switch {
		case isCommand:
			use, _, _ := strings.Cut(strings.ReplaceAll(l, " | ", "|"), " ")
			mine = slices.Contains(strings.Split(use, "|"), cmd)
			l = "vmgen " + l
		case strings.HasPrefix(l, margin+" "):
			l = strings.TrimPrefix(l, margin)
		default:
			mine = false
		}
		if mine {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "usage: " + strings.Join(out, "\n"+margin)
}

func cmdHelp(args []string) error {
	fmt.Println(UsageText)
	return nil
}
