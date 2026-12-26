---
title: Commands
description: Every vmgen command and its options, as vmgen prints them.
editUrl: false
# made by: go test ./internal/cli -run TestSitePages -update
# the help is up to 120 characters wide, so the page takes the room of the table of contents
tableOfContents: false
head:
  - tag: style
    content: ":root { --sl-content-width: 60rem; } .expressive-code { --ec-codeFontSize: 0.78rem; }"
---

This is the text that `vmgen COMMAND --help` prints. `vmgen` alone opens [the dashboard](/vmgen/guides/dashboard/).

Where a command takes `NAME`, a path works too: `vmgen shell .` is the machine of the folder you are in. `vmgen rm` is the exception, and takes only names.

| | |
| --- | --- |
| Everyday | [up](#up) · [try](#try) · [new](#new) · [shell](#shell) · [run](#run) · [ls](#ls) · [start](#start) · [stop](#stop) · [rm](#rm) |
| Change a machine | [set](#set) · [allow](#allow) · [apply](#apply) · [save](#save) · [upgrade](#upgrade) |
| Your own server | [connect](#connect) |
| Copy and go back | [cp](#cp) · [clone](#clone) · [snap](#snap) · [snaps](#snaps) · [restore](#restore) · [snap-rm](#snap-rm) |
| Editors and desktop | [code](#code) · [zed](#zed) · [ssh-config](#ssh-config) · [tray](#tray) |
| Look inside | [info](#info) · [stats](#stats) · [log](#log) · [search](#search) · [sets](#sets) |
| vmgen itself | [doctor](#doctor) · [tools](#tools) · [cache](#cache) · [base](#base) · [reset](#reset) · [completion](#completion) |

## Everyday

### up

```text
usage: vmgen up [FOLDER] [-y] [--git] [--repo] [--trust] [--code | --zed | --no-shell]

  Everything a project needs, in one command. The first time it finds out what the project uses, shows the plan,
  writes vmgen.yaml, makes the machine and opens a shell in it. After that it starts the machine, brings it up
  to date with a changed vmgen.yaml, and opens a shell.

  It reads package.json, go.mod, Cargo.toml, pyproject.toml and the like, version files, the compose file (for
  databases) and devcontainer.json. A vmgen.yaml that is there is used as it is.

  -y, --yes     do not ask about the plan (needed in scripts)
  --git         your git settings, and your ssh agent while you are connected
  --repo        for a Git worktree: share its repository too, so git works inside (vmgen new --help). Without
                it you are asked when the machine is made; -y alone leaves it out
  --trust       say yes to what the project asks of this computer (vmgen apply --help)
  --code, --zed open that editor instead of a shell
  --no-shell    only get it running
```

### try

```text
usage: vmgen try URL|FOLDER [--with SET,TOOL...] [--apt PKG,...] [--allow-site HOST,...] [--keep] [-n NAME] [-m MiB] [-c CPUS]

  Run code you do not trust. It gets a machine of its own, with a shell, and the machine is removed when you
  leave that shell (--keep, or running this in a script, keeps it).

  An https URL is cloned inside; a folder is copied in, without node_modules, target, .venv and .env files.
  Nothing on this computer is shared with it: no folder, no writable cache, no git settings or ssh agent, no
  microphone, GPU, windows or localhost ports. Its vmgen.yaml is not followed and its setup commands are not run.

  It reaches only Debian, GitHub and the package registries of npm, PyPI, crates.io, Go, RubyGems, Packagist, Hex
  and NuGet, through a proxy vmgen runs here.
  Programs that do not use the http_proxy variables reach nothing. --allow-site adds a site ("*.example.com"
  for its subdomains); inside a running one: vmgen allow NAME --site HOST. An allowed site can be sent data.

  A server it starts is reachable on localhost here, as with every environment: treat it as a stranger's.
```

### new

```text
usage: vmgen new [NAME] [FOLDER] [--with SET,TOOL...] [--apt PKG,...] [--service NAME,...] [--git] [--repo] [-p PORT,...] [-m MiB] [-c CPUS] [--idle MIN]
       vmgen new .            an environment for this folder, named after it
       vmgen new ~/code/app   an environment for that folder, named after it

  NAME          lower case letters, digits and -, up to 31 (default: from the folder's name)
  A vmgen.yaml in the project says what the machine has; what you give here is added to it, and -p, -m, -c and
  --idle win over it. --trust says yes to what the file asks of this computer (vmgen apply --help).

  FOLDER        project folder; the same path inside, also /workspace. Without one, at a terminal you search
                your projects (this folder comes first); in a script it is this folder
  -n, --name    the name, when the folder comes first
  --with        sets (vmgen sets) or any mise tool: node,rust or zig@0.13,github:owner/repo
  --apt         extra Debian packages
  --service     containers that run inside and start with the machine: postgres,redis (vmgen sets)
  --git         your git name, email and defaults inside, and your ssh agent while you are connected, so you
                can push. Keys stay here, but programs inside can use the agent during that time
  --repo        for a Git worktree: share its repository's .git too, so git works inside. Commits, branches and
                history can be written there; hooks, settings and other worktrees only read. At a terminal it
                asks (--no-repo: no)
  -p, --ports   always forward these ports from 127.0.0.1 here (a server on one of them listens on 0.0.0.0).
                Without it, any port a program inside listens on (1024-32767) is forwarded while it listens
  -m, --memory  most memory in MiB (default 2048; what it does not use goes back)
  -c, --cpus    (default 2)
  --idle        stop after this many minutes without logins or connections (default 30, 0 never)
```

### shell

```text
usage: vmgen shell NAME              a shell inside (starts it when stopped)
```

### run

```text
usage: vmgen run NAME -- COMMAND     run one command in the project folder inside
```

### ls

```text
usage: vmgen ls [--json]             environments and whether they run
```

### start

```text
usage: vmgen start | stop NAME       stop also happens by itself when idle (--idle, default 30 minutes);
                                     start also resumes a machine QEMU paused (for example on a full disk)
```

### stop

```text
usage: vmgen start | stop NAME       stop also happens by itself when idle (--idle, default 30 minutes);
                                     start also resumes a machine QEMU paused (for example on a full disk)
```

### rm

```text
usage: vmgen rm [-y] NAME...         delete the environment and its disk; the project folder stays
```

## Change a machine

### set

```text
usage: vmgen set NAME [--with SET,TOOL...] [--without SET,TOOL...] [--apt PKG,...]
                      [--service NAME,...] [--git] [--repo] [-p PORT,...|none] [-m MiB] [-c CPUS] [--idle MIN] [--restart]

  --git gives your git settings and, while you are connected, your ssh agent; --without git takes it back.
  --repo shares the repository of a Git worktree, so git works inside (vmgen new --help); --without repo takes it back.
  Tools, packages, services, --git and --idle apply at once (a stopped environment is started to install packages).
  Ports, memory, CPUs and --repo apply at the next start; --restart does that now.
```

### allow

```text
usage: vmgen allow NAME [PORT...]         let it reach these ports of this computer, as its own localhost:PORT
       vmgen allow NAME --remove PORT...  take them back
       vmgen allow NAME                   list them
       vmgen allow NAME --site HOST...    a try machine (vmgen try): let it reach this site too
       vmgen allow NAME --remove-site HOST...

  An environment cannot reach servers on this computer's localhost. A project that needs one, such as a
  database that runs here, gets that port only. It applies at once.
```

### apply

```text
usage: vmgen apply [NAME] [--restart] [--trust]

  Makes the environment what its project's vmgen.yaml and vmgen.lock say (NAME: this folder's when left out).
  --restart  also restart it when ports, memory or CPUs changed
  --trust    say yes to what the file asks of this computer (localhost ports, GPU, desktop, microphone, tools from
             outside mise's list); without it you are asked
```

### save

```text
usage: vmgen save [NAME] [--force]

  Writes the environment to vmgen.yaml and vmgen.lock in its project folder, so others get the same with
  "vmgen new .". --force replaces a vmgen.yaml that is there.
```

### upgrade

```text
usage: vmgen upgrade [NAME] [--restart]

  Takes the newest versions of the environment's tools and services within what was asked for ("node@22" stays
  22), and writes them to the project's vmgen.lock if it has a vmgen.yaml.
```

## Your own server

### connect

```text
usage: vmgen connect [--agent] [--remove] HOST NAME
  Makes the machine NAME on your server HOST reachable from this computer as "ssh NAME.HOST.vmgen", also for
  VS Code and Zed. Connecting starts it when it is stopped. HOST is a tailnet name, user@name or an alias from
  ~/.ssh/config; "ssh HOST vmgen --version" must work. Make the machine first: vmgen --on HOST new ~/code/app
  This gives that one machine this computer's vmgen public key (no private key leaves either computer), takes its
  host key from the server, and adds it to ~/.ssh/vmgen.config. Run it again when the machine was made anew.
  Ports: ssh -N -L 127.0.0.1:3000:localhost:3000 NAME.HOST.vmgen
  --agent    forward your ssh agent into it, so git inside can push. Programs inside can use it while you are connected
  --remove   take the key away from the machine and forget it here
```

## Copy and go back

### cp

```text
usage: vmgen cp [--force] SRC... DST

  Copy files and folders between this computer and a machine. NAME:PATH is a path in the machine NAME; the other
  side is here. It starts the machine when it is stopped.

  vmgen cp notes.txt web:              into the project folder of web
  vmgen cp ~/data web:/tmp/data        a folder, whole
  vmgen cp try-repo:dist/app.js .      out of a try machine
  vmgen cp web:/var/log/a.log web:/etc/hosts ./here

  Paths inside start in the project folder; ~/ is your home there. When DST is a folder, the copy goes into it under
  its own name; otherwise DST is the new name. A file here called a:b is ./a:b.
  Modes and times are kept, setuid is not. A link you name is followed; one in a folder is copied as a link, and
  coming out only when it stays in that folder.
  A file that exists is replaced only with --force. A folder that exists is never added to.

  What comes out of a try machine is still a stranger's: look before you run it, or use git in it.
```

### clone

```text
usage: vmgen clone NAME FOLDER [-n NEWNAME] [--git] [--repo]

  A second environment for another folder, such as another Git worktree of the project, with the settings and the
  disk contents of NAME: installed packages, data of the services, your home folder inside. NAME may run meanwhile;
  its disk is copied as it is at one moment. The new one is named after FOLDER, or -n.

  Not copied: the project folder, snapshots, the downloads NAME made into its own cache layer, fixed ports (-p),
  allowed ports (vmgen allow) and git access. It gets its own ssh host key and machine id. The project's setup
  commands run again, as the folder is another one.

  --git   your git settings, and your ssh agent while you are connected
  --repo  FOLDER is a Git worktree: share its repository too, so git works inside (vmgen new --help). At a terminal
          it asks (--no-repo: no)
```

### snap

```text
usage: vmgen snap NAME [LABEL]       save its disk (default label: date and time); works while it runs
```

### snaps

```text
usage: vmgen snaps NAME              its snapshots
```

### restore

```text
usage: vmgen restore [-y] NAME LABEL put it back to a snapshot (stops it first; the project folder is not in snapshots)
```

### snap-rm

```text
usage: vmgen snap-rm NAME LABEL...   delete snapshots
```

## Editors and desktop

### code

```text
usage: vmgen code|zed [NAME] [PATH]  open the project inside in VS Code or Zed (over ssh; starts it when stopped).
                                     At a terminal you search what is left out: the environment, and the folder
                                     NAME may be a path, here and in shell, run, start, stop, set, log, info, stats and
                                     snap commands (not rm): "vmgen code ." is this folder in its environment
```

### zed

```text
usage: vmgen code|zed [NAME] [PATH]  open the project inside in VS Code or Zed (over ssh; starts it when stopped).
                                     At a terminal you search what is left out: the environment, and the folder
                                     NAME may be a path, here and in shell, run, start, stop, set, log, info, stats and
                                     snap commands (not rm): "vmgen code ." is this folder in its environment
```

### ssh-config

```text
usage: vmgen ssh-config [--install|--remove|--print]   ~/.ssh/vmgen.config ("ssh NAME.vmgen"); --install adds its
                                     Include line to ~/.ssh/config (code and zed do that themselves)
```

### tray

```text
usage: vmgen tray                    an icon in the system tray (Noctalia, Waybar, KDE): environments, start, stop,
                                     open in VS Code or Zed, shell, logs, add, dashboard, and a notice when one pauses
                                     or stops; stays until you quit it. vmgen tray --install: start at login (systemd), --remove
```

## Look inside

### info

```text
usage: vmgen info [NAME] [--json]

  Everything about one environment (NAME: this folder's when left out). It does not start it. Of the project's
  variables only the names are shown, and its setup and start commands are not.
```

### stats

```text
usage: vmgen stats [NAME] [--json]

  What the running environments use on this computer now, or one of them, also when it is stopped. It is read
  here, not inside, so nothing is started and the idle time goes on.

  CPU      over about one second; 100% is one processor
  MEMORY   what QEMU and its helpers (folder servers, network, port and window forwarding) hold here
  DISK     its own disk with its snapshots, without the shared base disk
  CACHE    what it downloaded for itself, on top of the shared downloads
```

### log

```text
usage: vmgen log NAME [LINES]        the end of its console (boot messages), when something does not start;
                                     "vmgen log NAME start": output of the project's start commands
```

### search

```text
usage: vmgen search WORD...          find presets, services, tools and Debian packages to add
```

### sets

```text
usage: vmgen sets                    the ready-made sets for --with (node, python, ruby, c, kernel, embedded, gui...)
```

## vmgen itself

### doctor

```text
usage: vmgen doctor [--keep]         make a test environment, check everything, report timings, remove it
       vmgen doctor --presets NAME...  try presets in throwaway environments (a few minutes each)
```

### tools

```text
usage: vmgen tools ls
       vmgen tools add TOOL[@VER]...  (e.g. node, go, rust, zig, c, python, java)
       vmgen tools rm TOOL...
       vmgen tools update
       vmgen tools prune [-y]   delete versions no machine uses
       vmgen tools caches
```

### cache

```text
usage: vmgen cache                   what the downloads take: the shared cache and each machine's own layer
       vmgen cache prune [-y]       delete them all (they download again when needed); needs every machine stopped
       vmgen tools prune [-y]       delete tool versions in the shared store that no machine uses
```

### base

```text
usage: vmgen base [--refresh]        build the shared base disk now (new does it when needed); --refresh: newest Debian
```

### reset

```text
usage: vmgen reset [-y] [--keep-downloads]
  Removes every environment (stopped first) and everything vmgen keeps in $VMGEN_HOME: the base disks, the
  Debian image, the tool store and the download cache, so the next vmgen new starts from nothing.
  Stays: your project folders (also their vmgen.yaml and vmgen.lock) and your own preset and service files
  in $VMGEN_HOME/presets and $VMGEN_HOME/services.
  --keep-downloads   keep the tool store and the download cache (.tools, .cache): faster to start again
  -y                 do not ask
```

### completion

```text
usage: vmgen completion bash|zsh|fish

  Prints the completion script for a shell. To turn it on:
  bash   in ~/.bashrc:  source <(vmgen completion bash)
  zsh    in ~/.zshrc, after compinit:  source <(vmgen completion zsh)
  fish   vmgen completion fish > ~/.config/fish/completions/vmgen.fish
  The Nix package installs them itself.
```
