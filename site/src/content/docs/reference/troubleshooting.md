---
title: When something goes wrong
description: Fix the most common problems with vmgen machines, and find the logs.
---

Problems with installing are on the [install page](/vmgen/install/#when-it-does-not-work).

## Start here

```sh
vmgen doctor          # is it vmgen, or this machine?
vmgen log web         # the machine's boot messages
vmgen log web start   # what your start commands printed
```

`vmgen doctor` checks a fresh throwaway machine. If it passes, the problem is in your machine or project. If it fails, it says which check failed
and keeps the logs in `~/.vms/envs/.doctor-logs/`.

## Nix could not give vmgen its programs

On NixOS vmgen gets QEMU and a few other programs from Nix, and protects them from Nix's cleanup. If it says that the database lists files
that are gone from the disk, repair the database. This deletes no packages:

```sh
sudo nix-store --verify
```

Otherwise check the internet connection and the free disk space, then try again.

## My server does not open on localhost

1. Look at the PORTS column of `vmgen ls`. `3000>3001` means port 3000 was taken on your computer, so use 3001.
2. Nothing listed? Then the server is not listening. Read its output, or `vmgen log web start`.
3. Ports below 1024 and above 32767 do not open by themselves. Use another port, or [`ports`](/vmgen/reference/vmgen-yaml/#network) for a high one.

## The machine cannot reach a server on my computer

That is on purpose. [Allow the port](/vmgen/guides/databases/#use-a-database-that-runs-on-your-computer): `vmgen allow web 5432`.

## The machine is paused

QEMU pauses a machine when it cannot write to your disk, most often because the disk is full. `vmgen ls` says why. Free at least 1 GB, then
run `vmgen start web`. It carries on where it was. To see what vmgen uses, see [Free disk space](/vmgen/guides/tools/#free-disk-space).

## The machine keeps turning itself off

It stops after 30 minutes without a login or a connection. A background job or a service does not count. Use `vmgen set web --idle 0` to
turn that off.

## A build is killed or very slow

The machine has 2 GB of memory and 2 processors unless you say otherwise:

```sh
vmgen set web -m 4096 -c 4 --restart
```

## Hot reload does not notice my edits

See the [limits of file watching](/vmgen/guides/editors/#edit-on-your-computer-run-inside). Most often it helps to restart the watcher after
adding a new folder.

## Something I added is gone

When `vmgen.yaml` changes, `vmgen apply` and `vmgen up` make the machine exactly what it says. Add it to that file, or run `vmgen save web --force` after `vmgen set`.

## git push says permission denied

The machine needs [`--git`](/vmgen/guides/git/#commit-push-and-pull-as-you), and your ssh agent needs your key. Run `ssh-add -l` on your computer: if it
lists nothing, run `ssh-add`, then open a new `vmgen shell`.

## Git does not work in a worktree

The machine needs [`--repo`](/vmgen/guides/git/#git-worktrees).

## Start over

One machine, keeping the project folder:

```sh
vmgen rm web
vmgen up
```

This deletes its databases and everything installed inside. To remove all machines and everything vmgen downloaded, use `vmgen reset`.

## Report a problem

[Open an issue](https://github.com/ShaharyarShakir/vmgen/issues) with the output of `vmgen --version` and `vmgen doctor`. Read logs before you
post them: they can contain names of your folders and projects.
