---
title: Show windows, use the GPU
description: Open desktop programs from a machine on your own screen, draw with your GPU, and record from your microphone.
---

These are for building desktop and voice apps. Each opens a door from the machine to your computer, so give them only to projects you
trust. When a project's `vmgen.yaml` asks for one, vmgen asks you first.

## Windows

```sh
vmgen set app --with gui
```

A Wayland program you start in the machine then opens its window on your desktop, with the machine's name in the title.

- You need a Wayland desktop. Programs that only speak X11 do not show.
- You need waypipe 0.9 on your computer. Version 0.11 breaks Vulkan programs. With Nix, vmgen builds a version that works.
- Drawing is done by the CPU. That is enough for most apps; for more, see below.

**What it opens:** a program in the machine can use your clipboard, and on some desktops it can do more, such as read the screen.

For a framework there are presets that also bring the libraries to build against: `tauri` and `gpui`.

```sh
vmgen new . --with tauri -m 4096 -c 4
```

## GPU

```sh
vmgen set app --with gpu --restart
```

Vulkan programs now draw on your GPU. This includes `gui`.

- Heavy drawing gets several times faster and uses much less CPU. A simple window gets no faster, because each frame is copied back.
- OpenGL stays on the CPU.
- The machine starts about 2 seconds slower.
- It has been tried on Intel graphics only.

**What it opens:** programs in the machine talk to your computer's graphics driver, so the machine is less isolated.

## Microphone

```sh
vmgen set app --with mic
```

Programs in the machine can record from your microphone. Your computer captures only while something inside is recording. Sound goes one
way: nothing the machine plays is heard.

- You need PipeWire and its `pw-record` program.
- `VMGEN_MIC=NODE` chooses a source other than the default one.
- The `speech` preset adds what speech engines such as Whisper need to build.

**What it opens:** any program in the machine can record while it runs.

## Take it back

```sh
vmgen set app --without mic
vmgen set app --without gpu --restart
```

## Not tried yet

These have run in tests on hidden desktops, not in daily use: keyboard, mouse, clipboard and resizing on a real desktop, a real microphone, Qt, GTK and
Electron apps, and AMD or NVIDIA graphics. If you try one,
[tell us how it went](https://github.com/ShaharyarShakir/vmgen/issues).
