---
title: vmgen.yaml
description: Every setting of a project's vmgen.yaml, what vmgen.lock holds, and what happens when they change.
---

`vmgen.yaml` in a project's folder says what its machine has. `vmgen up` writes it for you, `vmgen save` writes it from a machine you have,
and you can write it by hand. Commit it together with `vmgen.lock`.

Every line is optional. A misspelled setting is an error, never ignored.

```yaml title="vmgen.yaml"
with: [node@22, zig@0.13]
apt: [libpq-dev]
services: [postgres]
ports: [3000]
allow: [11434]
memory: 4096
cpus: 4
idle: 30
env:
  DATABASE_URL: postgres://postgres:dev@localhost:5432/postgres
setup:
  - pnpm install
start:
  - pnpm dev
extensions: [dbaeumer.vscode-eslint]
```

## What is in the machine

| Setting | Meaning |
| --- | --- |
| `with` | [Presets](/vmgen/reference/presets/#presets) and [mise](https://mise.jdx.dev/) tools, with a version after `@` if you like |
| `apt` | Debian packages |
| `services` | [Databases and other services](/vmgen/reference/presets/#services) that start with the machine |
| `env` | Variables for everything that runs in the machine |
| `extensions` | VS Code extensions, as `PUBLISHER.NAME`, installed by `vmgen code` |

Values in `env` cannot contain quotes, `$`, backticks or backslashes. `PATH`, `HOME`, `USER`, `SHELL` and `LOGNAME` cannot be set. The file is
committed, so do not put real secrets in it.

## Commands

| Setting | When it runs |
| --- | --- |
| `setup` | Once, in the project folder, after the machine is made. Again only when these commands change |
| `start` | At every start, in the background. `vmgen log NAME start` shows the output |

They run inside the machine, never on your computer.

## Network

| Setting | Meaning |
| --- | --- |
| `ports` | Always opened on your computer's localhost, 1024 to 65535. The server must listen on `0.0.0.0` |
| `allow` | Ports of your computer's localhost that the machine may reach, 1024 to 65535 |

You rarely need `ports`: any port from 1024 to 32767 opens by itself while a program inside listens on it. A port cannot be in both lists.

## Limits

| Setting | Meaning | Without it |
| --- | --- | --- |
| `memory` | The most memory it can use, in MiB, 512 to 65536. What it does not use goes back to your computer | 2048 |
| `cpus` | Processors, 1 to 64 | 2 |
| `idle` | Minutes without use before it turns itself off; `0` is never | 30 |

## When the file changes

After you edit it, or `git pull` brings a new one:

```sh
vmgen apply
```

`vmgen up` does this too, and `start`, `shell` and `code` tell you when it is due. The machine becomes what the lists say, so something you added
only with `vmgen set` or `vmgen allow` goes away. Changed ports, memory or CPUs need a restart; `vmgen apply --restart` does both.

## Files from other people

Some settings reach out of the machine, so vmgen asks you before it follows them:

- `allow`, which reaches servers on your computer;
- the presets `gui`, `gpu` and `mic`;
- tools from outside mise's own list, such as `github:owner/repo`, because they are installed on your computer.

In a script, `--trust` answers yes. `--git` is always your own choice, so it cannot be in the file. For code you do not trust at all, use
[`vmgen try`](/vmgen/guides/untrusted-code/), which does not follow the file.

## vmgen.lock

vmgen writes this file. It holds the exact version and checksum of each tool, and the exact image of each service:

```yaml title="vmgen.lock"
version: 1
tools:
  node@22:
    version: 22.24.0
    checksums:
      linux-x64: sha256:041b90ba23e6cdf953295aa9eb437e4eba1e161eb492d52b63c1860ae428a463
services:
  postgres: docker.io/library/postgres:17-alpine@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325
```

If a download no longer matches its checksum, vmgen refuses it. `vmgen upgrade` takes newer versions and writes them here.

Not locked: Debian packages, and `nightly` or `beta` toolchains. Rust has no checksum here, because its installer checks its own downloads.

After a merge conflict in this file, take either side and run `vmgen apply`.
