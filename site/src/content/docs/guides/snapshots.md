---
title: Snapshots and clones
description: Save a machine before a risky change and go back to it, or copy a whole machine for another folder.
---

## Save it before a risky change

```sh
vmgen snap web before-upgrade
```

This takes a moment and works while the machine runs. If the change goes wrong:

```sh
vmgen restore web before-upgrade
```

The machine stops, goes back to how it was, and starts again.

:::caution[Your project folder is not in a snapshot]
A snapshot holds the machine's disk: installed packages, database contents, and the home folder inside. Your code is on your computer, so
use Git for it. What you changed with `vmgen set`, such as memory or ports, is not in it either.
:::

See what you have, and delete what you no longer need:

```sh
vmgen snaps web
vmgen snap-rm web before-upgrade
```

A snapshot without a name gets the date and time.

## Copy a whole machine

```sh
vmgen clone web ../web-fix
```

The new machine is for the folder `../web-fix` and has everything the first one had: packages, database contents, settings. The first one can keep
running. This suits a second [Git worktree](/vmgen/guides/git/#git-worktrees), where you want the same database without
filling it again.

It takes a few seconds for a small machine. A larger one takes longer: about 40 seconds for 2.2 GB on ext4. On btrfs and XFS the two can share
the space until one changes.

These are not copied: snapshots, fixed ports (`-p`), ports you allowed, and Git access. `vmgen clone` tells you which of them it left out.
