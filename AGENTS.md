# vmgen: notes for coding agents

vmgen is a Go CLI and local web UI for cloud-init VMs on quickemu. Read README.md and vmgen.md first.

## Verify
- Build: `go build -buildvcs=false ./...`
- Check: `go vet ./... && go test ./... && go fmt ./...`
- Nix: `nix flake check --no-build` and `nix build .#vmgen` (dependencies are vendored, vendorHash = null)

## About the owner
- Host: NixOS 26.05, user shaharyar, 8 GB RAM, i5-10310U. VM home is ~/.vms.
- Very busy. Keep plans and answers short. Say when something is unclear and give a short plan
  before big changes. "do what seem fit" means: go ahead with best judgment.
- CLI first. The web UI is for monitoring and an overview only.
- Also writes crux (Rust C/C++ package manager) and does kernel, driver and embedded Linux work.

## Standing decisions
- Go stdlib plus vendored Bubble Tea/lipgloss. Linux only. Server on 127.0.0.1 only.
- Web UI only (Go templates + HTMX, CSP forbids inline scripts). No desktop app.
- Keep our own implementations where possible.
- Be honest about what is verified. Say plainly what was only tested with fakes.
- The bash version is retired only after real-host verification.
- Hubs use btrfs (zstd) on /var/lib/machines. No overlayfs path. Old VMs/ext4 hubs are disposable.

## Main feature: SPACES
A space is a systemd-nspawn machine `sp-NAME` in a hub VM. The project folder is bound to /workspace.
Shared tools in /opt/vmgen-tools, package cache in /var/cache/vmgen, code-server as a systemd unit,
services via podman. Everything on demand. Goal: a new space with its tools in 2 to 3 seconds after
the first setup (fast path: internal/hub/fast.go, shared base per key, then cp --reflink per space).
Other features get bug fixes only.

## Rules
- Every user value that reaches a shell goes through `internal/sh.Quote` or strict validation
  (see sh.EnvUser for $USER, hub.checkPath/nspawnPath for bind paths, cli.validateSpaceNew).
- Add tests with fakes. Name what a test does not prove.
- Keep README and help text in step with the code.
- Commit small. Commit trailer chosen by the owner:
  `Co-Authored-By: Claude <noreply@anthropic.com>`
- Finish each task with: what changed, what is verified, what is not.

## Where things stand (paused 2026-11-28)
The owner paused here to save tokens. Do not start new work until asked.

**Branches (unmerged, only the owner merges), in order:** `projects-folder-share`, then `agent-environments`
(stacked on it, holds everything below). `worktree-instructions` is separate. The installed vmgen is built from
`agent-environments`.

**Spaces, done and run on the real host:** hubs share only `--projects` folders; `space start` refuses a space with
no machine and reopens its ssh tunnel; npm works in new spaces; `space new --ssh` no longer races the boot;
T3 Code desktop connects to a space over ssh (host needed gnome-keyring).

**AI part, done:** `vmgen agent new/ls/logs/attach/stop/rm`, `--sandbox` with diff/approve/discard and protected
paths (run on the real hub with the `shell` agent only); `vmgen login claude` and `space new --agents` /
`space agents` (made-up token only).

**Spaces, open (no AI):**
- Real host never ran: `space gui`, `mcu run`, hub distros other than fedora; most other space subcommands have
  no recorded real-host run. The 2-3 s creation goal was not met (4.3 s measured).
- ssh hosts of spaces do not wake an idle-stopped hub.
- The records `ai-engineering` and `linux-kernel-driver-dev` have no machines (older than the current hub).
- Unexplained "database refused on first shell"; false cloud-init warning.
- Audit: AUDIT-PROMPTS.md 1-5 except 1b done; open gaps in SECURITY.md (no user namespaces, shared folders are
  read-write in the hub, code-server without password, curl|sh installs, ssh host keys, open internet). Not
  audited: web file manager, labs, containers, k8s, microVMs, cloud-init scripts, AI gateway internals, and the
  code added on 2026-11-28 (shares, agent runs, sandbox, logins).

**AI part, left for later (master plan order):** git worktree sandbox backend (git repos need `--no-git` today);
egress proxy and private network; checkpoint/rollback; `agent review` and web page; microvm isolation; real
claude run (needs an Anthropic API key); codex/opencode/antigravity in agent runs; saved logins for those three;
T3 linking/phone, GitHub, kernel loop, software factory, remote targets. Rotate nothing into agent runs: they
never get the owner's logins.

## NOT verified on a real host (treat as suspect)
- Spaces fast path, the btrfs data disk (HubDataDiskScript), the 2 to 3 second goal
- Kernel build, rootfs, run, gdb scripts; crux install in a space; --lsp tool names in mise
- Nix flake on aarch64; MicroShift Copr package names; all netplan/nspawn hub scripts
- Ghostboard integration (nothing built yet)

## Feature order (propose a 10-line plan before each)
1. Shared crux cache across spaces (one cache folder bound into all spaces).
2. Tool profiles: `--profile web|go|rust|c|kernel`.
3. Fast services: pre-pulled images, ready Postgres data folder, versions 16/17/18, pgvector,
   snapshot/restore of a space database.
4. Shared git repo mirror for spaces (clone --reference or worktrees).
5. SSH entry ready on create (check `vmgen ssh-config --write` works with VS Code Remote).
6. btrfs snapshots: space backup/restore and database snapshot/restore.
7. Web: a monitoring-only spaces page.
8. Ghostboard integration (see below).
9. Later: microVM phase 2, more labs, tests for untested packages.

## Ghostboard (external project, do NOT edit its repo)
Local, editor-agnostic microcontroller simulator (pnpm monorepo, Node 20+, TypeScript; runs
PlatformIO-built AVR firmware with avr8js). CLI: `ghostboard [--project P] | serve | open | run
[--env E] [--watch] [FIRMWARE] | stop | watch on|off|status`. Binds 127.0.0.1, default port 3000,
never compiles firmware (needs `pio` on PATH), reads ghostboard.json next to platformio.ini. v0.0.0.
- Path comes from GHOSTBOARD_DIR or a vmgen setting; later a pinned release tarball.
- Never proxy its port through the vmgen web server. Use the existing space port-forward code.
- Verify before assuming: is a space's 127.0.0.1 reachable from the hub (nspawn network mode)?
- Steps: (a) `space new --kind mcu` (Node 20, pnpm, PlatformIO, Ghostboard copied read-only into the
  shared tool store, version-stamped); (b) one shared ~/.platformio bound into every space;
  (c) `vmgen mcu open NAME` / `vmgen mcu run NAME` (pio run, then ghostboard run --watch);
  (d) web: link to the forwarded UI + Storage entry for the PlatformIO cache, no embedding;
  (e) later: pinned release tarball.

## Built since the handoff (all verified with fakes only)
Feature order items 1 to 8 exist: shared crux cache, --profile, postgres 16/17/18 + pgvector with ready-made data
folders and snapshots, vmgen-clone git mirror, ssh entry on create, machine snapshots, read-only spaces page,
mcu/Ghostboard (internal/mcu, cmd_mcu.go). Speed: ssh multiplexing (internal/space/mux.go), shared package cache,
`space warm`. Hub data disk is btrfs via internal/datadisk. Nothing has run on a real hub yet.

## Owner preference: everything is opt-in
Nothing goes into a space unless asked for: no database, no browser editor (code-server), no gcc/neovim/ripgrep/fzf
(`--extras`), no ssh (`--ssh`). The owner uses VS Code and Zed over ssh. Everything must also be addable later
(`vmgen space add`, `space editor on|off`). Interactive creation: `space wizard` (Bubble Tea pickers via internal/prompt);
every question also has a flag.

## Audit history (this repo)
Hub scripts, shell quoting, web guard, cache pruning and kernel scripts were audited once
(AUDIT-PROMPTS.md prompts 1 to 5, except 1b). Hardening lives in: internal/hub, internal/cli/spaceinput.go,
internal/web/guard.go, internal/web/filemgr/safe.go, internal/cache, internal/kernel.

## Verified on the real host (2026-11-28, NixOS, fedora hub)
hub create on btrfs; space create/shell/rm with node; base subvolume and snapshot (second space 4.3 s, goal 2-3 s
not met); no home folder inside a space; ssh-agent opt-in on/off; VM ports on 127.0.0.1 and no quickemu share.
Private network per space (internal/hub/privnet.*): isolation probes, port forward to a loopback server, redis,
editor, ssh, hub restart and removal, desktop (vnc), cluster link (with a stand-in API server), autostart/resume,
mcu new/open and `pio run` on a Ghostboard example. NOT run: `space gui`, `mcu run`, other hub distros.
Never use `machinectl shell` to run a command whose result matters: it exits 0 regardless (space.MachineExec). Anything that must cross hub and space needs a bridge (spaceBridges).
Known security gaps: SECURITY.md.

## Worktrees
- Do each piece of work in its own WorkTrunk worktree: `wt switch --create NAME --no-cd`. Do not check out a branch in place.
- Name it after the work (`hardening`, `agent-environments`). No codes like `P0` or `P0M0`, also not when talking about phases.
- Only the owner merges.
