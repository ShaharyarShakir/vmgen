---
title: Add languages and tools
description: Add Node, Rust, Python or any other tool to a machine, choose versions, upgrade them, and free disk space.
---

A new machine has a C compiler, `make` and git. Everything else is there only when you ask for it.

## Add something

```sh
vmgen set web --with rust            # a preset: Rust with cargo
vmgen set web --with zig@0.13        # a tool at a version
vmgen set web --apt libpq-dev,jq     # Debian packages
```

It works at once; a running machine keeps running. With a `vmgen.yaml` in the project, write it there instead and run
`vmgen apply`, so that everyone gets it:

```yaml title="vmgen.yaml"
with: [node@22, zig@0.13]
apt: [libpq-dev, jq]
```

:::caution
`vmgen apply` makes the machine what the file says. Something you added only with `vmgen set` goes away at the next `apply`. To keep
it, write the file from the machine: `vmgen save web --force`.
:::

There are three places a name can come from:

- **[Presets](/vmgen/reference/presets/)** are vmgen's own: a language with what belongs to it.
- **[mise](https://mise.jdx.dev/) tools**, thousands of them, each with a version: `terraform`, `deno@2`, `github:owner/repo`.
- **Debian packages**, from Debian 13.

Not sure of the name? `vmgen search postgres` looks through all of them.

## Versions

`node@22` means the newest Node 22 on the day you add it. After that the version does not move by itself: `vmgen.lock` holds the exact one.
To take newer ones:

```sh
vmgen upgrade web
```

This stays within what you asked for, so `node@22` never becomes 24. It upgrades the services too. Commit the changed `vmgen.lock`.

Debian packages are not locked. They come from Debian 13 as it is that day, which only gets fixes.

`vmgen up` reads versions from `.nvmrc`, `.python-version`, `.tool-versions`, `mise.toml` and `package.json`'s `engines`.

## Take something out

```sh
vmgen set web --without zig
```

## Where tools live

Each tool version is downloaded once to your computer, and every machine reads it from there. A second project with Node 22 downloads
nothing. Machines cannot change that shared copy.

What you install yourself inside a machine, with `cargo install` or `pnpm add -g`, stays in that machine.

## Free disk space

```sh
vmgen cache          # what downloads take
vmgen tools prune    # delete tool versions no machine uses
vmgen cache prune    # delete downloaded packages; stop all machines first
```

Both `prune` commands show what they will delete and ask first. The base disk that all machines share is about 2 GB.
