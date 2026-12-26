---
title: Use your editor
description: Open a project in VS Code, Zed or any editor that speaks ssh, with language servers running inside the machine.
---

Your files are in a normal folder on your computer, so any editor can open them. Open the project *through the machine* when
you want the language server, the terminal and the debugger to use the machine's tools.

## VS Code

```sh
vmgen code web
```

This opens the project folder in VS Code over ssh, and starts the machine if it is stopped. You need the
[Remote - SSH](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-ssh) extension. The first time, VS Code
installs its server inside, which takes a moment.

To give everyone on the project the same extensions:

```yaml title="vmgen.yaml"
extensions: [dbaeumer.vscode-eslint]
```

## Zed

```sh
vmgen zed web
```

vmgen fetches the Zed server that matches your version of Zed, checks it, and puts it in the machine.

## Part of a project

Add a path, or use `.` for the folder you are in:

```sh
vmgen code web packages/api
vmgen code .
```

`vmgen up --code` and `vmgen up --zed` start a project and open the editor in one step.

## Other editors, and plain ssh

Every machine has an ssh name, `NAME.vmgen`. Turn the names on once:

```sh
vmgen ssh-config --install
ssh web.vmgen
```

The first line adds an `Include` to your `~/.ssh/config`; `--remove` takes it out. `vmgen code` and `vmgen zed` do this for you. Use
`web.vmgen` as the host in any editor with ssh support. Connecting starts a stopped machine.

For a machine on another computer of yours, see [Machines on your own server](/vmgen/guides/your-own-server/).

## Edit on your computer, run inside

You can also keep your editor as it is and only run the server inside. Edits you make here wake up file watchers in the machine, so
hot reload works with Vite, nodemon, `tsc -w` and `cargo watch`.

Some limits:

- `.git`, `node_modules`, `target`, virtual environments and framework caches are not watched.
- Only the first 8192 folders are watched. `vmgen start` says when that limit is reached.
- When you make a **new folder** here, restart `cargo watch`, `bacon` or TypeScript 7's `tsc -w` so that they see it. Vite and nodemon notice
  it themselves.
- TypeScript 7's `tsc -w` does not notice a file you delete here.

## See your server

When a program in the machine listens on a port, open the same port on your computer: `http://localhost:5173`. You do not need to
listen on `0.0.0.0`.

If that port is taken here, vmgen uses the next free one, and `vmgen ls` shows it as `3000>3001`. Ports below 1024 and from 32768 up are
not opened. For one of those above 32767, use `ports: [40000]` in `vmgen.yaml` or `-p 40000`; the server must then listen on
`0.0.0.0`.
