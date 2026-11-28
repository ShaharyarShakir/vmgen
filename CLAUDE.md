# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Project rules, owner preferences and the unverified-on-real-host list live in AGENTS.md:

@AGENTS.md

## Commands

`go` is not on the host PATH. Run Go commands through the flake dev shell (the first run can take minutes):

```
nix develop --command sh -c 'go vet ./... && go test ./... && gofmt -l cmd internal'
nix develop --command go test ./internal/hub -run TestName -v      # one test
nix develop --command make install                                 # vet, build, install to ~/.local
```

**After every change to the code or `dotfiles-vmgen/`, build and install before reporting the task done**,
so the owner always runs the new binary:

```
nix develop --command sh -c 'make build && make install'
```

The `vmgen` on PATH is a copy at `~/.local/share/vmgen/vmgen`, so a source fix does nothing there until this
has run. If the build or install fails, say so. A running `vmgen serve` keeps the old binary until restarted
(`vmgen service restart`). Existing spaces keep scripts written when they were made (see below).

## Which docs are current

The code is Go only. Parts of the repo still describe the old bash version: README.md sections "Layout",
"Adding a command", "Tests" and "Go rewrite"; vmgen.md below its first paragraph (including "no tests are wanted",
which is no longer true); the package comment in `internal/cli/cli.go`. Trust the code and AGENTS.md over them.

## Architecture

**CLI.** `cmd/vmgen` picks the Bubble Tea or plain `internal/prompt` implementation, then calls `cli.Main`.
Commands are the `native` map in `internal/cli/cli.go` (plus `register()` from a file's `init()`).
`internal/cli` holds `cmd_*.go`; reusable logic lives in the other `internal/` packages. Help text is `cmd_help.go`.

**State is files.** VMs are `NAME.meta` / `NAME.conf` / `NAME.shares` plus a `NAME/` folder under
`$VMGEN_HOME` (default `~/.vms`), handled by `internal/registry`. Spaces are recorded under `$BASE/.spaces/`
(`internal/space`). "Running" means the VM's ssh port is listening.

**Three layers for a space.** Host, then a hub VM (quickemu), then an nspawn machine `sp-NAME` inside the hub.
Nothing runs in a space directly from the host: `space.HubSSH` / `space.HubSudo` reach the hub, and
`machinectl shell` (`spaceRoot` in `cmd_spacesvc.go`) enters the machine. Most behaviour is therefore bash
generated as Go strings, which `go test` checks only as text or against fake runners. Distro and security
differences (SELinux on Fedora hubs, tools missing on Arch) show up only on a real hub.

**Where space scripts live.**
- `internal/hub/hub.go`, `create.go`: machine create/remove. `fast.go`: shared base per `BaseKey`, then a
  reflink copy per space; changing the base script changes the key and rebuilds the base.
- `internal/cli/cmd_space.go`, `cmd_spacesvc.go`, `cmd_spaceadd.go`: create, start/services/ssh-agent, add later.
- The mise/PATH profile text exists twice: `profileEnvTmpl` in `hub/fast.go` and the profile in
  `spaceEditorScript` in `cmd_space.go`. Change both.
- Existing spaces keep the profile written when they were made.

**Shared tool store.** `internal/toolchain` installs with mise on the host into `$BASE/.tools`, which hubs
share and spaces see read-only at `/opt/vmgen-tools`; package caches are `/var/cache/vmgen`. Installs cannot
happen from inside a space. `/etc/vmgen/shims` in each machine decides which tools are on PATH, and
`$BASE/.tools/pins/sp-NAME.toml` (`toolchain/pins.go`) decides versions. Owner's model: install once, use
everywhere; vmgen's files stay out of the project folder.

**Web.** `internal/web`: `server.go` mounts `app.Module` implementations (`Nav`, `Mount`), one package per
area; `guard.go` is the security layer; templates and static files are embedded in `web/view`. Long actions
run as `internal/jobs`, which re-runs the vmgen binary.

**Dependencies.** Vendored in `vendor/` (flake `vendorHash = null`). Host programs come from
`internal/nixenv` (`Packages` list) on NixOS and `internal/hostdeps` elsewhere; the flake's `runtimeDeps`
is a separate list. `vmgen` looks for `dotfiles-vmgen/` next to its own binary.
