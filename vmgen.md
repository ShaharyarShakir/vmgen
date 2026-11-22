> **Current state (supersedes older notes below).** vmgen is Go only: the bash fallback is gone and `archive/` is not shipped. Tests are now wanted and exist for most packages (`go test ./...`). `gum` and the desktop launcher are removed; FireCrab's client, S3, Gitea, PaaS, MLOps, VPC, Canonical, Embedded and tmux were removed (the code is kept in `attic.tar.gz`, not in the tree). Native microVMs (`vmgen mvm`, Firecracker) have a web page and still use FireCrab's public kernel catalog. Added since: Talos and MicroShift clusters, Labs (cybersecurity lab with a private network), per-tool AI gateway keys, the Storage page and `vmgen cache`, and the shared quoting helper `internal/sh`. Standing decisions: web UI only, Linux only, localhost only, be honest about what is not verified on a real host. Sections below describe the older history and may name things that no longer exist.

# vmgen: full project handoff

This document is written so a fresh Claude, with no memory of earlier sessions, can pick the project up. The user is moving the work to a different Claude account (Pro). Read all of it before touching code. A repo tarball (`vmgen.tar.gz`) goes with it; ask the user to attach it.

---

## 1. Who the user is and how to work with them

- Personal project, one developer, one machine. Host: **NixOS**, shell **zsh**, user `shaharyar`. Repo on the real machine: `~/01__git_repos/vmgen`, installed with `make install` to `~/.local/share/vmgen`.
- Comfortable with Go, Python and learning Rust. Builds in Go, uses Python for AI work.
- Workflow that has been used: Claude builds and verifies in a Linux sandbox, packs `vmgen.tar.gz`, delivers it; the user unpacks it on the real machine, runs it, and pastes back output or errors. **Nothing has been verified on real KVM hardware by Claude**; the sandbox has no KVM, no network for npm/Go modules/apt, no GTK.
- Preferences stated over time (treat as standing):
  - Wants to be asked when something is genuinely unclear; otherwise wants progress.
  - **No tests are wanted.** ("they are not needed"). Verify by compiling, `go vet`, and comparing output against the old bash version by hand/script. The old bash test suite still sits in `tests/` but is no longer maintained and was not re-run after several removals.
  - Wants everything **modular** ("the code should be modular as the bash script was not"). The web server too.
  - Wants **up-to-date toolchains from official sources**, not distro packages.
  - Wants things realistic. Scope was cut several times (desktop app, WezTerm, BSD hosts).
  - Wants honest limits stated. Never claim something was tested if it wasn't.
  - Plain, direct communication. Long explanations are fine when asked ("give me each and everything").
- Memory notes about this project existed in the Claude memory store (`/areas/vmgen.md`); they won't carry to the new account, so everything is repeated here.

### A mistake to learn from (be honest about it)

Two status messages claimed `start`, `share` and `clone` were native Go and "all matched bash". They were **not registered** in the command table (a scripted edit silently didn't match), so the comparison ran bash against bash. It was found and fixed, and `VMGEN_NO_FALLBACK=1` was added so an unported command fails instead of silently falling back. Always use that flag when comparing Go against bash, and never trust a scripted `str.replace` without checking it took effect.

---

## 2. What vmgen is (the real project)

**vmgen is a CLI that creates and manages cloud-init virtual machines on top of quickemu (QEMU/KVM).** It started as one bash script and grew into a personal local "cloud platform":

1. **VMs:** download a cloud image (Ubuntu, Debian, Fedora, Arch, ...), generate cloud-init user-data (user, ssh key, packages), boot via quickemu, ssh in. Also installer-ISO VMs (e.g. Parrot Security) and quickget OS VMs (Windows/macOS), prebuilt disks.
2. **Day-to-day features:** start/stop/rm, ssh with an automatic menu when no name is given, snapshots (qemu-img), clone, resize (cpu/ram/disk/data disk), port forwards, shared folders (virtiofs, not 9p), idle-stop with wake-on-demand (ssh ProxyCommand), auto port forwarding, data disk, `~/.ssh/vmgen.conf` generation, inventory export for Ansible (ini/yaml/json), image catalog (built-in plus user entries), a declarative mode (`vmgen apply` makes reality match a spec file; VMs carry `managed`/`spec_hash`).
3. **Hubs:** a vmgen VM that hosts systemd-nspawn machines inside it (Fedora, Ubuntu 24.04/26.04, Arch; other distros only as plain VMs). Hub OS is selectable. `ssh` into a hub opens the folder you are in.
4. **Spaces (Codespaces-like):** a project workspace = a hub machine named `sp-NAME` with code-server (VS Code in the browser) loading a **local folder** (not a git clone). Per-project tool presets: node, python, go, rust, java, c/c++, embedded, android, flutter, tauri, electron, qt, talos, awscli, kubectl, etc. Services via podman/docker containers inside the hub (postgres, redis...), git push support, port forwarding, GUI passthrough (X11 over ssh -X), zsh + Starship dotfiles by default (`--dotfiles DIR` / `--no-dotfiles`), kubeconfig linking (`space kube link`), reliability (doctor, resume, backups, `[space.X]` in `vmgen.toml`). Registry in `$BASE/.spaces/NAME.env`, hub dir bound at `/run/vmgen`.
5. **Kubernetes:** k3s multi-node clusters across hub VMs (`vmgen k8s`), kubectl/helm/k9s, `k8s pods`. Talos VM provisioning is **wished but not built**.
6. **Containers manager:** `vmgen containers [--hub H] ls|start|stop|logs|exec|stats|images|pull|prune|run...` over ssh to a hub's podman/docker. A Docker-app/Dockerman-style web page was requested; **not built**.
7. **Boxes, microVMs, FireCrab:** distrobox boxes; Firecracker microVMs; **FireCrab** (OCI-image microVM tool; dashboard and API both on port 5523) runs inside a vmgen VM, plus `vmgen setup`. Floci (local AWS) and Termix integrations exist as modules.
8. **Web UI:** a localhost-only web app (`vmgen serve`) with a token-cookie login, machines list, create forms, spaces with code-server, web terminals (ttyd), logs, settings, jobs. The current one is Python + HTMX (`serve/server.py` ~1750 lines, `serve/ui2.py` ~1250 lines); it is being replaced (section 5).

Environment facts the code relies on:

- Dependencies on NixOS come from a **nix-shell bootstrap**: on first run it runs `nix-shell -p <packages>` and caches the resulting PATH at `${XDG_CACHE_HOME:-~/.cache}/vmgen/path-<cksum of package string>`. The cache stays valid while its `/nix/store` dirs exist. Package string (kept identical in bash and Go): `zenity gum cloud-utils quickemu qemu wget curl gawk gnugrep coreutils util-linux iproute2 openssh rsync inotify-tools virtiofsd jq python3 ttyd socat distrobox podman firecracker e2fsprogs fakeroot zstd nftables awscli2 kubectl kubernetes-helm k9s opentofu`. Skipped when `VMGEN_NO_NIX` or `VMGEN_IN_NIX` is set.
- VM registry: files in `$VMGEN_HOME` (default under `~/vmgen`-style base): `NAME.meta` (bash `printf %q` lines; the Go `Quote`/`Unquote` must stay sourceable by bash), `NAME.conf` (quickemu config), `NAME.shares` (tab-separated: tag, host path, guest path, ro|rw|raw), `NAME/` dir (disk.qcow2, seed.iso, user-data, meta-data, monitor socket, vfs-*.pid/sock). Default ssh port is `2200 + cksum(name+"\n") % 700`, bumped until free (POSIX cksum reimplemented in Go).
- "Is it running?" = its ssh port is listening (Go reads `/proc/net/tcp` and `tcp6`, state `0A`; **Linux-only**).

---

## 3. Decisions made, in order (the history)

Earlier phases (before the Go rewrite) delivered: the bash modular layout (`lib/*.sh`), images/catalog, installer VMs, declarative apply, hubs, spaces, k8s, containers, FireCrab, the Python web UI, responsive CSS, dotfiles/presets/kubeconfig/GUI passthrough, inventory export.

Key decisions in the latest stretch:

1. **Desktop app: dropped.** An Electron/GTK desktop app and a "dock everything in one window" idea were explored, then the user said the web UI is the only thing. The `desktop/` folder and `lib/desktop.sh` were removed. A Rust/iced desktop idea was discussed only.
2. **WezTerm: dropped** (was for terminal multiplexing; user also dislikes tmux). Persistent sessions via `shpool` were discussed but not built.
3. **Rewrite everything in Go**, including the web UI, because the bash script became too big. Rust and Go were weighed; user chose **Go**. Constraints agreed: same repo, **new folder** (Go code under `cmd/` and `internal/`, bash kept in place until cutover); **CLI keeps identical commands and flags**; new UI in **Portainer/dashboard style**; **no tests**; **web UI only**.
4. **Languages from official sources** (in spaces): go.dev, nodejs.org (LTS), rustup, Temurin + Maven, uv for Python. Distro packages only for prerequisites. Presets pull in dependencies (`tauri` -> node+rust, `electron` -> node, `android` -> java). Node uses a per-user npm prefix (`~/.npm-global`) to avoid EACCES for global installs. Existing spaces need `vmgen space rebuild NAME`.
5. **Host independence: any Linux distro, Linux only.** BSD hosts were discussed and explicitly **rejected** ("be realistic"). Non-systemd hosts (OpenRC, runit) are in scope for the host; sudo or doas is acceptable for the few root steps. Nix is acceptable where installable, but the plan is a tool check with per-distro install hints (`internal/hostdeps`) so Nix is a convenience, not a requirement. Known caveats for non-NixOS: `nix-shell -p` needs a nixpkgs channel (pin nixpkgs instead), `/dev/kvm` group membership, Nix's qemu has GPU quirks (vmgen runs headless over VNC sockets, so mostly avoided), SELinux/AppArmor untested, musl hosts (Alpine) untested, busybox lacks some GNU options the bash code uses (the Go port removes most of those).
6. **Hubs on non-systemd _hosts_ are a non-issue:** nspawn runs inside the guest VM (Ubuntu/Fedora/Arch with systemd). A machine-backend abstraction (nspawn / LXC or Incus / distrobox) was discussed for the future but is not required for host independence.
7. **gum removed, replaced by a built-in terminal UI using Bubble Tea** (Charm libraries). The sandbox has no network for Go modules, so the user supplied a vendored copy (`tuideps-clean.tar.gz`: `go.mod`, `go.sum`, `vendor/`). The Go line in `go.mod` was set to 1.24 (sandbox Go is 1.24.7; user's archive said 1.26.8). `zenity` can leave the dependency list too once the desktop pieces are gone.
8. **Vendored patch:** Bubble Tea's `tea_init.go` init() queries the terminal's background colour at program start (stalls up to 5 s in terminals that don't answer, and would run on every vmgen command). It is made a no-op; `internal/tui.New()` sets the theme itself (`VMGEN_THEME=light` for light terminals). Documented in `vendor/PATCHES.md`, reapply with `make vendor-patch` after re-vendoring.

---

## 4. The Go port: current state

### Module layout (each package does one thing; `internal/cli` only parses args and calls them)

| Package             | Job                                                                                                                                                              |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cmd/vmgen`         | entry; uses the Bubble Tea UI when stdin/stdout is a terminal and `VMGEN_PLAIN`/`TERM=dumb` aren't set                                                           |
| `internal/cli`      | one file per command; `cli.go` has the native-command map, `fallback.go` execs the bash script for unported commands (`bashRun` runs it as a subprocess)         |
| `internal/registry` | `.meta` parse/write (`Meta`), `Names/Exists/Load/State/Listening`, ports, name validation, shares, quickemu `.conf` writer (`WriteConf`, byte-identical to bash) |
| `internal/vmrun`    | run/stop VMs: quickemu kill, ACPI power-down via QEMU monitor socket, virtiofsd daemons, waitSSH, share mounting, data fs grow                                   |
| `internal/vminfo`   | one value describing a VM (record, state, forwards, shares, snapshots); used by CLI `info`/`ls --json` and the web UI                                            |
| `internal/snap`     | `qemu-img snapshot -l` parsing                                                                                                                                   |
| `internal/sshconf`  | `~/.ssh/vmgen.conf` render/write, Include install/remove                                                                                                         |
| `internal/settings` | `vmgen config` values (default_cpus, default_ram, default_disk, default_idle, services_engine, firecrab_url, firecrab_api)                                       |
| `internal/nixenv`   | the nix-shell bootstrap, cache shared with bash                                                                                                                  |
| `internal/hostdeps` | **unreviewed**: detects package manager/missing tools, installs; quickemu from its GitHub release                                                                |
| `internal/runner`   | the one place external programs are started                                                                                                                      |
| `internal/ui`       | messages and tables (`✓ · !`), `Fatal` error type with exit code                                                                                                 |
| `internal/prompt`   | the interface for asking/progress (Choose, Confirm, Input, Spin, Box) plus a plain implementation that works in pipes                                            |
| `internal/tui`      | the Bubble Tea implementation of `prompt`                                                                                                                        |
| `internal/jobs`     | background job manager: runs the vmgen binary itself, keeps output                                                                                               |
| `internal/web/...`  | the new web server (below)                                                                                                                                       |

### Commands that are native Go now

`config`, `ls` (table and `--json`), `info` (and `--json`), `ssh-config` (`--print|--install|--remove`, sync), `inventory` (`--ini|--yaml|--json`), `start`, `stop`, `rm`/`delete`, `ssh` (hub with no command still hands to bash), `snapshot`/`snap`, `snapshots`/`snaps`, `restore`, `snapshot-rm`, `forward add|ls|rm`, `resize`, `clone`, `share add|ls|rm`, `_meta`, `serve` (new, see below), `setup` (**unreviewed**), `--version` (`4.0-go`).
Verified: a 34-case differential script (Go with `VMGEN_NO_FALLBACK=1` vs the bash `vmgen`, on copies of a fixture home with stub `qemu-img`/`ssh`/`quickemu` from `tests/stubs`) shows 0 differences. The plain `ls`/`forward ls`/`snapshots` tables differ only where `column` is missing in the sandbox (bash then prints `|` separators).
**Not verified on a real running VM:** ACPI/ssh poweroff, force-kill, virtiofsd start, share mounting, boot waiting.

### Still bash (handed over via fallback)

`create` and the interactive wizard, `images`, `push`/`pull`, `idle`/wake (`_wake`), `console`, hubs (`hub`, `machine`), spaces, `k8s`, `containers`, boxes, microVM/FireCrab, `apply`/declare, `service`, `termix`, `floci`, `menu`.

### The web server (new, Go, stdlib + embedded assets) — built this session, smoke-tested only

Layout under `internal/web/`:

- `server.go` wires modules, `guard.go` is the security layer. `app/` holds the shared context (`App{Base, Jobs, View}`) and the `Module` interface (`Nav()`, `Mount(mux, app)`). `view/` embeds templates and static files and renders pages/fragments. Modules: `overview/`, `machines/`, `jobsui/`, `settingsui/`.
- Behaviour kept from the Python server: listens on **127.0.0.1 only**, port `VMGEN_SERVE_PORT` (default 8765); Host header must be localhost:PORT; session via a `?token=` URL that sets an HttpOnly SameSite=Strict cookie (or `Authorization: Bearer`); token from `VMGEN_SERVE_TOKEN`, else `~/.config/vmgen/token` (saved by `service install`), else random; every POST needs a same-origin `Origin` header; CSP `default-src 'self'` with no inline scripts.
- Pages so far: **Overview** (tiles, running machines, recent jobs), **Machines** (live-updating list with filter and Start/Stop/Delete buttons; machine detail with resources, access, forwards, shares, snapshots, take/restore/delete snapshot), **Jobs** (list and live log), **Settings** (the `vmgen config` values), plus `/jobs.json`. UI is HTMX (vendored `htmx.min.js`) + Go `html/template`, no JS build. Portainer-style: dark navy sidebar, light content, dark mode via `prefers-color-scheme`, responsive.
- Actions run as background **jobs** (the manager runs this same binary with `start NAME` etc.), so slow operations never block the page.
- Smoke test results: auth/host/origin guards respond 401/403/403 correctly, all pages return 200, a start job runs and its log is visible, screenshot of the machines page looks right. A job in the test showed "failed" only because the fixture VM had no `.conf`.
- **Not yet ported from the Python UI:** create-machine form, images/catalog page, declarative view, spaces (create, list, code-server, tabs, kube, services, GUI), hubs/boxes/microVM/FireCrab pages, web terminals (ttyd proxy/lifecycle), console and log streaming (SSE), health/doctor page, command palette, bulk actions, ports page, events counter. The Python server stays the working UI until the cutover.

---

## 5. What we are building right now (the very next steps)

Immediate state when this handoff was written: the Go web foundation compiles and was smoke-tested; `go vet ./...` is clean. Then, in the agreed order:

1. **Finish the web server by area, one module per area**, each with its own package, template folder and routes:
   machines create form (needs native `create`), images, spaces, hubs/boxes, containers (Dockerman-style, with a pods tab), k8s, terminals (ttyd), logs/console, health, FireCrab. Terminals keep using ttyd (xterm.js can't be fetched in the sandbox).
2. **Port `create` natively**: image resolution (catalog + `images.toml`), cloud-init user-data generation, ssh key picking, random password, `host_gitconfig`, plan summary (use `prompt.Box`), downloads with caching in `$BASE/.images`. Plan: cloud-image kind native; wizard and installer-ISO/quickget kinds can stay in bash first. Compare generated `user-data` and `.conf` byte for byte against bash.
3. **Then the remaining phases:** images/push/pull/idle/console, then hubs/spaces/services/k8s/boxes/FireCrab/declarative (apply), then **cutover** (Go binary becomes `vmgen`, bash removed, Python server removed).
4. **Linux host independence work:** review and finish `internal/hostdeps` and `setup`; pin nixpkgs in the bootstrap (so `nix-shell -p` works without a configured channel); `vmgen doctor` checks (`/dev/kvm` access and `kvm` group, missing tools with per-distro install hints); a `VMGEN_SUDO` setting that auto-detects `sudo`/`doas`/`run0`; audit bash for host-side `systemctl` and GNU-only options.
5. **Replace remaining gum use** in bash paths as they're ported (gum disappears fully at cutover); drop `zenity` and `gum` from the nix package list then.

---

## 6. Future roadmap and wishes

Agreed, not yet started:

- **In-window "dock"** for terminals, consoles, logs and VS Code: per-button "New tab / In this window", Shift+click inverts, a default in Settings, a bottom dock (suggestion). Default stays "open in a new tab/window". Open questions the user never answered: dock position (bottom vs right) and whether the choice is stored per browser or as a vmgen setting.
- **Lower memory use** (the user has 8 GB RAM): idle-stop for spaces, a one-editor-at-a-time option, lower default hub sizes.
- **Containers web page** (Docker-app style) with pods.
- **machine-backend abstraction** for hubs (nspawn default; Incus/LXC or distrobox as alternatives) — only if it becomes useful.

Wishes mentioned over time, unbuilt: shpool persistent sessions, USB passthrough, Talos VM provisioning (`k8s create --talos`), native Wayland forwarding, Termix alongside the UI, Floci with Terraform/Ansible for DevOps practice, more embedded/mobile coverage.

Out of scope (explicitly decided): desktop app, WezTerm, tmux, BSD or non-Linux hosts, tests.

---

## 7. How to build, run and verify

```
cd vmgen
go vet ./... && go build -o bin/vmgen-go ./cmd/vmgen      # vendor/ is used automatically, offline
make go-build            # the same plus install helpers: make go-install
bin/vmgen-go serve --port 8765      # then open the printed URL
```

Useful env vars: `VMGEN_HOME` (VM base dir), `VMGEN_PLAIN=1` (no colours/TUI), `VMGEN_THEME=light`, `VMGEN_NO_NIX=1`, `VMGEN_NO_FALLBACK=1` (fail instead of calling bash), `VMGEN_SH` (path of the bash script), `VMGEN_SERVE_PORT`, `VMGEN_SERVE_TOKEN`, `VMGEN_TOKEN_FILE`, `VMGEN_SSH_CONF`, `VMGEN_SSH_MAIN`, `VMGEN_SETTINGS`.

How comparison was done: copy a fixture VM home (a few `.meta` files plus dirs), put `tests/stubs` first on PATH (fake `qemu-img`, `ssh`, `quickemu`), run each command with the Go binary (`VMGEN_NO_FALLBACK=1`) and with `bash vmgen`, snapshot the home directory afterwards and diff stdout, exit code and files. Do the same for every command you port. TUI behaviour was checked by driving a pseudo-terminal from Python (`pty`) with scripted key presses.

Bash side: `vmgen` (entry) + `lib/*.sh` modules; `vmgen --help`, README.md has the full command list. The Go binary finds the bash script via `VMGEN_SH`, else next to the executable (`vmgen.sh`, `../vmgen`, `vmgen`).

---

## 8. Honest status summary

- Working and compared against bash in the sandbox: the native commands listed in section 4.
- Compiles but only smoke-tested (no browser interaction beyond screenshots and curl): the new web server and the Bubble Tea prompts (picker, confirm and text input were driven through a pty; the spinner and the framed `Box` were not).
- **Never run for real on the user's machine in this phase:** anything that boots a VM (start/stop paths, virtiofsd, share mounting), the whole Go web UI, the nixenv bootstrap, `hostdeps`/`setup`.
- Unreviewed code of uncertain origin: `internal/hostdeps/*` and `internal/cli/cmd_setup.go`. They compile, `setup` is registered, but nobody has read them end to end.
- The bash test suite is stale. The user doesn't want tests.
- The Python web UI is still the complete UI; the Go UI covers only four areas so far.
- Flake changes made earlier are untested.

---

## 9. Suggested first message to the new Claude

"I'm continuing a project called vmgen (cloud-init VMs on quickemu, NixOS host, being rewritten from bash into Go). Read `vmgen-handoff.md` fully, then unpack `vmgen.tar.gz`. Do not claim anything is tested unless you ran it. Next task: <choose: port `create` natively | build the next web module | Linux host independence (hostdeps review, doctor, pinned nixpkgs)>."
