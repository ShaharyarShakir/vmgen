---
title: Machines on your own server
description: Keep the machines and the project folders on a Linux server on your tailnet, and use them from your laptop.
---

A second computer, such as a Linux server on your [tailnet](https://tailscale.com), can do the work: the machine and the project
folder are both there. Your laptop only needs vmgen and ssh. vmgen opens no port of its own for this; it runs your system's `ssh`.
No files are copied or synced.

## Set up the server, once

1. [Install vmgen](/vmgen/install/) there and run `vmgen doctor`.
2. Check from the laptop that `ssh HOST vmgen --version` works. `HOST` is a tailnet name, `user@name` or an alias from
   `~/.ssh/config`. vmgen is found on the `PATH` of ssh commands or in `~/.local/bin`.
3. On most Linux servers, let your programs keep running after you log out: `loginctl enable-linger`, run on the server.

## Run vmgen there

Put `--on HOST` in front of any command. It runs on the server, with a terminal when you have one, and ends with the same exit code.

```sh
vmgen --on box new code/app --with node
vmgen --on box ls
vmgen --on box shell app
vmgen --on box run app -- npm test
```

Folders are the server's. A path that does not start with `/` or `~` is read from your home folder there. Quote `'~/code/app'`, or your
laptop's shell puts its own home folder in.

## ssh and editors

```sh
vmgen connect box app
ssh app.box.vmgen
```

`connect` does this once for one machine:

- gives that machine your laptop's vmgen **public** key (the private key stays on the laptop, and the server's stays there);
- takes the machine's host key from the server, so ssh checks it strictly;
- adds `Host app.box.vmgen` to `~/.ssh/vmgen.config`, and prints the `code` and `zed` commands for it.

Connecting starts a stopped machine. With `HOST` written as `user@name`, the ssh name is `app.name.vmgen`.

If the machine is removed and made again, run `connect` again. To take the access away: `vmgen connect --remove box app`. A connection
that is already open stays until it closes. A clone of the machine does not get the key.

## Git

To push from a machine on the server with the keys on your laptop, make it with `--git` and connect with `--agent`:

```sh
vmgen connect --agent box app
```

Programs inside can use your ssh agent while you are connected. It is off unless you ask on the laptop.

## Ports

A server inside is not opened on your laptop by itself. Forward it with ssh, while you need it:

```sh
ssh -N -L 127.0.0.1:3000:localhost:3000 app.box.vmgen
```

VS Code and Zed have their own port forwarding, which works through the same connection.

## Not there

- The dashboard, `vmgen ls` and TAB completion on the laptop show only the laptop's own machines.
- Windows (`--with gui`), GPU and microphone are the server's, not your laptop's.
- The server's login shell must be bash, zsh or another POSIX shell (fish is not tried).
- IPv6 addresses cannot be written as `HOST`; use a name.
