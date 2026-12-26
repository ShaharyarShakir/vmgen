---
title: The dashboard
description: See and change all your machines on one screen in the terminal, from the system tray, or with TAB in your shell.
---

Run `vmgen` with nothing after it:

```sh
vmgen
```

Your machines are on the left. The selected one has the tabs Info, Tools, Services, Ports and Log on the right. "This computer" shows the load and the disk space
vmgen uses.

| Key | What it does |
| --- | --- |
| <kbd>Enter</kbd> | Open a shell |
| <kbd>s</kbd> | Start or stop |
| <kbd>a</kbd> or <kbd>/</kbd> | Search for something to add |
| <kbd>x</kbd> | Remove the ticked item |
| <kbd>o</kbd> / <kbd>z</kbd> | Open in VS Code / Zed |
| <kbd>p</kbd> | Take a snapshot |
| <kbd>u</kbd> | Update a machine whose `vmgen.yaml` changed |
| <kbd>d</kbd> | Delete the machine |
| <kbd>?</kbd> | Show all keys |

## Add something

Press <kbd>a</kbd> and type. The search covers presets, services, tools and Debian packages together. <kbd>Space</kbd> ticks an item,
<kbd>Enter</kbd> shows what will happen, and <kbd>Enter</kbd> again does it.

## In the system tray

```sh
vmgen tray --install
```

This puts an icon in your bar, now and at every login. Click it for the dashboard in a small window; right-click it for a menu to start,
stop and open machines. It also tells you when a machine stops or pauses. `vmgen tray --remove` takes it away.

On Hyprland the window floats by itself. On another tiling desktop, add a rule for the window class `vmgen`.

## Without the dashboard

Leave out what you do not remember, and vmgen lets you search: `vmgen new` looks for a project folder, and `vmgen code` asks which machine.
Where a command wants a machine's name, `.` means the one for the folder you are in.

To complete commands, names and options with <kbd>Tab</kbd>:

```sh
# bash: in ~/.bashrc
source <(vmgen completion bash)

# zsh: in ~/.zshrc, after compinit
source <(vmgen completion zsh)

# fish: run once
vmgen completion fish > ~/.config/fish/completions/vmgen.fish
```

The Nix package brings the completions with it.
