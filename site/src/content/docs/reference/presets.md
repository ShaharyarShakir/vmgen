---
title: Presets and services
description: The ready-made sets of tools for --with, and the databases and other services for --service.
editUrl: false
# made by: go test ./internal/cli -run TestSitePages -update
---

`vmgen sets` prints this list for the version you have.

## Presets

For `--with`, or `with:` in `vmgen.yaml`. Any other name is looked up as a [mise](https://mise.jdx.dev/) tool, such as `zig@0.13` or `terraform`.

| Preset | What it adds |
| --- | --- |
| `bun` | Bun |
| `c` | clang, gdb, cmake, ninja (gcc and make are always there) |
| `containers` | Podman, to run containers inside (not Docker: the kernel lacks what it needs) |
| `deno` | Deno |
| `dotnet` | .NET 10 SDK |
| `elixir` | Elixir 1.18 and Erlang 27 (Debian's) with mix |
| `embedded` | ARM Cortex-M and other bare metal: gcc, newlib, gdb-multiarch, openocd, QEMU (no USB inside: flash from this computer) |
| `ethereum` | Foundry (forge, cast, anvil) and Node.js 22 |
| `go` | Go |
| `gpu` | Vulkan on this computer's GPU instead of the CPU; programs inside reach the host's graphics driver |
| `gpui` | Rust GPUI desktop apps: Rust, windows and the libraries GPUI builds against |
| `gui` | windows on this desktop, with OpenGL and Vulkan drawn by the CPU (Wayland apps) |
| `java` | Java 21 |
| `kernel` | building Linux kernels and booting them in QEMU inside (give it -m 4096 -c 4) |
| `mic` | this computer's microphone, only while a program inside is recording |
| `node` | Node.js 22 and pnpm |
| `php` | PHP 8.4 (Debian's) with Composer and the usual extensions |
| `python` | Python 3.12 and uv |
| `ruby` | Ruby 3.4 with Bundler, and what gems with C code build against |
| `rust` | Rust (stable) with cargo |
| `solana` | Rust, Node.js 22, solana CLI (agave) and anchor |
| `speech` | voice apps: the microphone and what speech engines such as Whisper build against |
| `tauri` | Tauri desktop apps: Rust, Node.js, windows and the libraries Tauri builds against |
| `zig` | Zig |

## Services

For `--service`, or `services:` in `vmgen.yaml`. See [Add a database](/vmgen/guides/databases/).

| Service | What it is | Ports on localhost |
| --- | --- | --- |
| `mailpit` | Mailpit, catches the mail your app sends: SMTP with any password, web page on port 8025 | 1025, 8025 |
| `mariadb` | MariaDB 11, user root, password dev | 3306 |
| `meilisearch` | Meilisearch 1, no key | 7700 |
| `mongodb` | MongoDB 8, no password | 27017 |
| `mysql` | MySQL 8.4, user root, password dev | 3306 |
| `nats` | NATS 2, no password, without JetStream (nothing is kept) | 4222 |
| `postgres` | PostgreSQL 17, user postgres, password dev | 5432 |
| `rabbitmq` | RabbitMQ 4, user guest, password guest, web page on port 15672 | 5672, 15672 |
| `redis` | Redis | 6379 |
| `rustfs` | RustFS, S3 storage in place of MinIO, both keys rustfsadmin, web page at localhost:9001/rustfs/console/ | 9000, 9001 |

## Make your own

A preset is a small file, `~/.vms/presets/NAME.preset`:

```text title="~/.vms/presets/shop.preset"
about: what our shop needs
include: node
tools: terraform
apt: libpq-dev graphicsmagick
services: postgres
```

`include` takes in other presets, `tools` are mise tools, and `apt` are Debian packages. An optional `check` is a command that
`vmgen doctor --presets shop` runs in a throwaway machine to see that the preset works.

A service is `~/.vms/services/NAME.service`:

```text title="~/.vms/services/memcached.service"
about: Memcached
image: docker.io/library/memcached:1-alpine
port: 11211
```

It can also have `env` (one `KEY=VALUE` a line), `volume` (the folder in the container whose content is kept) and `ports` (more
ports). Others do not have your files: `vmgen save` writes the tools of your own presets out in `vmgen.yaml`.
