# vmgen

Create and manage cloud-init VMs on top of [quickemu](https://github.com/quickemu-project/quickemu).
Run `vmgen` for a menu (or the create wizard when there are no VMs yet), or use subcommands:

```
vmgen -d ubuntu:24.04 -n web-1 -f 8080:80 --cockpit     # create, non-interactive
vmgen ls | start | stop | ssh | info | rm [NAME]
vmgen clone SRC [DST]        vmgen snapshot|snapshots|restore|snapshot-rm [NAME] [TAG]
vmgen push [NAME] ./proj [DEST] [--watch]    vmgen pull NAME /remote/path [LOCAL]
vmgen share add NAME ./code [/mnt/code] [--ro]    vmgen share ls | rm [NAME] [TAG]
vmgen ssh-config --install   # then: ssh NAME, scp, rsync, VS Code Remote-SSH
vmgen ls --json | info NAME --json   # stable machine-readable output, no secrets (needs jq)
vmgen create ... --script setup.sh --env KEY=VALUE    vmgen provision NAME script.sh
vmgen plan | apply [-f vmgen.toml] [--prune] [--replace]    vmgen export > vmgen.toml    vmgen resize NAME --ram 8G
vmgen forward add|ls|rm NAME HOST:GUEST [--restart]    # open ports after creation
vmgen serve                  # web UI + API + terminals on http://vmgen.localhost:8765
vmgen releases               vmgen --help
```

VMs live in `$VMGEN_HOME` (default `~/vms`). gum is used for the interactive UI when available and a
terminal is attached; otherwise plain bash prompts. `VMGEN_PLAIN=1` forces the plain prompts.

## Install with Nix (flake)

```bash
cd ~/01__git_repos/vmgen
nix flake lock                      # first time only: creates flake.lock (pins nixpkgs)
nix run path:. -- ls                # try it without installing
nix profile install path:.          # installs 'vmgen' into your profile: instant start, no nix-shell
```

`path:.` (instead of `.`) avoids Nix ignoring files that are not `git add`-ed. Upgrade with `nix profile upgrade vmgen`
after changing the code. In a NixOS / home-manager flake:
`inputs.vmgen.url = "path:/home/you/01__git_repos/vmgen";` then add `inputs.vmgen.packages.${system}.default` to
`environment.systemPackages` (or `home.packages`).

The package wraps the script with every tool it needs (qemu, quickemu, gum, virtiofsd, ttyd, rsync, jq, python3, ...), so
nothing is fetched at start-up. `vmgen service install` then points the systemd unit at the stable profile path
(not a store path that upgrades replace); if vmgen is not in a profile it warns, and you re-run `service install` after upgrades.
`nix develop` gives a shell with the same tools plus shellcheck; `nix flake check` runs the test suite.
Running straight from a checkout (`./vmgen`, `make install`) still works through its `nix-shell` line.

## Layout

```
vmgen              entry point: nix-shell shebang, sources lib/*.sh in order, calls main
lib/core.sh        constants, shared state, cleanup trap, tiny helpers
lib/ui.sh          gum / plain UI layer (messages, prompts, spinner, banner)
lib/registry.sh    the VM registry in $BASE: names, metadata, ports, conf writers, pick_vm
lib/images.sh      release discovery and cloud image URL resolution
lib/ssh.sh         ssh keys, booting a VM, waiting for ssh / cloud-init
lib/wizard.sh      interactive create wizard and plan summary
lib/create.sh      vmgen create
lib/manage.sh      ls / start / stop / ssh / info / rm
lib/snapshot.sh    snapshots
lib/clone.sh       clone
lib/sshconfig.sh   managed ~/.ssh/vmgen.conf (one Host block per VM), opt-in Include line
lib/transfer.sh    push / pull / --watch (rsync over the VM's ssh port)
lib/menu.sh        interactive main menu
lib/cli.sh         usage text and command dispatch (main)
tests/             run.sh (integration + unit tests), stubs/ (fake quickemu, qemu-img, ssh, ...), fixtures/
```

Files only define functions (plus a few globals in `core.sh`, `ui.sh`, `wizard.sh`, `ssh.sh`), so any module
can be sourced on its own in a test, with `curl` or other tools replaced by shell functions.

## Adding a command

1. Put `cmd_foo()` in an existing module, or a new `lib/foo.sh`.
2. A new file must be added to the module list in `vmgen`.
3. Add `foo` to both `case` statements in `main()` (`lib/cli.sh`) and a line to `usage()`.
4. Add a test in `tests/run.sh`.

## Tests

```
make test          # or: bash tests/run.sh
```

Runs entirely against stubs: no network, no VMs, nothing outside a temp dir. The gum wizard test runs only
when `gum` and `python3` are on PATH. `VMGEN=/path/to/other/vmgen SKIP_UNITS=1 bash tests/run.sh` runs the
integration tests against another build.

## Files and folders

- `vmgen push web-1 ./project` copies the folder into the VM's home; `./project/` copies its contents.
  `--exclude PAT`, `--gitignore`, `--delete` (mirror) and `-n` (dry run) are supported; `--watch` re-syncs on every change.
  Pair it with a snapshot for throwaway test runs: `snapshot` -> `push` -> run tests -> `restore`.
- `vmgen pull web-1 /var/log/app ./logs` copies the other way.
- rsync is installed in new VMs by default, and installed on first use in older ones.
- `vmgen ssh-config --install` writes `~/.ssh/vmgen.conf` and adds one `Include` line at the top of `~/.ssh/config`
  (a backup is kept; a symlinked config is never touched, the line is printed instead). After that the file is
  kept up to date on create, clone and rm. `--remove` undoes it.

### Live host folders (virtiofs)

`vmgen share add web-1 ~/code` mounts the folder at `/mnt/code` in the VM; edits are instant both ways, nothing is
copied. `--ro` makes it read-only. Shares apply at boot, so on a running VM do `stop` then `start`.

How it works: one rootless `virtiofsd` per share (started before the VM, stopped after it), the QEMU arguments are
passed through quickemu's `extra_args` config key (shared guest RAM via memfd + a NUMA node, then a
`vhost-user-fs-pci` device per share), and the guest mounts with `mount -t virtiofs` plus an `fstab` line
(`nofail`, marked `# vmgen-share`). Shares are listed in `~/vms/NAME.shares`; clones do not inherit them.

- The VM user is assumed to be uid/gid 1000 (cloud-init's first user). If your host uid differs, virtiofsd maps
  guest 1000 to you; override with `VMGEN_GUEST_UID` / `VMGEN_GUEST_GID`.
- Only the VM user's ids are mapped, so root inside the VM cannot write to the share.
- Needs the guest kernel to have virtiofs (Ubuntu, Fedora, Arch do; check Debian genericcloud).
- Tested against stubs only. First real run: `vmgen share add NAME DIR && vmgen stop NAME && vmgen start NAME`,
  then `ssh NAME 'ls /mnt/<tag>'`. Logs: `~/vms/NAME/virtiofsd-TAG.log` and `~/vms/NAME/vmgen.log`.

> **Web UI (Go version).** `vmgen serve` now serves a redesigned UI built into the binary: Overview, Virtual machines (with a detail page and snapshots), Workspaces, Hubs & nodes, Containers & boxes, Kubernetes, Snapshots & backups, Jobs (cancel and clear) and Settings. Create forms open in dialogs and explain a bad value in the dialog before anything runs. Pages for git, extensions, environments and the browser terminal are not part of the Go UI yet, so the descriptions of those below apply to the old bash UI only.

## Dashboard (`vmgen`)

`vmgen` (or `vmgen ui`) opens a full-screen dashboard: overview graphs and storage, spaces, VMs,
microVMs, the toolchain catalogue (everything mise can install) and the output of what you started.
Keys are listed at the bottom; the mouse works too. It reads vmgen's files and changes them only by
running `vmgen` commands, which Activity shows. Shells and ssh take over the terminal and return.
Quitting does not stop a command that is already running, but its output is lost.

## Environments: layers in a microVM (`vmgen env`)

    vmgen env layers                                  # ready-made: build, node, ethereum, solana
    vmgen env new dapp ~/projects/dapp -l ethereum -p 8545
    vmgen env shell dapp                              # boots, shell in /workspace; exit powers off

A layer is `apt:PACKAGE`, `mise:TOOL[@VERSION]`, `image:REF=/PATH` (copied out of any container image),
a ready-made name, or your own `~/.vms/layers/NAME.layer` of Containerfile lines. podman builds the
layers once into a disk image; each environment boots it in its own QEMU microVM with only a small
qcow2 of its own changes, and the project folder shared read-write. No container runs. x86_64 and KVM
only. An environment is up only while its `shell` or `run` is open (no background mode or ssh yet).
Build scripts in layers run with podman as you; only use layers you trust.

## Web UI (`vmgen serve`)

Keep it running in the background (systemd user service, started at boot): `vmgen service install`, then open the URL
it prints once; your browser remembers it, and `http://localhost:8765/` is then always there. The token is saved in
`~/.config/vmgen/token` (mode 600) so it survives restarts; `vmgen service url|status|logs -f|restart|uninstall`.
Per-VM **Logs** (live, filterable, pausable): the QEMU/quickemu output, each virtiofsd log, and the guest's journal over ssh.


The web UI has four pages: Machines (tiles, filter, kind badges, create form with an image picker), Images, Declarative, and a per-VM Console
(a VNC client in the browser, for installers and for VMs without ssh). `vmgen serve` prints a URL like `http://vmgen.localhost:8765/?token=...`; open it once (the token is traded for a cookie, set only for that name: cookies on `127.0.0.1` would also reach every program listening there, including servers forwarded from spaces).
You get the machine list (live), start / stop / delete, a create form, a jobs panel with the CLI output, and a
per-VM detail pages, and terminals that open in their own browser tab. **Detail page** (click a machine's name): overview and clone, live metrics (QEMU CPU and memory from the host's `/proc`,
guest load/memory/disk/uptime over ssh, sparklines while the page is open), port forwards (add/remove), shared folders
(add/remove, read-only option), snapshots (take/restore/delete), and that VM's activity log. Changes that need a boot-time
restart have a "restart now" checkbox. The interface follows your system theme: dark by default, with a light theme when the
system asks for one (terminals, logs and the console stay dark).

`GET /api/vms` and `/api/vms/NAME/metrics` and `/api/vms/NAME` return the same JSON as `vmgen ls --json`
(send `Authorization: Bearer TOKEN`).

It is a small Python server (`serve/server.py`, standard library only, htmx vendored) that runs the vmgen CLI for
every action, so the CLI stays the single source of truth. Terminals are single-use `ttyd` sessions running
`vmgen ssh NAME`.

Security (single user, this machine): binds to 127.0.0.1 only (there is no option to change that); every request
needs the token; the Host header must be localhost/127.0.0.1 on our port (DNS rebinding); POSTs need a same-origin
`Origin` and the cookie is `SameSite=Strict` (CSRF); ttyd listens on a random loopback port, checks the origin, allows
one client and exits when the tab closes; all arguments are validated and passed without a shell.
Set `VMGEN_SERVE_TOKEN` for a fixed token, `--port N` to change the port.

## Provisioning scripts (like EC2 user data)

```bash
vmgen create -d ubuntu:24.04 -n web-1 --script setup.sh --env DB_NAME=app     # runs once, on first boot
vmgen provision web-1 more.sh --env TOKEN=abc                                 # run a script now, as root
```

- `--script FILE` (repeatable) runs once as root on first boot, in order, **after** packages are installed and Cockpit is set up.
  A script without a shebang is run with `/bin/bash`. The wizard asks for one too; the web UI has a script box on the create
  form and a "Run a script" box on each VM's page.
- Each script's output goes to `/var/log/vmgen-script-NN-name.log` in the VM and its exit status to
  `/var/lib/vmgen/scripts/NN-name.exit`. vmgen reports how each one went once the VM is up. A failing script does **not**
  fail the VM (same as EC2): you get a warning with the end of its log.
- `--env KEY=VALUE` (repeatable) become variables inside the scripts (stored in `/var/lib/vmgen/env`, mode 600; values with
  quotes are safe). The scripts and values are also kept in `~/vms/NAME/user-data` (mode 600), so don't put secrets
  there you would not keep on disk.
- Limits: text only, up to 100 KB per script. `vmgen provision` needs the VM running and streams the script's output;
  its exit status becomes vmgen's.
- Not supported yet: raw cloud-config passthrough (`--user-data`), and scripts that must run on every boot (use a systemd unit
  or cron from your script).

## Images: cloud-init, installer ISOs, prebuilt disks

`vmgen images` lists everything `vmgen create -d ID` can start from. There are three kinds:

| kind | what happens | examples |
|---|---|---|
| **cloud** | cloud-init: user, ssh key, packages, scripts and cockpit are set up on first boot | ubuntu, debian, fedora, arch, rocky-9, alma-9, centos-stream-9, opensuse-leap |
| **iso** | no cloud-init. vmgen downloads the ISO (checksum-verified where the site publishes one), makes an empty disk and boots the installer. You run the install once in the web **Console**, then `vmgen eject NAME` detaches the ISO | parrot-security, parrot-home, kali, ubuntu-desktop, debian-live-gnome, nixos-minimal |
| **quickget** | quickemu's own downloader (`quickget OS RELEASE [EDITION]`) fetches the files and its OS-specific settings (UEFI, TPM, drivers); same install-then-`eject` flow, 64G disk by default. Not cached between VMs; cloning is not supported (snapshots are) | windows-11, windows-10, macos-sonoma, linuxmint-cinnamon |
| **disk** | a ready-made qcow2/img booted as it is, no cloud-init | (add your own) |

```
vmgen create -d parrot-security -n sec        # 40G disk by default for installers
vmgen serve  ->  sec  ->  Console             # install Parrot in the browser
vmgen eject sec && vmgen start sec            # after the installer finishes
```

Installer and prebuilt VMs have no ssh user, so `ssh`, `push`, `pull`, `provision` and shared-folder mounting do not apply
until you set up sshd inside; start/stop/snapshot/clone/resize/forward/declarative all work. Stopping uses the ACPI power
button (then a hard kill after 20 s).

Add your own images (also `~/.config/vmgen/images.toml`, same format as `lib/images.toml`):

```
vmgen images add mylinux iso https://example.com/my.iso --title "My Linux"
vmgen images add mydistro iso https://example.com/isos/ --pattern 'mydistro-[0-9.]+-amd64\.iso'   # folder + regex: the newest match
vmgen images check            # does every link still resolve and download?
```

Windows needs a licence to activate, and Apple's licence only allows macOS on Apple hardware. The quickget entries (OS/release/edition names) and the catalog URLs were written from memory and could not be fetched from the build sandbox: run `vmgen images check` once.
Every VM also gets a VNC display on a unix socket (`NAME/vnc.sock`, no network port) for the web Console; VMs made before
this version get it after `vmgen stop` + `vmgen start` once (the conf is rewritten on the next change or create).

## Data disk, idle stop, auto port forwarding, hub (inspired by nsl)

**Data disk.** `vmgen create ... --data-disk 50G` adds a second disk (`NAME/data.qcow2`), formatted ext4 and mounted at `/data`
by cloud-init. (A **hub's** data disk is different: it is btrfs with zstd on `/var/lib/machines`, set up by a script that never formats a disk that already carries the `vmgen-data` label, so space copies are reflinks. Not yet run on a real hub.) `vmgen resize NAME --data 100G` grows it (the filesystem grows on the next start). `vmgen rm NAME --keep-data`
moves the data disk to `~/.local/share/.../.data/` and `vmgen create ... --reuse-data` picks it up again, so you can rebuild a VM and keep its data.
Declarative: `data_disk = "50G"`. Cloud-init VMs only.

**Idle stop and wake on demand.** `--idle 30` (or `vmgen idle NAME 30|off`, `vmgen idle` to list) stops a VM after 30 quiet minutes:
no ssh or forwarded-port connections and QEMU below 5% CPU. `vmgen ssh`, `push`, `pull`, `provision` and the generated ssh-config
(a `ProxyCommand`) start it again on demand. The checks run from `vmgen serve` (every minute), so run `vmgen serve` or `vmgen service install`.
Declarative: `idle = 30`.

**Auto port forwarding.** `--auto-forward` (or `vmgen autoforward NAME on|off`, `vmgen autoforward ls`): `vmgen serve` watches the
guest's listening ports every 2 s and forwards new ones to `127.0.0.1` on the same number (ports below 1024 appear on port + 8000;
22, 53, 111, 631 and ports you forwarded by hand are skipped). Declarative: `auto_forward = true`.

**Hub and machines.** One VM, many light containers (systemd-nspawn; Ubuntu 22.04/24.04/26.04 and Debian built with debootstrap, Fedora 42/43/44 and Arch (rolling) from the official container root image + dnf/pacman). `vmgen ssh HUB` opens in the folder you are in, like nsl:

    vmgen hub create                         # Ubuntu VM, 60G data disk at /var/lib/machines, idle 30 min, auto-forward on
    vmgen machine create dev -d debian:12 -u me -e "git build-essential"
    vmgen machine enter dev                  # shell inside the machine (wakes the hub if it was idle-stopped)
    vmgen machine ls [--json] | start | stop | rm -y | run NAME -- cmd     (--hub NAME if you have several hubs)

Machines made with `vmgen machine create` share the hub's network, so a server in one shows up on `localhost` through auto port forwarding. Spaces do not: see "What a space can see".
The data disk keeps the machines when the hub is rebuilt.

**Your files, your account (like nsl).** A hub sees none of your folders unless you name them:

    vmgen hub create --projects ~/code            # --projects may be repeated
    vmgen hub projects hub ~/code ~/work --restart  # replace the list on an existing hub
    vmgen hub projects                            # show it

Each folder is shared live over virtiofs at `/mnt/host/<path below home>` (no uid mapping): `~/code/app` is
`/mnt/host/code/app`. The home folder itself and hidden folders are refused. `space new` needs its folder to be in this
list; the space sees only that folder. A `vmgen machine` sees every listed folder (opt out with `machine create --no-host`),
gets your username, uid and gid, and `machine enter` / `machine run` start in the matching folder.
After changing the list, spaces whose folder is no longer in it do not start.
**Git and ssh keys.** Private keys are never copied into the VM, and your ssh-agent is **not** forwarded unless you ask: run one command with `VMGEN_FORWARD_AGENT=1` (for example `VMGEN_FORWARD_AGENT=1 vmgen machine enter dev`), or for a space use `vmgen space git NAME agent on`. The generated ssh-config no longer sets `ForwardAgent` (run `vmgen ssh-config --write` once to update yours). Your host git `user.name` and `user.email` are copied (as text) into a new hub's and machine's `~/.gitconfig`. While forwarded, root in the VM can use your keys.

The hub user also gets your gid as its primary group at creation (virtiofsd runs without root and cannot write as a group your host user lacks); on an older hub run `sudo usermod -g $(stat -c %g /mnt/host) dev` and log in again. This assumes your host uid is 1000 (the hub user's uid); other uids are not handled yet.

Hubs made earlier share your whole `$HOME` until you run `vmgen hub projects`. Not covered yet: the web UI and declarative file for machines, Wayland apps.

## Agent runs

    vmgen agent new "add tests for the parser" ~/code/app --budget 30m
    vmgen agent ls | logs ID | attach ID | stop ID | rm ID

Each run gets a space of its own with only that folder at `/workspace`; the agent changes your real files. It has no
ssh agent, no keys or dotfiles of yours and no sudo, is limited to 2 GB of memory, 2 CPUs and 1024 processes, and at
most 3 run at once. It reaches the vmgen AI gateway with a key made for the run, which expires and is revoked when the
run ends. The machine is powered off when the agent exits; `rm` removes it.

- **`--sandbox`**: the agent works on a copy-on-write view of the folder (overlayfs in the hub); your files change
  only when you approve. `vmgen agent diff ID`, then `approve ID --all` or `approve ID PATH...`, or `discard ID`.
  Files that changed on your side since the start are refused. CI files, build files, editor and agent settings,
  shell files, symlinks and new executables are never covered by `--all`: name each one. Changes to `.git`, and
  new `node_modules`, `target`, `__pycache__`, `.venv` and cache folders, are left out. In a git repository add
  `--no-git` (the git worktree sandbox is not built yet).
- Agents: `claude` (needs an Anthropic API key in the key vault on the web UI's AI page; your own login is never
  copied in) and `shell` (runs the task as a command, to check the sandbox). Codex, OpenCode and Antigravity do not
  run yet.
- The web service must be running (`vmgen service install`): it is the gateway.
- **Not a security boundary for untrusted code.** Internet access is not limited yet, the package cache is writable,
  and an agent can send what it sees to any server. Without `--sandbox`, changes are made directly.

## Coding agents in your own spaces (T3 Code, editors over ssh)

    vmgen login claude                      # once: paste the token printed by "claude setup-token"
    vmgen space new ~/code/app --agents     # Claude Code and OpenCode, your login, ssh
    vmgen space agents NAME on|off          # for a space you already have

Then add `space-NAME` as an SSH environment in T3 Code. The token is kept in `~/.vms/.logins/` and copied only into
spaces you name; it is never given to `vmgen agent` runs. **Anything running in such a space can read it.**
Only Claude's login is saved so far. Codex, OpenCode and Antigravity still sign in inside each space.

## Declarative VMs (`plan` / `apply`)

Describe your VMs in one file (`examples/vmgen.toml`), and `vmgen apply` makes reality match it, like Terraform or
docker-compose. `vmgen plan` shows the difference and changes nothing. Start from what you already have with
`vmgen export > vmgen.toml`.

```
$ vmgen plan
vmgen plan for vmgen.toml
  +   web-1  create: ubuntu:24.04, 2 CPU / 4G / 20G, forwards 8080:80, 1 script(s), 1 shared folder(s)
  ~   db-1   update: ram 4G -> 8G; +forward 5432:5432; restarts the VM
  -/+ api    REPLACE: packages changed (first-boot settings): the VM must be recreated, which deletes its data
      cache  no changes
  ?   scratch  not in the file (made by hand: left alone)
Summary: 1 to create, 1 to update, 1 to replace, 0 to delete
```

- **In place** (VM stopped and started as needed, once): `cpus`, `ram`, `disk` (grow only), `forwards`, `shares`, `running`.
- **First-boot settings** (`distro`/`image_url`, `user`, `key`, `packages`, `cockpit`, `scripts`, `env`) can only change by
  recreating the VM, which deletes its data. The plan marks it REPLACE, and `apply` refuses unless you pass `--replace`.
  If anything in the plan is blocked, nothing at all is changed.
- **VMs not in the file are never touched.** Only with `--prune`, and only VMs that this file created, are removed.
  VMs you made by hand are listed as "left alone". A hand-made VM that you list in the file is *adopted*: its in-place
  settings are managed, but its first-boot settings cannot be compared (vmgen never saw them), so they are not checked.
- A VM belongs to one file; another file declaring the same name is blocked. Errors in the file (typos in key names,
  bad sizes, missing scripts or folders, port clashes between VMs) are all reported before anything changes.
- Format: `vmgen.toml` (default), `vmgen.json`, or `vmgen.nix` (evaluated with `nix eval --json --file`, so your own
  Nix functions, `let` bindings and shared modules work). `-f FILE` picks one explicitly.
- If one VM fails, the others are still applied, and `apply` exits non-zero naming the failed ones.
- Resizing is also a command of its own: `vmgen resize NAME --cpus 4 --ram 8G --disk 60G` (stops the VM; disks only grow).
- Catalog images work too: `image = "parrot-security"` (or `distro = ...`, same thing). Installer/prebuilt images reject
  `packages`, `scripts`, `env` and `cockpit` (no cloud-init), ignore `user`/`key`, and default to a 40G disk.
- The web UI has the same thing under **Declarative**: edit `~/.config/vmgen/vmgen.toml` (or `$VMGEN_SPEC`; a symlink to a
  file in your repo works), *Save & plan*, *Save & apply*, *Load from my VMs*.
- Not yet: drift detection of packages/scripts inside a running guest.

## Choosing from a menu, and consoles

Leave the name out and vmgen shows a menu of the machines that make sense for that command: `vmgen ssh` lists VMs you can ssh into,
`vmgen start` the stopped ones, `vmgen stop` the running ones, `vmgen console` those with a display, `vmgen eject` those with an installer
attached. Same for `box`, `container` and `machine` commands. Off a terminal it prints the candidates and fails instead of guessing.

`vmgen console [NAME] [--spice|--serial|--web]` opens a graphical (SPICE, needs `spicy` or `remote-viewer`) or serial (needs `socat`)
console from the terminal. It works for cloud-init images too, not only installers; `--web` prints the browser console URL.

## Boxes, containers, microVMs

- `vmgen box create|ls|enter|run|start|stop|rm|export` — distrobox: another distro that shares your home, display and ssh agent.
  `--init` runs systemd inside, `--isolated` gives it its own home. Creating a box also does distrobox's first-time setup (a few minutes,
  so it never gets interrupted on the first `enter`); if that setup fails the half-built box is removed.
- `vmgen container run|ls|start|stop|rm|logs|exec|shell` — plain podman/docker containers; published ports bind to 127.0.0.1 only.
- `vmgen config [KEY [VALUE]]` — defaults (cpus/ram/disk/idle for the create form); also editable under Settings in the web UI.

## Web UI pages

`vmgen serve` (localhost only): **Overview** (host CPU/memory/disk gauges, counts, running list, needs-attention, activity feed),
**Machines** (VMs), **Environments** (VMs, machines, boxes, containers, microVMs in one filterable list, create boxes/containers),
**Declarative**, **Images**, **Settings** (defaults, tool check with install hints, paths, service), **Help** (commands, shortcuts).
VM pages show CPU/memory history and a log tail. Keys: `g o/m/e/i/f/d/s` to jump, `/` filters, `?` help. The bell counts unexpected stops.

## Startup speed (NixOS)

The first run fetches the dependencies with `nix-shell` and caches the resulting PATH in `~/.cache/vmgen/path`; later runs start instantly.
Delete that file after changing the package list in the `vmgen` entry script; `VMGEN_NO_NIX=1` skips it entirely (when the tools are already installed).

## One command on a new machine

Run `vmgen`. The first run fetches the tools (qemu, quickemu, distrobox, podman, ...) with nix-shell and caches them; the first time you use it in a
terminal it checks the host once. `vmgen setup` shows the full check and the exact fix for anything it cannot do itself (kvm group, rootless
podman, nested KVM), with NixOS lines when it detects NixOS. `vmgen setup --refresh` re-fetches the tools.

## One file for everything

`vmgen.toml` can hold more than VMs: `[box.NAME]`, `[container.NAME]`, `[machine.NAME]` and `[mvm.NAME]` sections (see `examples/everything.toml`).
`vmgen plan` shows what would change, `vmgen apply -y` makes it so, `vmgen export` writes the file from what exists.
On a new machine: put the file in a repo, run `vmgen apply`. Boxes, containers and machines are never deleted for being absent from the file;
a changed container image is a replace (`--replace`). Machines need a running hub.

## Native microVMs (`vmgen mvm`)

Firecracker microVMs on this machine's own KVM: no nested virtualisation, boot in about a second. The FireCrab client that used to sit beside it has been removed; the kernel catalog is still FireCrab's public one.

```
vmgen mvm setup                      # once per boot, one sudo step: bridge vmgen-fc0 (172.30.0.1/24), NAT, 16 user-owned tap devices
vmgen mvm create web -i alpine -c 2 -r 512M -s 2G --start
vmgen mvm ls | ssh | console | stop | start | rm [NAME]     # menu when the name is left out
```

- **Kernel:** the newest stable one from FireCrab's public kernel catalog, downloaded once and checked against its sha256 (`--kernel FILE` to use your own).
- **Root disk:** built from any OCI image (`-i alpine`, `-i docker.io/library/debian:12`) with `podman export` + `mke2fs -d` (no root needed); vmgen adds a tiny init
  that configures the network, authorizes your ssh key and starts sshd (installing it on first boot when the image has none). It also installs zsh and unpacks the standard
  dotfiles for root when the image's package manager has them (`--no-dotfiles` skips the config). Login is `root` with your key only.
- **Network:** each microVM gets an address in 172.30.0.0/24 and internet through NAT. `mvm setup --print` shows the exact root commands (for a systemd unit on NixOS: the
  bridge does not survive a reboot).
- **MicroVMs page** (`vmgen serve`): list with state, create, start, stop, delete and a console log viewer. Not there yet: per-VM port forwards, named networks, a browser terminal.
- Shows up in Environments (Start/Stop/Terminal/Delete, create form), Overview, `vmgen setup`, and in the declarative file:

```toml
[mvm.api]
image = "alpine"
cpus = 2
ram = "512M"
disk = "2G"
running = true
```

`vmgen apply` creates what is missing, `vmgen plan` shows the changes, `vmgen export` writes microVMs back. Changing `image` needs `--replace`.

## Hub page

The web UI's **Hub** page lists the hub VM and its machines (Start/Stop/Terminal/Delete) and has forms to create a hub and a machine (choose Ubuntu, Fedora or Debian and a version). `vmgen machine distros` lists the choices; `vmgen machine create NAME` on a terminal asks.

**More distros as VMs** (not hub): `vmgen images` now lists Gentoo (cloud-init image and a root-console disk) and Chimera Linux (GNOME and base live ISOs). Check them with `vmgen images check gentoo` / `chimera`. The hub is the one VM from `vmgen hub create`.

## Floci (local AWS)

`vmgen floci start` runs [Floci](https://floci.io) (a local AWS emulator, port 4566, localhost only) as a vmgen container. `eval "$(vmgen floci env)"` sets the endpoint and test credentials for the AWS CLI, SDKs and Terraform; `vmgen floci aws s3 ls` runs the AWS CLI with those settings already applied (no `eval` needed); `vmgen floci terraform` prints a provider block. `--lambda` also hands it your container socket (Lambda runs functions in containers). Also: `stop`, `rm -y`, `logs -f`, `status`.

## Spaces (VS Code in the browser, per project)

A space is one project folder + its own Linux machine in the hub + VS Code (code-server) in your browser, like GitHub Codespaces but local.

```
vmgen space create ~/projects/myapp -d arch -t node,python -p "ripgrep jq" -x "ms-python.python"
vmgen space open myapp          # starts it and opens VS Code (a new folder is created as a space on first open)
vmgen space zed myapp           # the same space in Zed (over ssh); sets up its ssh server on first use
vmgen space pkg add myapp postgresql     # more packages later (they are remembered)
vmgen space upgrade myapp                # bring every package up to date
vmgen space ls | start | stop | shell | rm -y | tools
```

- Your folder is mounted live at `/workspace` (nothing cloned or copied; it must be inside your home, which the hub shares).
- Packages come from the machine's own package manager (dnf, pacman or apt), so they are current. Toolchain presets (`-t node python go rust cc java`) map to the right packages per distro; they are detected from files such as `package.json` or `go.mod`.
- The recipe is written into the folder as `.vmgen-space.toml` (`[space] distro, tools, packages, extensions`); `vmgen space create FOLDER` on another machine rebuilds the same environment.
- The web UI has a **Spaces** page: browse your folders, tick toolchains, add packages, and open VS Code in a new tab. The editor listens on `127.0.0.1:8800+` only (reached through an ssh tunnel to the hub), without a password: it is your machine only.
- Spaces need a systemd hub with `nft` and `systemd-socket-proxyd` (Fedora hubs have both). Only a Fedora 45 hub has been tried.
- Machines made with `vmgen machine create` get `-B HOSTDIR:/path` to mount any folder under your home.
- **Zed** (`vmgen space zed NAME`) edits the same `/workspace` over ssh, next to VS Code (both can be open). Zed has no browser mode, so the first run installs an ssh server in the space's machine, listening on the hub's `127.0.0.1:2900+` only, with key login only (your hub key); it is remembered (`sshport=`) and restored by `space rebuild`. A `Host space-NAME` entry is added to `~/.ssh/vmgen.conf` (it asks once to set up the Include line), and Zed opens `ssh://space-NAME/workspace`. The command is found as `zeditor`, `zed-editor` or `zed`; override with `VMGEN_ZED`. `--print` shows the address without starting Zed, `--setup` redoes the ssh server. Zed downloads its own small server into the machine on first connect, so the machine needs internet.

### Native folder dialog and extension marketplace (Spaces page)

- **Choose folder...** opens your desktop's own folder chooser (zenity, kdialog or yad) on this computer; **List** is the in-page fallback. It needs a desktop session: start `vmgen serve` from a desktop terminal.
- **Extensions marketplace** searches open-vsx.org (the marketplace code-server uses); **Add to new space** fills the form, **Install in** adds an extension to an existing space. CLI: `vmgen space ext add NAME ms-python.python`.
- Machines run with `PrivateUsers=no`, so your user id is the same inside and a shared folder is writable (existing machines are repaired on their next start).

### What a space can see

A space gets its project folder at `/workspace`, the shared tool store (read-only) and the shared package cache. It does not get your home folder, and vmgen refuses a project folder that is your home, or contains or is inside `~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.kube`, `~/.docker`, `~/.config`, the keyrings or the VM folder. Spaces made earlier lose the home bind the next time they start.

Each space has its own network. It reaches the internet and DNS, but not the hub, other spaces, this computer (`10.0.2.2`) or your LAN and tailnet. Only these ports cross, between loopback addresses, so programs keep using `127.0.0.1`: the editor, ssh, the desktop and the ports you add reach the space; its databases and a linked cluster's API are reachable from inside it. A server on any other port is **not** forwarded: `vmgen space ports NAME add PORT`. Two spaces cannot forward the same port number at once. Spaces made earlier switch to their own network the next time they start.

A space is still **not** a security boundary against hostile code: it runs without a user namespace and the hub can read and write your home folder. VM ports listen on `127.0.0.1` only. See SECURITY.md.

### Spaces as a full workstation

```
vmgen space create ~/work/api -t node,git,aws,kube --services postgres,redis --ports 3000 --display vnc --autostart
vmgen space git api [status|token|token-rm|agent on]  # git push, see below
vmgen space svc api add|rm|ls|start|stop|logs ...      # postgres mysql redis mongo minio rabbitmq mailpit nats
vmgen space ports api [add 3000 | rm 3000 | ls --json]
vmgen space display api on|off|url                     # a desktop in a browser tab for GUI apps
vmgen space env api                                    # DATABASE_URL, REDIS_URL, DISPLAY ... set inside the space
vmgen space backup api | backups | restore FOLDER      # machine + service data, in ~/vms/.backups
vmgen space rebuild api -y | repair api | resume | autostart api on|off
vmgen doctor [--fix]                                   # host, hubs, spaces, k3s switches
```

- **git push** (opt-in): `vmgen space git NAME agent on` forwards your ssh-agent (`SSH_AUTH_SOCK`, or the usual agent sockets under `$XDG_RUNTIME_DIR`) into that space while it runs, bound at `/run/vmgen/agent.sock` and readable only by your user; `agent off` closes it. Anything in the space can use your keys while it is on. No private key is stored anywhere. Your global git name/email is copied in once. For https remotes: `vmgen space git NAME token` stores a token inside the machine only (`~/.git-credentials`; the `git` toolchain adds `gh`).
- **Services** run as containers in the hub (podman; set `services_engine=docker` in Settings for docker), each with its own data folder per space under `/var/lib/machines/.vmgen/svc/` and a free port on the hub (a second space with postgres gets 5433, so they never clash). The variables (`DATABASE_URL`, `REDIS_URL`, `PGHOST`...) are written to `/etc/vmgen-space.env`, loaded by the editor and by login shells.
- **Ports**: the ports in `ports = [3000]`, the services and the desktop are forwarded to the same port on this computer when the space starts. A server inside the space may listen on its own `127.0.0.1`; it does not need `0.0.0.0`.
- **Desktop**: Xvfb + openbox + x11vnc + noVNC inside the machine (about 150 MB), `DISPLAY` is set for every program. Wayland/X11 pass-through from your real desktop is not done (the hub is a VM).
- **Toolchains** now also include `git` (GitHub CLI), `aws` (AWS CLI v2), `kube` (kubectl + helm), `terraform`, `embedded` (arm-none-eabi gcc, avr gcc, OpenOCD, gdb-multiarch, stlink, dfu-util, picocom, qemu-system-arm, PlatformIO) and `systems` (clang, lld, lldb, gdb, valgrind, strace, cmake, ninja, nasm). **Virtual boards (no hardware needed):** `embedded` has QEMU (`qemu-system-arm -M mps2-an385 -kernel app.elf -nographic`, also `lm3s6965evb`, `netduinoplus2`, `microbit`, `stm32vldiscovery`), `renode` installs Renode (simulated STM32, nRF52, Pico, RISC-V boards; `renode` / `renode-test`), `avr` adds gcc-avr, avrdude and simavr (simavr is not in Arch's repositories), `zephyr` adds `west`, cmake, ninja, dtc, the ARM toolchain (`ZEPHYR_TOOLCHAIN_VARIANT=gnuarmemb`) and QEMU for the `qemu_cortex_m3` and `native_sim` targets (run `west init` and `west update` in your project). Renode is downloaded from builds.renode.io when the space is built. USB devices of the real hardware are not passed through to the hub yet.
- **Recipe**: `.vmgen-space.toml` also takes `services = ["postgres"]`, `ports = [3000]`, `display = "vnc"`, `autostart = true`. In `vmgen.toml` use `[space.NAME]` (`folder`, `distro`, `tools`, `packages`, `extensions`, `services`, `ports`, `display`, `autostart`): `plan`/`apply` create missing spaces and add missing packages, extensions, services and ports (nothing is removed), `export` writes them.
- **After a reboot**: `vmgen space resume` (also run when `vmgen serve` starts) brings back every space marked autostart with its services, tunnels and agent; `vmgen space repair NAME` re-applies network sharing, the agent folder, services and variables. The host tools now include kubectl, helm, k9s and opentofu.

### Web UI: the workbench

The left rail is grouped (Workspaces, Machines, Environments, Tools, System). Lists are on the left and everything about the chosen item is in one panel on the right (Spaces: Overview, Services, Ports, Desktop, Git, Packages, Extensions, Backups). Create forms open in dialogs, so lists are never mixed with forms and refreshing never wipes what you typed. **Ctrl+K** jumps to any space, VM, box or page and starts creations; the **Activity** drawer (key `a`) holds running and finished jobs; results appear as toasts; **Health** runs `vmgen doctor`. Plain JavaScript (`serve/wb.js`) and HTMX, no build step; the content policy still only allows scripts from the server itself.

## Termix and k3s

- `vmgen termix start` runs [Termix](https://github.com/Termix-SSH/Termix) (web SSH, files, tunnels) on the host network on port 8080, so it can reach your VMs' ssh ports; `vmgen termix hosts` lists every VM as host/port/user/key to add in it. It listens on all interfaces: NixOS's firewall keeps other machines out unless you open the port.
- `vmgen k8s create demo --servers 1 --agents 2` makes a k3s cluster of Ubuntu VMs (`demo-s1`, `demo-a1`, ...). VMs on quickemu's user-mode network cannot reach each other, so each node gets a second card on a private switch (`lib/k8s_switch.py`, no root) with addresses `10.77.X.0/24`; k3s uses that network. The API is forwarded to `127.0.0.1:16001+`; `export KUBECONFIG=$(vmgen k8s kubeconfig demo)`. Also `ls`, `start`, `stop`, `kubectl`, `rm -y`. `--servers 3` gives an embedded-etcd HA control plane. Needs QEMU 7.2+ (the `-netdev stream` card). Talos and MicroShift: see below.

## Dotfiles, app presets and Ansible

- **Shell and dotfiles in every guest:** every VM, hub machine, space and native microVM gets zsh + Starship and the `dotfiles-vmgen` config by default. `nvim/` becomes `~/.config/nvim`, the contents of `zsh/` and `git/` go to `~`, and `starship.toml` becomes `~/.config/starship.toml`; zsh is the login shell. Use `--dotfiles DIR` (or `VMGEN_DOTFILES`) for another folder, or `--no-dotfiles` to keep zsh but skip the config. `vmgen dotfiles [NAME...] [--all]` re-runs the setup in VMs that already exist (after editing `dotfiles-vmgen`, or for VMs made before it was installed); `--all` skips VMs it cannot reach, like installers. The zsh setup has no plugin manager and sources only files that are already installed, so a new shell does not clone anything or stall; completion is cached for a day. Neovim is upgraded to a recent release when the distro's is older than 0.10, and zoxide/eza/autosuggestions/syntax-highlighting are installed when available. There is no tmux on purpose.
- **Node spaces:** `npm install -g` works without root: npm's global folder is `~/.npm-global` (set in `~/.npmrc`, and on PATH in bash and zsh).
- **App presets:** `android` (SDK, adb, JDK), `flutter`, `tauri`, `electron`, `qt`. Pair them with the browser desktop (`--display vnc`) to see the windows.
- **Ansible:** `vmgen inventory [--ini|--yaml|--json]` prints an inventory of your VMs (usable as `ansible -i <(vmgen inventory --json)`).

## Kernel, driver and embedded work: `vmgen kernel`

Build and boot Linux for QEMU boards inside a space. Boards: `arm` (versatilepb), `aarch64` (virt), `riscv64` (virt), `x86_64`.
Debian/Ubuntu spaces only, because the cross compilers are Debian packages.

```
vmgen space new kdev ~/src/kernel --kind kernel --arch aarch64   # or: vmgen kernel setup aarch64
vmgen kernel fetch 6.12.8            # unpacks into ./linux (or use your own tree: --src DIR)
vmgen kernel build aarch64           # out of tree in .kbuild/aarch64, uses ccache
vmgen kernel rootfs aarch64          # static BusyBox initramfs in .rootfs/aarch64
vmgen kernel run aarch64             # QEMU, serial on your terminal (Ctrl-A X quits)
vmgen kernel run aarch64 --debug     # waits for gdb; in a second terminal: vmgen kernel gdb aarch64
vmgen kernel new-module hello aarch64 && vmgen kernel module aarch64 hello
```

`--config CONFIG_X=y|n|value` on `build` changes the kernel config. All commands run in the space for the current folder; use `-s NAME` to pick one.

**Not verified on a real host:** a kernel build takes 10 to 30 minutes on a laptop and has not been run. The scripts are syntax-checked and their contents are tested, nothing more. The `versatile-pb.dtb` lookup, the BusyBox 1.36.1 download and `class_create()` in the module template (kernel 6.4 or newer) are the most likely places to need a fix. Tell me the error and I will fix it.

## C and C++ spaces with crux

`vmgen space new NAME FOLDER --kind c` adds the compiler, CMake, Ninja and clangd, then runs crux's own installer in the space (a checksum-verified release in `~/.local/bin`, x86_64 Linux only). Then `crux init`, `crux build`, `crux run`. Each space has its own crux cache for now. Not run on a real host yet.

## Fast spaces: `vmgen space new`

```
vmgen space new [FOLDER] -t golang,node --lsp auto --svc postgres --open --timing
```

- Everything is optional and on demand: tools (`-t`, detected from the folder when left out), language servers (`--lsp gopls,pyright,...` or `auto`), services (`--svc`, or later with `vmgen space svc NAME add ...`). `-y` asks nothing.
- The first space of a distro builds a **base** inside the hub (OS, your user, dotfiles, code-server): a few minutes, once. Every later space is a copy of it plus its own name, folder, ports and extra packages. The copy is instant on btrfs and xfs and a plain copy on ext4. `--no-base` skips this and builds from scratch.
- `vmgen cache prune` never removes anything a VM needs (including a running VM's base image), anything changed in the last 30 minutes, or the toolchain store while a space exists; it scans again right before it deletes.
- `vmgen space rm` keeps the space record when the machine could not be removed (hub unreachable), so nothing is left on the hub with no record pointing at it.
- `--profile web|go|rust|python|c|kernel` starts from a ready-made set (see `vmgen space profiles`). Your own `-t`, `-p`, `--svc`, `--lsp` and `-d` are added to it or win over it; nothing is removed. The `kernel` profile picks Ubuntu 24.04 unless you pass `-d`.
- Every space shares one cache folder (`/var/cache/vmgen`): pnpm, cargo, Go modules, uv, zig and crux (`CRUX_CACHE_DIR`, `CRUX_REGISTRIES_DIR`). Spaces made before this change need `vmgen space rebuild NAME -y` to get the crux variables (`repair` does not rewrite the profile).
- **Faster:** hub calls share one ssh connection (no handshake per call; `VMGEN_NO_MUX=1` turns it off), package installs reuse a shared download cache and skip `apt-get update` when the base's lists work, and `vmgen space warm [-d DISTRO] [--svc postgres16,redis]` builds the base (and pulls service images, prepares ready-made database folders) ahead of your first `space new`. None of this has been timed on a real hub yet.
- **Snapshots** (instant reflink copies on the btrfs hub): `vmgen space snapshot NAME [TAG]`, `space snapshots NAME`, `space rollback NAME TAG`, `space snapshot-rm NAME TAG` for the machine; `vmgen space svc NAME snapshot|snapshots|restore|snapshot-rm SERVICE [TAG]` for a service's data (a database). A restore never touches the current data until the copy worked.
- **Services:** `postgres` (17), `postgres16`, `postgres18`, `pgvector`, `pgvector16`, `pgvector18` (one of them per space); a ready-made, initialised data folder is copied instead of running initdb.
- **Git:** `vmgen-clone URL [DIR]` inside a space keeps one mirror per URL in the shared cache and clones from it (`--reference --dissociate`).
- **Nothing is in a space unless you pick it.** The browser editor (`--editor`), ripgrep/fzf/neovim/gcc/make/unzip (`--extras`), ssh (`--ssh`), services, toolchains and language servers are all opt-in. Without `--editor` the space has no code-server: use `vmgen space vscode NAME` or `vmgen space zed NAME` (they set up ssh on demand).
- **Create by asking:** `vmgen space new` with no folder on a terminal (or `vmgen space wizard`) walks through folder, image, profile, toolchains, services and extras with pickers, then prints the exact command line it runs. **Add later:** `vmgen space add NAME` (menu on a terminal) or with flags: `--profile --tools --lsp --pkg --svc --ext --port --extras --editor --ssh --dry-run`. What is already there is skipped. Tools are installed once into the shared store (`~/.vms/.tools`, read-only in every space); each space has its own version file `~/.vms/.tools/pins/sp-NAME.toml`, so `--tools uv@0.12` in one space does not change another. Nothing is written into the project folder. `vmgen space editor NAME on|off` switches the browser editor.
- **SSH (opt-in):** `space new ... --ssh` sets up `ssh space-NAME` (and VS Code Remote-SSH) at creation; without it nothing is installed or started, and `vmgen space vscode|zed NAME` sets it up later.
- **Microcontrollers:** `vmgen space new NAME FOLDER --kind mcu` (or `--profile mcu`), then `vmgen mcu open|run|stop|setup`. Ghostboard comes from a built checkout (`GHOSTBOARD_DIR` or `vmgen config ghostboard_dir`), copied once and version-stamped into the shared tool store; PlatformIO lives once in the shared cache (`PLATFORMIO_CORE_DIR`). The port is forwarded with the usual tunnel, never proxied. Written against Ghostboard's documented CLI, not run against it.
- **Web:** the spaces page only shows things by default (`vmgen config web_spaces_readonly 0` allows actions).
- Tools and language servers are installed once into the shared store (`$BASE/.tools`) and reused by every space.
- `--timing` prints how long each step took, so slow steps show up on your own machine.
- Not measured on a real hub yet: the 2 to 3 second goal is a target, not a result.

## Talos and MicroShift clusters

`vmgen k8s create NAME` takes a kind, and the Kubernetes page's New cluster dialog shows only the fields that apply to it:

| Kind | Flag | Fields | Notes |
|---|---|---|---|
| k3s | (default) | image (Ubuntu/Debian), control planes 1 or 3, workers | the original |
| Talos | `--talos` | control planes, workers, memory, `--talos-version` | no ssh; use `vmgen k8s talosctl NAME ...` or `vmgen k8s k9s NAME`; needs `talosctl` |
| MicroShift | `--microshift [-d rocky:9\|centos:9\|alma:9\|rhel:9]` | one node, memory | default `centos:9` (CentOS Stream 9, what the upstream community RPMs from microshift-io are built for); Rocky, Alma and RHEL are untested |

Each running cluster card has a kubeconfig download. On an 8 GB computer, about three 2 GB nodes fit. Neither kind has been tried on a real host yet.

## AI gateway keys

Tools, VMs and containers reach the AI gateway with their own key, made on the AI page (Gateway keys). A key works only for `/api/v1/ai/`, is shown once, is stored as a hash and can be revoked alone. The old shared `vmgen-session` key is gone.

## Kubernetes in spaces, GUI on your desktop, Talos

- **Kubernetes tab:** a space can link one of your `vmgen k8s` clusters (or any kubeconfig file) as `~/.kube/config`: `vmgen space kube NAME link CLUSTER | link --file FILE | unlink | ls`. The space reaches the API through this computer (`10.0.2.2`, certificate checked with `tls-server-name: localhost`), so the cluster must be running. Add the `kube` toolchain for kubectl and helm.
- **Talos:** the `talos` toolchain installs `talosctl` and kubectl in the space. Link the file from `talosctl kubeconfig` with `link --file`. `vmgen k8s create NAME --talos` builds a Talos cluster from VMs (default 1 control plane + 1 worker, 2 GB each; add `--talos-version`, `--talos-disk`); `vmgen k8s talosctl NAME ...` runs talosctl against it. Not yet tried on a real host.
- **GUI on your own desktop:** `vmgen space gui NAME COMMAND...` runs the program in the space and opens its window on this computer (X11 over ssh, Wayland works through XWayland). `--trusted` uses `ssh -Y` for apps that need GPU or clipboard access. The hub needs `xauth` (new hubs get it; the command installs it on older hubs) and X11 forwarding enabled (the command turns it on in the hub's sshd automatically, then reloads sshd).
- **Small screens:** tables become cards, tiles stay two to a row, and the Workbench views no longer scroll sideways.

## Containers manager

`vmgen containers [--hub H] ls|logs|exec|stats|images|pull|rmi|networks|volumes|df|events|prune|run|start|stop|restart|kill|rm` manages the podman/docker engine inside a hub, and `vmgen k8s pods [CLUSTER]` lists the pods of a k3s cluster (kubectl runs on the server node). `vmgen k8s kubectl` now falls back to the node when kubectl is not installed here. The web page for this is next.

## Go rewrite (in progress)

vmgen is being rewritten in Go, one command at a time; commands not ported yet are handed to the bash version, so nothing is lost on the way. `make go-build` makes `bin/vmgen-go`; `make go-install` installs it beside the bash `vmgen`. The host can be any Linux distro; BSDs and other systems are out of scope.

**Ported:** `config`, `ls`, `info`, `ssh-config`, `inventory`, `start`, `stop`, `rm`, `ssh`, `snapshot`, `snapshots`, `restore`, `snapshot-rm`, `forward`, `resize`, `clone`, `share`, `setup --install|--deps`, `_meta`, `--version`. Still bash: `create` (and the wizard), `images`, `push`/`pull`, `idle`, `console`, hubs, spaces, k8s, boxes, FireCrab, `serve`.

**Layout** (each package does one thing; `internal/cli` only parses arguments and calls them):

| Package | Job |
|---|---|
| `cmd/vmgen` | entry point; picks the terminal UI when a person is at the keyboard |
| `internal/cli` | one file per command: parse arguments, call the packages below |
| `internal/registry` | the VM records (`.meta`), ports, names, shares, the quickemu `.conf` writer |
| `internal/vmrun` | run and stop VMs: quickemu, virtiofsd, ssh into the guest |
| `internal/snap` | disk snapshots |
| `internal/sshconf` | `~/.ssh/vmgen.conf` and its Include line |
| `internal/settings` | `vmgen config` values |
| `internal/nixenv` | the nix-shell dependency bootstrap (cache shared with bash) |
| `internal/hostdeps` | which package manager this Linux host has, what is missing, how to install it |
| `internal/runner` | the one place other programs are started |
| `internal/ui` | messages and tables (`✓ · !`) |
| `internal/prompt` | asking: pick, yes/no, text, spinner, boxed summary; plain implementation, works in pipes |
| `internal/tui` | the same interface in Bubble Tea (menus with filtering, spinner, framed summary) |

The terminal UI uses the Charm libraries from `vendor/` (built offline with the standard `go build`). One vendored file is patched; see `vendor/PATCHES.md` and `make vendor-patch`. Set `VMGEN_PLAIN=1` for plain prompts and `VMGEN_THEME=light` on a light terminal. `VMGEN_NO_FALLBACK=1` makes an unported command fail instead of using bash (handy for checking that a command really is native).

## Languages come from their official sources

Space presets no longer use the distro's (often old) packages for languages. Inside the machine they install:

| Preset | Source |
|---|---|
| go | go.dev (latest release, `/usr/local/go`) |
| node | nodejs.org (latest LTS, `/usr/local`), npm globals in `~/.npm-global` |
| rust | rustup from sh.rustup.rs (per user, `~/.cargo`) |
| java | Eclipse Temurin (latest LTS) from adoptium.net and Maven from maven.apache.org, in `/opt` |
| python | the distro's `python3` for system tools, plus `uv` from astral.sh, which fetches current Pythons (`uv venv`, `uv python install`) |

`tauri` pulls in node and rust, `electron` node, and `android` java. Existing spaces pick this up with `vmgen space rebuild NAME`.

## Labs

`vmgen lab` builds practice environments. The first is the **cybersecurity lab**: an attacker machine you pick (Kali Linux, Parrot Security, or Fedora Security Lab) and optional practice targets (OWASP Juice Shop, DVWA, WebGoat, bWAPP, Metasploitable 2, or a Windows VM). Kali and Parrot are installer images: you run their installer once in the browser Console. Fedora Security Lab installs its tool set automatically. By default a lab gets a **private network** (`--network private`): vmgen starts a virtual switch only the lab's machines are plugged into (10.88.N.0/24). The attacker has 10.88.N.10 (Fedora gets it automatically; for Kali and Parrot you paste one `nmcli` line after installing, shown by `vmgen lab info`). All container targets run in one extra Ubuntu machine, `NAME-targets` (about 2 to 3 GB), and each target has its own address (10.88.N.21 and up), so you can `nmap` the network like a real one. Web targets are also forwarded to 127.0.0.1 so you can open them in your own browser. A Windows target is a separate VM on the same switch. `--network simple` skips the extra machine: targets run as containers on this computer, published on 127.0.0.1 only, and the attacker reaches them at `10.0.2.2:PORT` (lighter, not a realistic network). The web UI has the same under **Labs**.

```
vmgen lab targets                       # what you can practise on
vmgen lab create cyber sec --attacker kali --targets juice-shop,dvwa
vmgen lab info sec                      # addresses and where to start
vmgen lab start|stop sec
vmgen lab rm -y sec
```

Only attack machines in your own lab. Other lab kinds (Ansible, Docker, MLOps) are announced but not built. The container images, the Fedora `security-lab` group and the private-network setup inside the guests (netplan, nmcli) were written from memory and have not been run on a real host.
