---
title: Scripts and files
description: Use vmgen from scripts and CI, read its JSON output, copy files in and out, and find where it keeps things.
---

## In a script

```sh
vmgen up -y --no-shell
vmgen run web -- pnpm test
```

- `-y` accepts the plan, and `--no-shell` returns when the machine is ready.
- `vmgen run` returns the exit code of your command.
- vmgen never asks questions when it is not at a terminal. A command that would need an answer stops instead, or takes the safe one. Add `-y`
  or `--trust` to say yes.

:::caution[Quotes in vmgen run]
`vmgen run` joins its words into one line for the shell inside, as ssh does. Put a command with quotes, pipes or `&&` in one pair of quotes:

```sh
vmgen run web -- 'cd api && npm test'
```

Do not wrap it in `bash -c '...'`: the inner quotes are lost.
:::

Like ssh, `vmgen run` reads standard input. In a loop or a script that is itself read from standard input, add `</dev/null`.

## Copy files

The project folder is shared, so this is for files outside it, and for try machines:

```sh
vmgen cp web:/var/log/app.log .
vmgen cp ~/data web:/tmp/data
```

An existing file is replaced only with `--force`.

## JSON

`vmgen ls`, `vmgen info` and `vmgen stats` take `--json`. They only read: they start nothing and do not keep a machine awake. Names below stay as they
are; new ones may be added. Lists are `[]` when empty.

### vmgen ls --json

A list of machines, each with:

| Field | Meaning |
| --- | --- |
| `name`, `folder` | Its name and project folder |
| `state` | `stopped`, `running` or `paused` |
| `reason` | Why it is paused, such as `io-error` |
| `try` | Whether it is a try machine |
| `with` | Presets and tools |
| `git` | Whether it has Git access |
| `ports` | `inside`, `here`, and `always` for ones from `-p` |
| `ssh` | Its ssh name, `NAME.vmgen` |

### vmgen info NAME --json

One object, with the fields above and:

| Field | Meaning |
| --- | --- |
| `tools` | `spec`, `name`, and `version` (`""` when it has no exact one) |
| `packages`, `extensions` | Debian packages, VS Code extensions |
| `services` | `name`, `image`, `port` |
| `repo` | The `.git` folder shared by `--repo`, or `""` |
| `allow`, `sites` | Allowed ports, and allowed sites of a try machine |
| `variables` | Names only, never values |
| `memory_mib`, `cpus`, `idle_minutes` | Limits; `idle_minutes` 0 is never |
| `snapshots` | `name`, `taken`; `null` when they could not be read |
| `disk_bytes`, `cache_bytes` | Its own disk, its own downloads |
| `file_changed` | Whether `vmgen apply` is due |
| `base`, `created` | Its base disk, when it was made |

### vmgen stats --json

A list of the running machines, or the one you name in any state:

| Field | Meaning |
| --- | --- |
| `name`, `state`, `reason` | As above |
| `uptime_seconds` | Time since it started |
| `disk_bytes`, `cache_bytes` | As above |
| `qemu`, `helpers`, `total` | Each with `processes`, `memory_bytes`, `cpu_seconds`, and `cpu_percent` over one second; 100 is one processor |

## Where vmgen keeps things

Everything is in `~/.vms`, or in `$VMGEN_HOME` if you set it.

| Path | What it is |
| --- | --- |
| `envs/NAME/` | One machine: its settings, disk and logs |
| `envs/.bases/`, `envs/.images/`, `envs/.kernel/` | The base disk, the Debian image and the kernel |
| `envs/.ssh/` | vmgen's own ssh key |
| `.tools/` | Shared tools |
| `.cache/` | Shared downloads |
| `presets/`, `services/` | [Your own presets and services](/vmgen/reference/presets/#make-your-own) |

`VMGEN_PLAIN=1` turns the full-screen dashboard and the searches off.
