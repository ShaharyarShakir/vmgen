---
title: Isolation and its limits
description: What a program in a vmgen machine can and cannot reach on your computer, and what isolation does not cover.
---

Each project runs in a virtual machine with its own Linux kernel. A program inside has no access to your computer except
through the doors on this page.

There are two kinds of machine. A normal one, from `vmgen up` or `vmgen new`, is for your own projects. A *try machine*, from
[`vmgen try`](/vmgen/guides/untrusted-code/), is for code you do not trust.

## What each kind can reach

| | Normal machine | Try machine |
| --- | --- | --- |
| The project folder | Read and write | A copy on its own disk |
| Your other files | No | No |
| ssh keys | No. With `--git`, it can use your agent while you are connected | No |
| The internet | Yes | Package registries, Debian and GitHub, and sites you allow |
| Your computer's localhost | Only ports you allow | No |
| Your computer's other addresses (LAN, Docker, VPN) | No | No |
| Other computers on your local network | **Yes** | No |
| Shared tools | Read only | Read only |
| Shared downloads | Read only; its own go to a private layer | None |
| Your desktop, GPU, microphone | Only with `gui`, `gpu`, `mic` | No |

From your side, a machine's ssh and servers are opened on `127.0.0.1` only, so nobody else on your network can reach them. A machine
on [your own server](/vmgen/guides/your-own-server/) is reached through your ssh login to that server, and only after `vmgen connect`
gave it your laptop's public key.

## Doors you can open

| What you type | What it lets programs inside do |
| --- | --- |
| `vmgen allow NAME PORT` | Use that server on your computer |
| `--git` | Sign in with your ssh keys while you are connected |
| `--repo` | Change or delete the whole repository's branches and history |
| `--with gui` | Use your clipboard, and on some desktops read the screen |
| `--with gpu` | Talk to your graphics driver |
| `--with mic` | Record from your microphone |

`vmgen info NAME` shows what a machine has. Closing an allowed port works within about two seconds, but a connection that is already open stays
until it closes or the machine stops.

## What isolation does not cover

**The project folder is shared.** A program in a normal machine can change any file in it, including scripts, Git hooks and editor settings that
you later run on your computer. If you would not trust the code there, use `vmgen try`.

**Data can leave.** A normal machine has the internet, so a program can send away anything it can read: your project's files, and secrets in
them.

**Servers inside are strangers to your browser.** A page from a machine is on your `localhost`, like any page you open there.

**A flaw in the virtual machine itself.** vmgen relies on the Linux kernel, KVM, QEMU, virtiofsd and passt. A bug in one of them could let code
out. Keep your system up to date.

## What your system must allow

Some protection uses Linux *user namespaces*. Where they are off, vmgen still works, but:

- servers on your computer that listen on all addresses can be reached through its LAN, Docker or VPN address;
- the shared downloads can be changed by a machine;
- the programs that serve your folders are not confined to them.

`vmgen start` and `vmgen doctor` say so when this is the case. Ubuntu needs [a setting](/vmgen/install/) for this.

An address your computer gets while a machine is running, for example from a VPN you turn on, is blocked only from the machine's next start.

## How it is built

- **Virtual machine:** QEMU's `microvm` with KVM, running Debian 13.
- **Network:** passt, running as you, without root. It sits in a network namespace of its own with a firewall rule that refuses this computer's addresses.
- **Folders:** virtiofsd, one process for each shared folder, each confined to that folder.
- **Shared downloads:** an overlay for each machine, so that a hostile project cannot change a package another one uses.
- **Try machines:** no network except a proxy that vmgen runs, which connects only to the allowed sites and never to private addresses.

`vmgen doctor` tests the localhost, address and shared-cache rules on your own computer with a real machine.
