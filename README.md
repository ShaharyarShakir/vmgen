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

Linux on x86_64 with KVM (`/dev/kvm`). Three ways, all on the [install page](https://shaharyarshakir.github.io/vmgen/install/):

```
nix build .#vmgen && ./result/bin/vmgen                      # with Nix, from a checkout
gh release download -R ShaharyarShakir/vmgen -p '*linux-amd64.tar.gz'   # the release: one static program
sh install.sh                                                # checks this computer first, then installs the release
```

Without Nix you need QEMU, virtiofsd and passt from your distribution; the page lists the packages for Debian, Fedora and Arch,
and the one setting Ubuntu needs. Then `vmgen doctor` makes a throwaway machine and says what works.

## Use it

```
cd ~/projects/web && vmgen up     # reads the project, shows a plan, makes the machine, opens a shell
vmgen try https://github.com/owner/repo   # code you do not trust: removed afterwards
vmgen                             # the dashboard
vmgen --on box ls                 # machines on your own server, reached over your tailnet
vmgen --help                      # every command
```

## Documentation

Everything else is on the site: **https://shaharyarshakir.github.io/vmgen/**

- [First project](https://shaharyarshakir.github.io/vmgen/first-project/), [untrusted code](https://shaharyarshakir.github.io/vmgen/guides/untrusted-code/), [databases](https://shaharyarshakir.github.io/vmgen/guides/databases/), [editors](https://shaharyarshakir.github.io/vmgen/guides/editors/)
- [Commands](https://shaharyarshakir.github.io/vmgen/reference/commands/), [`vmgen.yaml`](https://shaharyarshakir.github.io/vmgen/reference/vmgen-yaml/), [isolation](https://shaharyarshakir.github.io/vmgen/reference/isolation/), [presets](https://shaharyarshakir.github.io/vmgen/reference/presets/), [for scripts](https://shaharyarshakir.github.io/vmgen/reference/scripts/), [troubleshooting](https://shaharyarshakir.github.io/vmgen/reference/troubleshooting/)

## Working on vmgen

`go` comes from the flake: `nix develop --command sh -c 'go vet ./... && go test ./... && make build && make install'`.
Dependencies are vendored. `vmgen up` in this repository makes a machine with Go and Node.

- **Checks:** `ci.yml` runs vet, gofmt, the tests with the race detector, a static build, govulncheck and the Nix build on every pull request.
  `doctor.yml` boots real machines on an Ubuntu runner.
- **The site** is in `site/` (Astro Starlight). `npm --prefix site run dev` shows it on http://localhost:4321/vmgen/. The Commands and
  Presets pages are made from the program: after changing a help text, a preset or a service, run
  `go test ./internal/cli -run TestSitePages -update`.
- **The demo:** `docs/demo.sh` records it again with [vhs](https://github.com/charmbracelet/vhs).
- **Releases:** pushing a tag such as `v0.2.0` runs `release.yml`; the version in `internal/cli/cli.go` and `flake.nix` and
  the notes in `docs/releases/` come first. Tags are made by the owner.
- Notes for coding agents are in [AGENTS.md](AGENTS.md).

## License

[Apache License 2.0](LICENSE). The libraries in `vendor/` keep their own licenses.
