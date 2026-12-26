---
title: Use Git inside a machine
description: Push to GitHub from a machine without copying your ssh key, and work in several Git worktrees at once.
---

Git is in every machine, and `git status` and `git diff` work in a repository right away. To commit with your name and push with your ssh
key, turn on `--git`. A Git worktree needs `--repo`.

## Commit, push and pull as you

```sh
vmgen set web --git
```

Or `--git` with `vmgen new` and `vmgen up`. The machine then has:

- your Git name, email and defaults from your global settings;
- your ssh agent, while you are connected through `vmgen shell`, `vmgen run`, VS Code or Zed.

Your private key stays on your computer. The agent needs to hold it, so run `ssh-add` once after you log in, or put `AddKeysToAgent yes` in
`~/.ssh/config`.

:::caution
While you are connected, any program in the machine can use the agent to sign in as you. Give `--git` only to projects you trust.
:::

A new machine does not know GitHub yet. The first `git push` in `vmgen shell` asks you to confirm GitHub's fingerprint; compare it with
[the ones GitHub publishes](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints).
Through `vmgen run` there may be nobody to ask, and it stops with `Host key verification failed`: push once from `vmgen shell` first.

`vmgen set web --without git` takes it back. HTTPS passwords and tokens, commit signing and your global gitignore are not passed in.
`--git` is your choice, so it is never written to `vmgen.yaml`.

## Git worktrees

A [Git worktree](https://git-scm.com/docs/git-worktree) lets you have two branches checked out in two folders. Each can have its own
machine, with its own server and database.

The history of a worktree is in the main repository, outside its folder. The machine cannot see that, so Git does not work inside until you share
it with `--repo`:

```sh
git worktree add ../web-fix -b fix
vmgen clone web ../web-fix --repo
```

`vmgen clone` copies the machine you already have, with its packages and database, for the new folder. To start fresh instead, use
`vmgen up ../web-fix --repo`.

Both run side by side. When they want the same port, the second one gets the next free one on your computer:

```text
NAME     STATE    WITH           PORTS      FOLDER
web      running  node,zig@0.13  5432       /home/you/web
web-fix  running  node,zig@0.13  5432>5433  /home/you/web-fix
```

Commit, switch, merge, rebase, stash, fetch, push and tag all work inside. Do these on your computer instead: `git gc`, `git config`, `git
worktree add`, and deleting an old branch.

:::caution
With `--repo`, programs in the machine can damage or delete the branches and history of the whole repository. Keep it pushed. Its hooks, its
settings and your other worktrees can only be read.
:::

`vmgen set web-fix --without repo` takes it back.
