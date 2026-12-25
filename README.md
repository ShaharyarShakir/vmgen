<h1 align="center"><img src="docs/cover.svg" width="100%" alt="vmgen: a small machine for each project, ready in seconds"></h1>
<p align="center">A small Debian machine for each project, ready in seconds.<br>
Your code stays in its folder on this computer; tools, servers and databases run inside the machine.</p>
<p align="center">
<a href="https://github.com/ShaharyarShakir/vmgen/actions/workflows/ci.yml"><img src="https://github.com/ShaharyarShakir/vmgen/actions/workflows/ci.yml/badge.svg?branch=main" alt="ci"></a>
<a href="https://github.com/ShaharyarShakir/vmgen/actions/workflows/doctor.yml"><img src="https://github.com/ShaharyarShakir/vmgen/actions/workflows/doctor.yml/badge.svg?branch=main" alt="doctor"></a>
</p>

![A Node project: vmgen up makes its machine, its server answers on localhost here, then the dashboard](docs/demo.gif)

A real recording, with Node and the base disk already downloaded ([as a video](docs/demo.mp4)). The first machine ever takes a
few minutes longer.

| | |
|---|---|
| 🚀 **One command** | `vmgen up` reads the project's files, shows a plan, makes the machine and opens a shell |
| 🔒 **Kept apart** | a virtual machine, not a container; it does not reach this computer's localhost or your other files |
| 🧪 **Code you do not trust** | `vmgen try URL` runs it with nothing of yours, and removes the machine afterwards |
| 🧰 **Tools once** | Node, Rust, Python, Go and more are downloaded once and shared, read-only, by all machines |
| 🐘 **Databases** | postgres, redis, mysql, mongodb and others, with `--service` or from your compose file |
| 🔌 **Ports by themselves** | a server inside shows up on localhost here while it listens |
| 📌 **The same for everyone** | `vmgen.yaml` and `vmgen.lock` pin exact versions of tools and services |
| 🖥️ **Editors and windows** | VS Code and Zed over ssh; `--with gui` and `--with gpu` show programs on your desktop |
| 📸 **Snapshots and clones** | save, restore, or copy a whole machine for another folder |
| 😴 **Light** | stops by itself when idle and gives memory back after a build |

## Install

Linux on x86_64 with KVM (`/dev/kvm`).

- **With Nix**, from a checkout: `nix build .#vmgen`, then `./result/bin/vmgen`. It brings QEMU and the rest.
- **The release**, a single static program:

  ```
  gh release download -R ShaharyarShakir/vmgen -p '*linux-amd64.tar.gz'
  tar -xzf vmgen-*-linux-amd64.tar.gz -C ~/.local/bin
  ```

  It needs QEMU, virtiofsd and passt from your distribution ([which ones](#other-linux-distributions)). On NixOS it fetches
  them itself.

- **The installer**, `install.sh` in this repository: `sh install.sh` checks this computer first and lists what is missing, with
  the package line for your distribution (apt, dnf or pacman), then installs the release to `~/.local/bin` (checked against
  `SHA256SUMS`) and runs `vmgen doctor`. It never installs packages itself. `--check` only reports, `--version vX.Y.Z`,
  `--dir DIR`, `--no-doctor`, `--uninstall`. It needs `curl` (or `gh`). Without a checkout:
  `curl -fsSL https://raw.githubusercontent.com/ShaharyarShakir/vmgen/main/install.sh | sh` (add `-s -- --check` to only look).

Then `vmgen doctor` makes a throwaway machine and says what works.

## Commands

```
cd ~/projects/web && vmgen up                        # finds what the project needs, asks, makes it, opens a shell
vmgen new . --with node                              # or say it yourself: environment "web" for this folder, about 2.3 s
                                                     # (in a Git repository: for the whole repository)
vmgen new web ~/projects/web --with node -p 3000     # the same with a name and folder given
vmgen new                                            # search your projects for the folder
vmgen clone web ../web-fix                           # the same machine again, for another Git worktree
vmgen shell web                                      # a shell in the project folder inside
vmgen save web                                       # write vmgen.yaml + vmgen.lock: others get the same machine
vmgen apply | vmgen upgrade                          # follow a changed vmgen.yaml | take newer versions
vmgen allow web 5432                                 # let it reach this computer's localhost:5432
vmgen try https://github.com/owner/repo              # code you do not trust: a machine that is removed afterwards
vmgen run web -- pnpm test                           # one command; its exit code comes back
vmgen cp web:/tmp/log.txt . | vmgen cp a.json web:   # files outside the project folder, in and out (also try machines)
vmgen ls | stop web | start web | rm web
vmgen info web | vmgen stats                         # one environment in full | what the running ones use now
vmgen set web --with rust --apt libpq-dev -p 3000,5432   # change it later (tools apply at once)
vmgen log web                                        # its console, when something does not start
vmgen snap web before-upgrade | snaps web | restore web before-upgrade   # disk snapshots
vmgen code web | vmgen zed web                       # the project inside, in VS Code or Zed
vmgen cache | vmgen cache prune                      # what downloads take (shared cache, each machine's layer); delete them
vmgen tools prune                                    # delete tool versions in the shared store that no machine uses
vmgen reset [-y] [--keep-downloads]                  # remove every environment and all of vmgen's files: start from scratch
vmgen tray                                           # an icon in the bar's tray: click = the dashboard window, right click = menu
vmgen code | vmgen code web src/api                  # search for the environment and folder, or name it
vmgen code .                                         # this folder, in the environment it belongs to
vmgen ssh-config --install                           # "ssh web.vmgen" for anything else (scp, rsync, other editors)
vmgen                                                # full-screen dashboard
vmgen search redis                                   # presets, services, tools and Debian packages
```

## vmgen up

One command for a project, the first time and every time after. The first time it reads the project's files, shows
what it found and where, and asks. Then it writes `vmgen.yaml`, makes the machine and opens a shell (`--code` or `--zed`:
that editor). Later it starts the machine and brings it up to date when `vmgen.yaml` changed. In scripts add `-y`.

- **Tools** from package.json (`engines`, `packageManager`, the lock file), go.mod, Cargo.toml and rust-toolchain,
  pyproject.toml and requirements.txt, build.zig, CMake, Maven, Gradle, Foundry and Anchor, in the top folder and two levels
  below. `.nvmrc`, `.python-version`, `.tool-versions` and `mise.toml` decide the version.
- **Setup**: the project's install command, only when `node_modules` or `.venv` is not there yet.
- **Databases and other services** from the compose file: postgres, redis, mariadb, mysql, mongo, rabbitmq, nats, mailpit, meilisearch,
  rustfs and minio (as rustfs) become services. Version, user and password are vmgen's own, so it tells
  you what the compose file had.
- **devcontainer.json**: image, known features, variables, VS Code extensions, and the create and start commands. Its
  Dockerfile, mounts, Docker options and `initializeCommand` are not used; `up` lists what it left out.
- It only reads, and runs nothing on this computer. A folder with more than 6 projects counts as a collection, and only its top
  folder is looked at.

## vmgen try

For code you do not trust. `vmgen try https://github.com/owner/repo` or `vmgen try ./download` makes a machine,
clones or copies the code into it, and opens a shell. Leaving the shell removes the machine (`--keep` keeps it, and so
does running it in a script).

- **Nothing shared:** the code is only on the machine's disk. No folder of yours, no cache it can write (the tool
  store is read-only), no git settings, ssh agent, microphone, GPU, windows or localhost ports. A copied folder
  leaves out `node_modules`, `target`, `.venv` and `.env` files.
- **Network:** cut off, except a proxy vmgen runs here for Debian, GitHub and the package registries of npm, PyPI,
  crates.io, Go, RubyGems, Packagist (PHP), Hex (Elixir) and NuGet (.NET). Composer clones from GitHub unless you allow
  `api.github.com`, which is faster.
  `--allow-site HOST`, or `vmgen allow NAME --site HOST` at once. Programs that ignore `http_proxy` reach nothing;
  there is no DNS (a lookup fails at once) and no ssh out. It never connects to private addresses.
- **Tools:** read from the project's files, but only vmgen's presets and common tools. Its `vmgen.yaml`, services
  and setup commands are not used; the setup commands are shown for you to run.
- **Still possible:** an allowed site such as GitHub can be sent data (the machine has nothing of yours). Its
  servers appear on localhost here. It is a virtual machine, not a promise against a QEMU or kernel flaw. Opening
  it in VS Code or Zed trusts the machine more than a shell does: do not.

## vmgen cp

`vmgen cp SRC... DST` copies files and folders between this computer and a machine; the side in a machine is `NAME:PATH`,
and paths there start in the project folder. It is for files outside the project folder, and for `vmgen try` machines,
which share no folder with this computer. It starts a stopped machine.

- **Names** work as with `cp`: into DST when that is a folder, otherwise DST is the new name. A file that exists is
  replaced only with `--force`; a folder that exists is never added to.
- **Coming out**, what a machine sends is not trusted. It is written only under the name you gave; a copy with names
  that lead out of the folder is refused and removed; links that lead out, devices and pipes are left out and listed;
  setuid is dropped. A copy stops before this computer's disk has less than 1 GiB free.
- **Going in**, all of a folder is copied, also `.env` files, which `vmgen try FOLDER` leaves out.
- **Still possible:** the files themselves are a stranger's. A copied folder can hold a `.git` with settings that run
  programs, so look before you use git, an editor or a build in it.

## The project file

Commit `vmgen.yaml` and `vmgen.lock`, and `vmgen new .` gives everyone the same machine. `vmgen save` writes both
from a machine you have, or write the file by hand. Every line is optional:

```yaml
with: [node, zig@0.13]          # presets (vmgen sets) and mise tools
apt: [libpq-dev]                # Debian packages
services: [postgres]
ports: [3000]                   # always forwarded; others are while something listens
allow: [11434]                  # ports of your computer's localhost it may reach
memory: 4096
cpus: 4
idle: 30
env: {DATABASE_URL: "postgres://postgres:dev@localhost:5432/app"}
setup:                          # once, in the project folder, after the machine is made
  - pnpm install
start:                          # in the background, at every start (vmgen log NAME start)
  - pnpm dev
extensions: [dbaeumer.vscode-eslint]   # put into VS Code's server inside by vmgen code
```

- **`vmgen.lock`** has the exact version and checksum of each tool, and the exact image of each service. vmgen writes
  it. If a publisher later serves something else under a locked version, vmgen refuses it. Rust has no checksum
  there (rustup checks its own downloads). Tools behind `latest` or `22` stay where they are until `vmgen upgrade`;
  this holds for machines without a file too.
- **Not locked:** Debian packages. They come from Debian 13 as it is that day, which only gets fixes. `nightly`
  and `beta` toolchains are not locked either.
- **After a change** (yours or from `git pull`), `vmgen start`, `shell` and `code` say so; `vmgen apply` makes the machine
  follow. The lists are whole: what you added with `vmgen set` or `vmgen allow` and is not in the file goes away.
  `setup` runs again only when its commands changed.
- **Files from strangers:** all commands run inside the machine. What reaches out of it is asked first: localhost
  ports, the GPU, windows, the microphone, and tools from outside mise's own list (they are installed on this
  computer). `--trust` says yes in scripts. `--git` is yours, so it is never in the file.

## Picking instead of typing

At a terminal, what you leave out is searched for: type a few letters, `enter`.

- `vmgen new` without a folder lists your project folders: the current one first, then the folders `zoxide`
  knows (most used first), then other Git repositories up to 5 folders below home. Folders that already have an
  environment are not listed. `vmgen new .` does not ask.
- A path works where a name does (`vmgen code .`, `vmgen shell .`, `vmgen stop .`; not `rm`): it means the
  environment whose project holds that folder.
- `vmgen tray` puts one icon in the system tray (StatusNotifierItem and dbusmenu over the session bus, written in
  `internal/dbus`, no library). **A click on the icon opens the dashboard in a small window of its own** (a terminal
  at 84x26 characters, class `vmgen`; the next click closes it); the right button shows the menu. On Hyprland the tray
  adds the rule that floats and centres the class `vmgen` (Lua `hyprctl eval` on 0.55, the `windowrule` text of 0.53
  and of older versions); on another compositor add your own rule for the class `vmgen`. The menu lists the environments (the icon's small square is yellow when something runs, orange when one is paused, grey when all are stopped);
  each has Start/Stop/Resume, Open in VS Code or Zed, Shell and Logs (these two open a terminal window: `$TERMINAL`, else kitty, foot, alacritty, ghostty, wezterm, gnome-terminal, konsole or xterm, with the window class `vmgen` so a compositor rule can float it). "Add environment…" runs `vmgen new` (the folder search) and "Open dashboard" the dashboard in such a window. It reads the state files every 2 s and runs `vmgen` for
  actions; failures show as a desktop notification. It registers again when the bar restarts. `vmgen tray --install` makes it a systemd user service that starts at login (`--remove` undoes it); or use your
  compositor's autostart (`exec-once = vmgen tray`). A second copy refuses to start. Notifications: a machine QEMU
  paused (critical, stays until closed) and one that stopped by itself or from a command. Checked against Noctalia's tray protocol
  with `busctl` (menu, start, stop, quit), not by looking at the bar; the terminal entries are checked as the commands they build, plus one real kitty window.
- `vmgen code` and `vmgen zed` ask for the environment when you give no name (and there is more than one), then
  for the folder of the project, when it has any. The one you are in is first, otherwise the whole project.
- A path after the name skips the search: relative to where you are when that is inside the project, otherwise
  to the project's top. It cannot lead out of the project.
- Hidden folders, `node_modules`, `target`, `vendor`, `dist`, `build`, `venv` and links are not listed.

Scripts, pipes and `VMGEN_PLAIN=1` are never asked and behave as before.

### TAB in your shell

`vmgen completion bash|zsh|fish` prints a script that completes commands, environments, snapshots, options, and
presets, tools and services (also in lists: `--with node,ru`). The script asks `vmgen` itself at each TAB, so it stays
right after an update. It starts nothing and uses no network.

- **NixOS and Home Manager**, with the flake's package in `environment.systemPackages`, `users.users.NAME.packages` or
  `home.packages`: the scripts are in the package. It needs `programs.bash.completion.enable` (on by default),
  `programs.zsh.enable` or `programs.fish.enable`.
- **bash** otherwise: `source <(vmgen completion bash)` in `~/.bashrc` (NixOS: `programs.bash.interactiveShellInit`).
- **zsh** otherwise: `source <(vmgen completion zsh)` in `~/.zshrc`, after `compinit` (NixOS:
  `programs.zsh.interactiveShellInit`, or Home Manager's `programs.zsh.initContent`).
- **fish** otherwise: `vmgen completion fish > ~/.config/fish/completions/vmgen.fish`.

`make install` does not touch your shell's files, so after it use the lines for your shell.

## For scripts

`vmgen ls`, `info` and `stats` take `--json`. They only read: nothing is started, and the idle time goes on. Fields
may be added later, but these keep their names and meaning. Lists are `[]` when empty.

| Command | Returns | Fields |
| --- | --- | --- |
| `vmgen ls --json` | a list | `name`, `state` (`stopped`, `running` or `paused`), `reason` (QEMU's word for a pause, such as `io-error`), `folder`, `try`, `with`, `git`, `ports` (`inside`, `here`, `always`: from `-p`), `ssh` (`NAME.vmgen`) |
| `vmgen info [NAME] --json` | one object | the same as `ls`, and `tools` (`spec`, `name`, `version`: `""` when it has no exact one), `packages`, `repo` (the `.git` folder of `--repo`, or `""`), `services` (`name`, `image`, `port`), `allow`, `sites` (of a try machine), `variables` (names only), `extensions`, `memory_mib`, `cpus`, `idle_minutes` (0: never), `snapshots` (`name`, `taken`; `null` when they could not be read), `disk_bytes`, `cache_bytes`, `file_changed` (`vmgen apply` is due), `base`, `created` |
| `vmgen stats [NAME] --json` | a list of the running machines, or the named one in any state | `name`, `state`, `reason`, `uptime_seconds`, `disk_bytes`, `cache_bytes`, and `qemu`, `helpers` and `total`, each with `processes`, `memory_bytes`, `cpu_seconds` (since they started) and `cpu_percent` (over one second; 100 is one processor) |

`vmgen stats` reads `/proc` here. The helpers are the folder servers, the network, and the forwarding of ports and
windows. They have the machine's memory mapped too; it is counted once, with QEMU. Your own `vmgen shell` and editor
connections are not counted. Disk is the machine's own disk with its snapshots, without the shared base disk.

## The dashboard

Run `vmgen` with no arguments in a terminal. The machines are on the left (also "new machine" and "this computer":
its load, vmgen's disk use and the shared tools). The selected machine has the tabs **Info, Tools, Services, Ports
and Log**.

| Key | Does |
| --- | --- |
| `a` or `/` | one search over presets, services, mise tools and Debian packages: type, `space` ticks, `enter` shows what will happen, `enter` again does it; the search and ticks are gone afterwards |
| `enter` | opens a shell |
| `s` | starts or stops |
| `u` | updates a machine whose `vmgen.yaml` changed |
| `o` / `z` | open VS Code / Zed (asking which folder) |
| `p` | takes a snapshot |
| `x` | removes the ticked item |
| `d` | deletes the machine |
| `?` | lists the keys |

In a new machine's Folder field, `enter` or typing searches your projects. A command's output shows at the bottom
while it runs, and stays when it failed. The Debian package list (13 MB from deb.debian.org) is fetched on the first
search and at most weekly, into `~/.vms/.host`.

## How it works

[The machine](#the-machine) · [Projects and editors](#projects-and-editors) · [Network and isolation](#network-and-isolation) ·
[Windows, sound and GPU](#windows-sound-and-gpu) · [Presets, languages and services](#presets-languages-and-services) · [The helper](#the-helper)

### The machine

- **Base disk, once.** The official Debian 13 cloud image (checksum checked), grown to 32G, with build tools, git,
  ssh and your user (same name, uid and gid as here). Built by booting it once; takes about 1.5 to 2 minutes. It is
  rebuilt only when vmgen's guest scripts change (`vmgen base --refresh` for a newer Debian).
- **One small disk per environment** (qcow2 on top of the base). Deleting it never touches the project folder.
- **QEMU microvm** with the cloud-hypervisor kernel, systemd inside. ssh answers about 2.2 s after start (the guest
  boots in 1.5 s; units it does not need, such as binfmt, the EFI mount and RSA host keys, are off).
- **Folders over virtiofs:**
  - the project folder at the same path inside (and `/workspace`), read-write;
  - the shared tool store `$VMGEN_HOME/.tools`, read-only, at `/opt/vmgen-tools`;
  - one shared download cache (`cargo`, `pnpm`, `go`, `uv`, `apt`...) at `/var/cache/vmgen`.
- **Tools** are installed once with mise on this computer and used by every environment. `--with` takes the sets
  from `vmgen sets` (node, python, rust, go, c, zig, java, deno, ruby, php, elixir, dotnet, kernel, embedded,
  ethereum, solana, gui, gpu) or any mise tool (`zig@0.13`, `terraform`, `github:owner/repo`). `--apt` adds Debian
  packages inside.
- **Memory:** `-m` is the most the machine can use. Freed memory goes back to this computer (virtio-balloon free
  page reporting). An idle environment (no logins, no connections) powers off after `--idle` minutes (default 30);
  `vmgen shell`, `run` or an ssh connection starts it again.
- **Giving memory back after a build:** page cache and scattered free pages stay with the machine after a build.
  When it goes quiet (load under 0.3 for a minute after being busy), it drops its cache, packs free memory and hands
  it back: 930 MiB went to 290 MiB about 2 minutes after a cargo build.
- **Snapshots** are qcow2 snapshots of the environment's own disk (installed packages, home, `/etc`), taken live.
  Not in them: the project folder (on this computer; use git) and the settings from `vmgen set`.
- **Clones** (`vmgen clone NAME FOLDER`): a second machine for another folder, with the settings and disk contents
  of the first: packages, service data, the home folder inside.
  - Only the machine's own layer is copied (blocks are shared on btrfs and XFS), after a check that there is room.
  - A running machine is copied as it is at one moment and goes on.
  - The clone gets its own ssh host key, machine id and host name before it is reachable.
  - It starts without snapshots, the first one's download layer, `-p` ports, allowed localhost ports and git
    access; `clone` says which of these it left out.
  - The old project path inside leads to the new project. Presets such as `gui`, `gpu` and `mic` stay. The
    project's setup runs again.
  - For a Git worktree, see **Git worktrees** below.
- **Paused machines:** QEMU pauses a machine when it cannot write its disk, for example when this computer's disk
  is full. `vmgen ls` says so; `vmgen start` (or shell, run, an editor) resumes it once 1 GB is free.
- **Several commands at once** (an editor and a shell waking the same machine): each waits for the one before it,
  and says so after a second. A start that was cut short, or a machine vmgen lost track of, is picked up by the next
  `start`, `shell`, `run` or `stop`.

### Projects and editors

- **Git repositories:** `vmgen new` in a folder inside a Git repository makes the environment for the repository's
  top folder (named after it), as the earlier vmgen did. A repository at your home folder (dotfiles) does not count.
  `vmgen shell` and `vmgen run` start in the folder you are in when it is part of the project, otherwise in the
  project folder.
- **Git and GitHub** (`--git` on `new`, or `vmgen set NAME --git`; `--without git` turns it off):
  - your global Git name, email and defaults are inside (copied again at each start; `git config --global` inside
    wins);
  - `vmgen shell`, `run`, VS Code and Zed carry your ssh agent, so push and pull work over ssh;
  - your private key stays on this computer, but while you are connected any program inside can use the agent;
  - the agent needs your key: `ssh-add` once per login, or `AddKeysToAgent yes` in `~/.ssh/config`;
  - HTTPS credentials, commit signing and your global gitignore are not passed in.
- **Git worktrees:** a worktree's history is in the main repository's `.git`, outside the project folder. `--repo`
  (`new`, `up`, `clone`, `set`; at a terminal they ask) shares that `.git` at the same path.
  - Writable are only `objects`, `refs`, `logs` and the worktree's own folder; hooks, settings and other worktrees
    are read-only.
  - Work inside: commit, switch, merge, stash, rebase, fetch, push and tag.
  - Not inside: `git gc`, `git config`, `git worktree add`, saving a new branch's upstream and deleting a branch git
    has packed; do those here. (`git worktree add` inside fails, but can leave its new branch behind.)
  - **Risk:** programs inside can damage or delete the repository's branches and history, so keep it pushed. As in
    every project folder, they can also change the worktree's own `.git` file, so git run here in that folder trusts
    what the machine wrote.
  - `vmgen set NAME --without repo` takes it back. Where programs may not make user namespaces, git inside can only
    read.
- **Zed:** `vmgen zed` downloads Zed's remote server for the version of your `zed`/`zeditor` from Zed's GitHub
  release (sha256 checked against GitHub's digest), keeps one copy in the cache and links it into `~/.zed_server`
  inside. Needed because zed.dev does not serve every version (nixpkgs Zed 1.3.6 gets "not found").
- **Edits made here reach file watchers inside** (vite, tsc -w, nodemon, cargo watch), so hot reload works from an
  editor on this computer. The shared folder alone does not do that: the machine sees the new file but gets no
  event.
  - The helper watches the project folder here and has the machine write zero bytes to the changed file, which its
    watchers do notice; content and modification time stay.
  - Not watched: `.git`, `node_modules`, `target`, virtual environments and framework caches, and more than 8192
    folders (`vmgen start` says when a limit is reached). Not for try machines.
  - A folder made here while a watcher runs: vite, nodemon and others built on chokidar look into it; cargo watch,
    bacon and TypeScript 7's `tsc -w` do so after a restart. `tsc -w` 7 does not hear of a file deleted here.
- **Ports forward themselves:** start a server inside and `http://localhost:PORT` works here, also when it listens
  only on the machine's localhost. A port taken here gets the next free one; `vmgen ls` shows it as `3000>3001`.
  Ports under 1024 and from 32768 up (editor and language servers) are left alone.

### Network and isolation

- **Network:** passt, run as you. From this computer everything is reached on 127.0.0.1 only: ssh (a random port),
  the `-p` ports, and every port a program inside listens on. The machine can reach the internet.
- **What a machine cannot reach:** servers on this computer's localhost. When a project needs one, such as a
  database that runs here, `vmgen allow NAME 5432` makes that port its own `localhost:5432` inside, at once;
  `--remove 5432` takes it back.
  - The machine's network runs in a namespace of its own (pasta) with a firewall rule (nftables) that refuses every
    address this computer has. A server here that listens on all addresses, as Docker publishes ports unless told
    `127.0.0.1:5432:5432`, is not reachable through the LAN, Docker or VPN address.
  - Name lookups, the internet and other computers on your local network work as before.
  - Addresses that appear after the machine started are not in the rule until its next start.
  - Where pasta or nft is missing or the system does not allow user namespaces, passt runs alone and those
    addresses stay reachable; `vmgen doctor` says which. (passt needs one for itself: on Ubuntu see below.)
- **What machines share:** the read-only tool store and the downloads.
  - Programs a project installs (`cargo install`, `pnpm add -g`) and cargo's and pnpm's settings stay in its own
    machine.
  - The shared downloads are read by every machine but written by none: a machine sees them with a layer of its own
    on top (overlayfs, `envs/NAME/cache-layer`), so what it downloads stays in it, and a hostile project cannot
    change a package or a program (Solana's platform-tools) another one uses. The cost: a new download is made once
    per machine, not once for all.
  - Without user namespaces the machine writes into the shared folder, and `vmgen start` says so. The servers of the
    shared folders run in a sandbox that shows them only their folder, where the system allows user namespaces.

### Windows, sound and GPU

- **Windows** (`--with gui`, or `vmgen set NAME --with gui`): a Wayland program started inside, from a shell, `run`
  or an editor, opens its window on this desktop, titled `[NAME]`.
  - It works for any language or toolkit that speaks Wayland, with OpenGL and Vulkan **drawn by the CPU** (Vulkan on
    the GPU: see below). X11-only programs do not show.
  - It needs a Wayland desktop and waypipe 0.9 here (with Nix, vmgen builds Debian's 0.9.2 once; 0.11 broke Vulkan
    programs).
  - **Trust:** a machine with windows can talk to your desktop: the clipboard, and on a desktop without the Wayland
    security context protocol also things such as reading the screen. Give it only to projects you trust.
- **Microphone** (`--with mic`): a program inside can record from this computer's microphone. It is captured here
  only while something inside records, and sound goes one way: the machine cannot reach this computer's sound
  server, and nothing it plays is heard. Any program in such a machine can record while it runs. `VMGEN_MIC=NODE`
  picks another PipeWire source than the default. Needs `pw-record` here.
- **GPU** (`--with gpu`, or `vmgen set NAME --with gpu --restart`): Vulkan inside runs on this computer's GPU
  (virtio-gpu, Venus). It includes `gui`. OpenGL stays on the CPU.
  - Each frame of a window is copied back, so a simple program is no faster; heavier drawing is up to several times
    faster and uses much less CPU.
  - Such a machine boots its own Debian kernel, which takes a few seconds longer.
  - **It is less isolated:** programs inside talk to this computer's graphics driver. Tried on Intel graphics only.
- **Building GUI apps** needs their headers too, which `gui` does not add. A GPUI 0.2 app built with
  `--with gui,rust --apt libxkbcommon-dev,libxkbcommon-x11-dev,libwayland-dev,libvulkan-dev,libfontconfig-dev,libfreetype-dev,libx11-xcb-dev,libxcb1-dev,libzstd-dev,libasound2-dev,cmake,clang`
  (give it `-m 4096 -c 4`).

### Presets, languages and services

- **Presets** (`--with`, `vmgen sets`): `tauri`, `gpui`, `speech`, `containers`, `node`, `rust` and more. Each is a
  small file; put your own in `~/.vms/presets/NAME.preset`, with `key: value` lines: `about`, `tools`, `apt`,
  `services`, `include` (other presets), `check`. `vmgen doctor --presets NAME...` tries them.
- **Kernel and embedded work:**
  - `--with kernel` has what building Linux needs, and QEMU to boot the result inside. Give it `-m 4096 -c 4`.
  - QEMU inside emulates; add `-accel kvm -cpu host` for KVM (when this computer allows nested virtualization; in a
    machine made before 2026-12-25 run `sudo chmod 666 /dev/kvm` after each start).
  - `--with embedded` has the bare-metal ARM compiler, `gdb-multiarch`, OpenOCD and QEMU for ARM (about 1 GB).
  - USB devices are not passed into a machine, so flashing or debugging a board from inside is not possible: do that
    from this computer, with the file from the project folder.
- **PHP and Elixir** are Debian's versions (PHP 8.4, Elixir 1.18), as other versions would have to be compiled.
- **Services** (`--service postgres,redis`, on `new` or `set`; `--without redis` takes one out): containers in one
  Podman pod inside, started with the machine and reached on localhost. Data stays until `vmgen rm`. A running
  service does not keep the machine awake (`vmgen set NAME --idle 0`). Docker does not work inside.

  | Service | Notes |
  | --- | --- |
  | postgres, mariadb, mysql | password `dev` |
  | redis, mongodb, meilisearch | |
  | rabbitmq | `guest`/`guest`, web page on 15672 |
  | nats | without JetStream |
  | mailpit | SMTP on 1025, web page on 8025 |
  | rustfs | S3 storage on 9000, web page at `localhost:9001/rustfs/console/`, both keys `rustfsadmin` (MinIO is no longer maintained) |

  Your own: `~/.vms/services/NAME.service` with `image`, `port`, `env`, `volume`, and `ports` for more ports
  (`ports: 8025 8026`).

### The helper

One `vmgen _watch NAME` process per running machine, holding an ssh connection into it. It does the port forwarding,
the windows and the edit watching above; its log is `envs/NAME/helper.log`. It does not keep an idle machine on; an
open window or a connected port does.

## Files

```
$VMGEN_HOME (default ~/.vms)
  envs/NAME/          env.json, disk.qcow2, guest/ (settings it reads at boot), console.log, qemu.log
  envs/NAME/cache/    a try machine's own downloads; refused: the sites it did not get
  envs/.bases/        base disks by key, setup.log of the last build
  envs/.images/       the Debian image     envs/.kernel/   the kernel     envs/.ssh/   vmgen's ssh key
  .tools/             shared mise store (envs/NAME.toml pins each environment's tools)
  .cache/             shared download caches
```

## Other Linux distributions

vmgen needs `/dev/kvm` (x86_64) and a few host programs. With Nix it brings them itself:

```
git clone git@github.com:ShaharyarShakir/vmgen.git && cd vmgen && nix profile install .
```

Without Nix, install the distribution's packages and build the binary (`make build && make install`):

```
sudo apt install qemu-system-x86 qemu-utils virtiofsd passt nftables fdisk openssh-client          # Debian 13
sudo dnf install qemu-system-x86-core qemu-img virtiofsd passt nftables util-linux openssh-clients # Fedora
sudo pacman -S qemu-system-x86 qemu-img virtiofsd passt nftables util-linux openssh                # Arch
```

virtiofsd must be 1.11 or later and passt 2024_10_30 or later. On Ubuntu use Nix: 24.04
ships older ones, and on 26.04 the AppArmor profile of its passt refuses vmgen's socket. If `/dev/kvm` says permission
denied: `sudo usermod -aG kvm $USER`, then log out and in.

**Ubuntu** (24.04 and later) lets a program make user namespaces only when it has an AppArmor profile, and programs from
Nix have none. passt then stops with `Failed to sandbox process` and no machine starts. Allow them:

```
echo 'kernel.apparmor_restrict_unprivileged_userns=0' | sudo tee /etc/sysctl.d/60-vmgen.conf && sudo sysctl --system
```

This lifts the limit for every program, as on Debian, Fedora and Arch, which do not have it. vmgen needs it for its own
isolation: the firewall in front of this computer's addresses, the folder servers' sandbox and the cache layers.

## Check it

`vmgen doctor` makes a throwaway environment, checks tools, file ownership, watchers, the caches, DNS, stop and start,
prints timings, and removes it.

GitHub Actions: `ci.yml` runs vet, gofmt, the tests with the race detector, a static build, govulncheck, `nix flake check`
and `nix build .#vmgen` on every pull request and push to main. `doctor.yml` boots real machines: `vmgen doctor` on an
Ubuntu runner, for pull requests that touch what makes a machine, every push to main, and by hand
(`gh workflow run doctor.yml`). When a check fails, doctor keeps the machine's logs in `envs/.doctor-logs/`.

## The demo

`docs/demo.sh` records it again (with [vhs](https://github.com/charmbracelet/vhs)) from `docs/demo.tape`, using a throwaway
project.

## The site

The documentation site is in `site/` (Astro Starlight), its pages in `site/src/content/docs/`. `vmgen up` in this repository makes a
machine with Go and Node; inside it `npm --prefix site run dev` shows the site on http://localhost:4321/vmgen/, and `run build`
fails on a broken internal link. The Commands and Presets pages are made from the program: after changing a help text, a preset or a
service, run `go test ./internal/cli -run TestSitePages -update` (the tests fail until you do). `site.yml` publishes it to GitHub Pages on every push to main that changes it.

## Releases

Pushing a tag such as `v0.2.0` runs `.github/workflows/release.yml`: tests, a static linux-amd64 build with the tag as
`vmgen --version`, then a GitHub release with `vmgen-TAG-linux-amd64.tar.gz` and `SHA256SUMS`. Tags are made by the owner.

## Build

`go` comes from the flake: `nix develop --command sh -c 'go vet ./... && go test ./... && make build && make install'`.
Dependencies are vendored. Host programs: qemu, virtiofsd, passt (with pasta), nftables, util-linux (sfdisk), openssh, mise
(on NixOS vmgen fetches them with nix-shell the first time).

## License

[Apache License 2.0](LICENSE). The libraries in `vendor/` keep their own licenses.
