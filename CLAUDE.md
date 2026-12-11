# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Project rules, owner preferences and what is verified live in AGENTS.md:

@AGENTS.md

## Commands

`go` is not on the host PATH. Run Go commands through the flake dev shell (the first run can take minutes):

```
nix develop --command sh -c 'go vet ./... && go test ./... && gofmt -l cmd internal'
nix develop --command go test ./internal/envs -run TestName -v      # one test
```

**After every code change, build and install before reporting the task done**, so the owner always runs the
new binary:

```
nix develop --command sh -c 'make build && make install'
```

The `vmgen` on PATH is a copy at `~/.local/share/vmgen/vmgen`. If the build or install fails, say so.
After changing `internal/envs`, run `vmgen doctor` on the host (about 30 s, or 2 min when the base rebuilds).

## Architecture

**CLI.** `cmd/vmgen` picks the Bubble Tea or plain `internal/prompt` implementation, then calls `cli.Main`.
Commands register from `init()` in `internal/cli/cmd_*.go`; no arguments at a terminal opens `internal/dash`.

**State is files** under `$VMGEN_HOME` (default `~/.vms`): `envs/NAME/env.json` and the disk, base disks in
`envs/.bases`, the shared mise store in `.tools`, caches in `.cache`. "Running" means the pid file names a
QEMU process whose command line holds the environment's disk.

**Inside the machine.** Everything that runs there is in `internal/envs/guest.go` as Go strings: setup (run
once over the serial console while the base is built, with bash as PID 1), `vmgen-boot` (applies the
environment's settings from the read-only `vmgen` share before ssh starts), `vmgen-idle`, `vmgen-packages`.
`go test` checks them only as text; `vmgen doctor` runs them. Their text is part of the base key, so any change
rebuilds the base on the next `new` and existing environments keep the base they were made on.

**Reaching a machine.** ssh to a random 127.0.0.1 port with vmgen's own key (`envs/.ssh`) and a known_hosts per
environment; `vmgen _proxy NAME` is the ProxyCommand that starts a stopped environment for editors.

**Dependencies.** Vendored in `vendor/` (flake `vendorHash = null`). Host programs come from
`internal/nixenv` (`Packages`) on NixOS; the flake's `runtimeDeps` is a separate list.
