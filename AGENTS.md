# vmgen: notes for coding agents

vmgen makes development environments: each is a small Debian 13 VM (QEMU microvm) for one project folder.
That is all it does since 2026-12-11. The old features (quickemu VMs, spaces, hubs, web UI, labs, k8s, agents)
are at the git tag `archive/full-vmgen`; do not bring them back unless the owner asks. Read README.md first.

## Verify
- `nix develop --command sh -c 'go vet ./... && go test ./... && gofmt -l cmd internal'`
- On the real host: `vmgen doctor` (makes, checks and removes a throwaway environment, with timings).
- Nix: `nix flake check --no-build` and `nix build .#vmgen` (dependencies are vendored, vendorHash = null)

## About the owner
- Host: NixOS 26.05, user shaharyar, 8 GB RAM, i5-10310U. VM home is ~/.vms.
- Very busy, tired of fixing things: it must work smoothly. Keep plans and answers short. Research and measure
  before proposing; give a short plan before big changes. "do what seem fit" means: go ahead with best judgment.
- Wants a full-screen TUI (like btop) as the main interface; every action also has a command.
- Uses VS Code and Zed over ssh. Also writes crux (Rust C/C++ package manager), does kernel and embedded work.

## Standing decisions
- Go stdlib plus vendored Bubble Tea/lipgloss and go.yaml.in/yaml/v3 (the owner chose YAML). Linux only. Anything reachable is on 127.0.0.1 only.
- VM images, not containers. Debian 13 official cloud image as the base; QEMU microvm, cloud-hypervisor kernel
  (`--with gpu` machines boot the Debian kernel on their own disk: it has graphics support).
- Tools come from one shared mise store on the host (read-only inside); downloads go to one shared cache.
- Nothing goes into an environment unless asked for (`--with`, `--apt`).
- Host scripts use `#!/usr/bin/env bash` (NixOS has no /bin/bash).
- Keep our own implementations where possible.

## Rules
- Every user value that reaches a shell goes through `internal/sh.Quote` or strict validation
  (envs.Options.check, envs.projectFolder, specRE/pkgRE, sh.EnvUser).
- Add tests with fakes. Name what a test does not prove. Run `vmgen doctor` after changing anything in
  internal/envs, and say plainly what only ran against fakes.
- Keep README, help text and the site (`site/src/content/docs`) in step with the code. Output shown there is copied from real runs.
  Its Commands and Presets pages are generated: `go test ./internal/cli -run TestSitePages -update`. A new command goes into `commandGroups`.
- Commit small. Trailer: `Co-Authored-By: Claude <noreply@anthropic.com>` (or the model's own name).
- Finish each task with: what changed, what is verified, what is not.
- One WorkTrunk worktree per piece of work: `wt switch --create NAME --no-cd`, named after the work. Only the
  owner merges.
- After every addition or fix, push the branch and open a pull request without asking. Never merge it.

## Code
- `internal/envs`: env.go (state, validation), base.go (image, kernel, base build over the serial console),
  guest.go (scripts and units inside the machine; changing them changes the base key and rebuilds the base),
  tools.go (mise install and `mise env --json`, rewritten to /opt/vmgen-tools), vm.go (create, start, stop,
  ssh, proxy, ssh-config), sets.go (presets and services, files in presets/ and services/), services.go, forward.go (the per-machine helper: ports and windows), waypipe.go, mic.go,
  seal.go (passt, the folder servers' sandbox, cargo and pnpm homes, allowed ports).
- `internal/cli`: commands (`cmd_env.go`, `cmd_doctor.go`, `cmd_tools.go`, help in `cmd_help.go`).
- Locks: internal/envs/lock.go. Exported functions that change a machine take its lock; inside the package, a caller
  that holds it uses `start` and `stop` (calling `Start` there waits forever).
- Project file: internal/envs/project.go (vmgen.yaml, vmgen.lock; untrusted input: never follow links, and anything
  that reaches out of the machine goes into Project.Asks), pins.go (exact tool versions, checksums), apply.go (apply,
  upgrade, save, setup and start commands, extensions), internal/cli/cmd_project.go.
- `vmgen up`: internal/detect (reads a project, only through os.Root; runs nothing), internal/cli/cmd_up.go.
- Snapshots: internal/envs/snap.go, internal/cli/cmd_snap.go. Paused-machine resume: qmp.go.
- Git worktrees (`--repo`): internal/envs/repo.go (the main .git shared, mostly read-only; its path is kept in env.json and never
  read again from the project, which the machine can write).
- `vmgen cp`: internal/envs/cp.go (tar over ssh; what a machine sends is hostile, only takeCopy unpacks it). `vmgen clone`:
  clone.go (new ssh key and machine id in a one-off boot). `info`, `stats`, `ls --json`: info.go, cli/cmd_info.go (the
  JSON names are fixed: the site, reference/scripts). Edits here waking watchers inside: edits.go, edits_guest.go (Perl).
- TAB completion: internal/cli/cmd_completion.go (`specs`); a command that is not there gets it from its help line.
- Machines on your own server: internal/envs/remote.go (ssh destinations, keys, the laptop's ssh blocks; what the server says is
  untrusted), internal/cli/cmd_remote.go (`--on`, `connect`, `_connect`).
- `internal/folders`: the project folders and subfolders that are picked from (cli/pick.go, dash/chooser.go).
- `internal/dash`: the dashboard (machines on the left, tabs on the right: tabs.go; one search: picker.go);
  it runs the vmgen binary for actions. `internal/catalog`: what can be added, and the search.
- `internal/toolchain`: the shared mise store and cache folders. `internal/nixenv`: host programs on NixOS.

## Verified on the real host (2026-12-11, `vmgen doctor` and by hand)
- Base build 1.5-2 min; `new` 2.3-3.6 s with tools already in the store; start 2.3 s; stop 2.5-3.6 s (power button
  through QMP); ssh command 0.3 s; interactive shell; `run` passes exit codes.
- Sets: node; rust (`cargo new` + build); python (prebuilt, ssl ok) with uv; ethereum (`forge test`, anvil reached
  from the host); solana (`anchor build` made the .so, `solana-test-validator` answered). First download of a set
  takes 1-6 min; Solana's platform-tools are shared through the cache after that.
- `vmgen set`: tools and packages added to a running machine, memory with --restart, rollback on a failed install.
- Port forward on 127.0.0.1, files owned by the host user, idle stop, ssh (`NAME.vmgen`) waking a stopped machine.
- VS Code Remote connected through `vmgen code` and installed its server inside.
- Memory: four idle 2 GiB environments use about 310 MiB each; 1.5 GiB used in one came back within 15 s.
- Dashboard in a terminal emulator (pyte over a pty): pages, buttons, console log. `nix build .#vmgen` and
  `nix flake check` pass.

## Verified 2026-12-12
- `new` 2.2-2.4 s, start 2.2 s (guest boot 3.1 s -> 1.5 s: masked binfmt, EFI mount, RSA keys and other units).
  About 0.4 s is QEMU plus firmware; an uncompressed kernel (PVH) gave no gain.
- `vmgen new .` (name from the folder) and the refusal of a second environment for the same folder.
- Zed (nixpkgs `zeditor` 1.3.6) through `vmgen zed`: server fetched, checked, linked; Zed connected and its
  server loaded language servers inside.
- Load: three 2 GiB environments ran `cargo build --release` (tokio, serde, regex, clap) at once with the shared
  cargo cache: all passed (50-80 s), host available memory stayed above 2.3 GiB, swap grew 200 MiB, no pause.
  Each kept about 850-900 MiB RSS after the build (since then given back when the machine goes quiet, below).
- The freeze of 2026-12-11 (two machines at once) was a full host disk: systemd-coredump wrote a 28.9 GB core
  of a crashed VS Code at 22:52-22:56 ("No space left on device"), QEMU paused both machines on the write
  error, and the dump was then discarded, so the disk looked fine afterwards. `start` now resumes such machines.
- Git root: `vmgen new .` in a repo subfolder made the environment for the repo; a second `new` from another
  subfolder was refused; shell/run from a subfolder start there, from outside the repo at its top; interactive
  `ssh NAME.vmgen` lands in the project folder.
- Snapshots on a running machine: snap, snaps, restore (stops and starts it), snap-rm, bad names refused.
- Memory give-back after a cargo build: 933 -> 290 MiB RSS about 2 min after the build, reporting order back
  to 9. Order 4 all the time cost about 8% build time (49 s vs 53 s), so it is used only for the give-back.
- Full disk, for real (throwaway VMGEN_HOME on a tmpfs in `unshare --user --mount`, shrunk under a 200 MiB write
  inside): QEMU paused with io-error, `ls` said why, `start` and `run` refused while under 1 GiB was free, `start`
  resumed once there was space, the write finished with a matching checksum and dmesg showed no disk errors.

## Other Linux distributions, verified 2026-12-12 (podman containers with /dev/kvm, `vmgen doctor`)
- All checks passed with the distribution's own packages on Debian 13, Fedora and Arch, and with the Nix package
  on Ubuntu 24.04 (its own virtiofsd 1.10 has no --readonly, and vmgen says so).
- A container shares this host's kernel: no real distro kernel, SELinux, AppArmor, kvm group or login session.

## Verified 2026-12-13 (ports and windows; windows on hidden compositors, not the owner's desktop)
- A localhost-only server inside was reachable here 1.7 s later (`vmgen doctor` checks this).
- `--with gui` on headless weston: vkcube (Vulkan) and es2gears (OpenGL) drew; on headless cage a GPUI 0.2.2
  app drew (145 MB, 9% CPU). GPUI panics on a compositor with no seat (weston headless); that is GPUI's.
- A killed helper came back at the next `run`. Idle stop with `--idle 1`: stayed on with a window open or a
  connected port; stopped 60-100 s after the last one closed, also with a port still listening.
- waypipe 0.11 here with Debian's 0.9.2 inside broke every Vulkan program; 0.9.2 built by nix-build works.
- Hyprland accepted waypipe's security context (the client stayed up); what it then restricts is not checked.

## Verified 2026-12-14 (microphone, with a generated tone on a virtual source, never a real microphone)
- `--with mic`: `arecord` inside got a 440 Hz tone intact; `pw-record` ran only while it recorded; also after two
  restarts. The Debian package's own sound server starts first after a restart, so ours has its own folder.
- Not tried: a real microphone, a Tauri or cpal app, a browser, sound output (there is none).

## Verified 2026-12-14 (presets and services)
- `--service postgres,redis`: reached from the host, data and containers back after stop/start, `--without
  redis` kept the postgres data. Needs `dbus-user-session` inside, or containers live in the ssh login.
- `--with tauri,speech`: a starter Tauri app built (4.5 min, 4 CPUs) and drew on headless cage (190 MB, 3% CPU).
  The mic's sound server must not see the session bus, or it gives up beside the Debian package's own.
- Not tried: mariadb, mongodb, user preset files on the host (tests only), a gpui build from the preset.

## Verified 2026-12-14 (dashboard redesign, driven through a virtual terminal with pyte)
- Made a machine with redis, added jq and postgres, removed redis, looked at the tabs, deleted it, all from
  the dashboard. The search and ticks were empty when opened again. Not tried: mouse in a real terminal (tests
  only), terminals with other colours or sizes on screen.

## Verified 2026-12-14 (GPU, `--with gpu`, on hidden compositors, Intel UHD)
- Vulkan inside runs on the host GPU (Venus); vkcube and a GPUI 0.2.2 app drew windows on the host side.
- vkmark offscreen: 4-13x the CPU. In a 1280x720 window (frames are copied back): shading about equal,
  desktop 1.6-1.7x, effect2d 4-5x, with about a third of the guest CPU time. vkcube is no faster.
- Boot 4.4 s (2.3 s without), idle memory about 35 MiB more. `--without gpu` and back with `--restart`.
  `vmgen doctor` and `doctor --presets gpu` pass. OpenGL stays on the CPU and still draws.
- GPUI 0.2.2 from crates.io no longer builds: its `xattr` 0.2.3 lacks `ENOATTR` in current libc.
- Not tried: the owner's desktop, keyboard and mouse, snapshots of a GPU machine, a kernel upgrade inside,
  GPU memory under load, AMD or NVIDIA, other distributions (they need `libvulkan.so` findable by QEMU).

## Verified 2026-12-24 (KVM inside without joining a group)
- A udev rule in the base opens /dev/kvm to the machine's one user. `qemu-system-x86_64 -accel kvm -cpu host` booted a boot sector
  inside, also after a restart, as a user in no extra group. Whole `vmgen doctor` passed with the rebuilt base (66 s).
- Machines on an older base keep the closed one. Not tried: AMD, a Linux kernel booted with KVM inside, a computer without nested
  virtualization (doctor then says "not here").

## Git in a machine (2026-12-16)
- `--git`: `vmgen doctor` checked your git email inside, the agent in your session and none for vmgen's own
  commands; the short prompt was seen in `vmgen shell`. Not tried: a real push to GitHub (the agent held no key),
  VS Code and Zed with the forwarded agent.

## Verified 2026-12-22 (one lock per machine)
- Three `vmgen run` at once on a stopped machine: before, 9 of 9 failed and the machine stayed unreachable, also after
  `stop`; now 15 of 15 passed. A machine wedged by the old version was reached by the next `run` (3 of 3).
- `start` killed after 0.05, 0.4 and 1.2 s, and a wrong pid file: the next `run` reached it, one QEMU, four virtiofsd.
- Three `vmgen new` at once for one folder: one made it, two were refused. Not tried: two base builds at once.

## Verified 2026-12-22 (sealed machines: passt, sandboxed virtiofsd, own cargo and pnpm homes, `vmgen allow`)
- `vmgen doctor` checks it: localhost here closed, an allowed port open in 0.5 s and closed again, no shared folder in
  PATH. A machine made by the version before was sealed at its next start. Start 2.1-2.2 s (before: 2.2-2.4 s).
- Closed since: servers here that listen on all addresses answered on the LAN, Docker and Tailscale addresses (2026-12-23);
  the shared download caches were writable by every machine (2026-12-24, below).
- By hand: `-p`, a cargo build with the shared registry, idle stop with an allowed connection held open, DNS server
  changed while running, QEMU killed during a start (nothing left behind). passt alone starts offline.
- Not tried: Ubuntu's AppArmor limit on user namespaces (fakes only), other distributions' passt and SELinux,
  a VPN going up or down, UDP, editors.

## Verified 2026-12-23 (this computer's own addresses closed: passt inside a pasta namespace, nft rule)
- Before: from inside a pasta namespace the host's Docker (172.17.0.1) and Tailscale addresses answered a server on
  0.0.0.0. Now `vmgen doctor` checks all 9 addresses of this host from inside a machine: none answers. Whole doctor passed
  (internet, DNS through Tailscale's 100.100.100.100, ssh, `-p`, allow, try machines, 3 starts at once).
- Rule order matters: established replies, name server, forwarded ports, then drop. Pasta's forwarded connection comes from
  and goes to the namespace's own address (this computer's), so without the first and third rules ssh hangs.
- Not tried: a LAN peer from inside (should work), a VPN going up after start, a name server that is itself a host
  address, other distributions' pasta/nft, systems without user namespaces (fallback to plain passt is tests only).

## Verified 2026-12-24 (tray window: a click opens the dashboard in a floating terminal)
- On the real desktop (Hyprland 0.55.4, Noctalia's tray, kitty): `Activate` over the session bus opened kitty with class `vmgen`
  running the dashboard, floating and centred (1119x781) by the rule the tray set with `hyprctl eval`; the next click closed it.
  `ItemIsMenu` is false now, so the bar's own right click shows the menu. The tray restarted as the systemd user service.
- `hyprctl keyword windowrule` is refused on 0.55 with a Lua config ("use eval"); the old and 0.53 texts are tried second and
  third and were not run against a real older Hyprland (tests with a fake only).
- Not tried: the window with the other terminals, a bar that
  sends Activate with ItemIsMenu false differently, Niri/Sway/KDE (they need their own rule for the class).

## Verified 2026-12-26 (real desktop: Hyprland 0.55.4, Noctalia; virtual keyboard and pointer, not physical)
- `up --code` (VS Code 1.119) and `up --zed` (Zed 1.3.6): real windows connected, a command in each terminal ran inside.
  `--with gui`: GTK3 and PyQt5 windows: typing, click, resize (hyprctl), clipboard both ways. `--with gpu`: the same, and vkcube on
  Venus. Dashboard `u` in kitty. `--git`: a real push to GitHub, after GitHub's host key was accepted inside.
- A real left and right click on the tray icon in Noctalia's bar. A tray started at login is older than the desktop: its menu's
  editors opened nothing (VS Code dumped core in $HOME) and the window was tiled. Now it asks the session (`systemctl --user
  show-environment`) at each click and sets the float rule before the first window. Checked with a service without the desktop's
  variables: dashboard, VS Code and Zed opened. The rule's timing is tests only: Hyprland still had the rule from before.
- `AddKeysToAgent yes` put vmgen's key into the owner's agent, and so into `--git` machines. `~/.ssh/vmgen.config` now says no, and its
  Include is moved above settings for every host: ssh keeps the first value, so a global `ForwardAgent yes` also won for try machines.
- Not tried: a real reboot with this, a physical keyboard or mouse, dragging, Electron or Tauri apps, a push from an editor.
- Open: `vmgen stop` with VS Code connected is undone at once, as VS Code reconnects and wakes the machine.

## Verified 2026-12-24 (shared cache read-only, a layer per machine)
- The cache share is served from an overlayfs mounted by the folder's server in a user namespace (`unshare --user
  --map-root-user --mount`, then a second `--map-user` namespace so files show as yours): lower = the shared `.cache`,
  upper = `envs/NAME/cache-layer`. No guest change, so old bases work. `vmgen doctor` checks that a file written to
  /var/cache/vmgen is in the layer and not in the shared folder; whole doctor passed. By hand on a real machine
  (crux): `cargo fetch` through the existing shared registry, a write landed only in the layer.
- Not tried: a first-time download of a big set (Solana tools) into a layer, disk use of many layers, a host-side change to the
  shared folder while a machine runs (overlayfs does not allow it officially), other distributions, systems without user namespaces (the
  note and the old behaviour: tests only), `snap`/`restore` with a layer.

## Verified 2026-12-24 (`vmgen up` trials, `vmgen reset`)
- `vmgen up -y --no-shell` on a Rust project (Cargo.toml: `with: [rust]`, ready 2.6 s with the tool already in the store) and
  a build with a crates.io dependency through the new cache layer (`cargo run`: 2.6 s, the crate landed in the machine's layer).
- On a compose project (postgres:16 + redis:7 + package.json): plan wrote node@22 + redis + postgres (the note says it runs
  PostgreSQL 17 with password dev, not 16: said in the file), npm install ran as setup, ready in 1 min 49 s with the images pulled;
  redis answered PONG and the postgres port was open from the host.
- `up --code` and `--zed` with stand-in editor scripts (the real ones were not opened on the desktop): `code --remote
  ssh-remote+NAME.vmgen FOLDER` and `ssh://NAME.vmgen/FOLDER` were what the editors got; Zed's server step needs `zeditor --version`.
- `vmgen reset` in a throwaway VMGEN_HOME with a real machine: the question defaults to no without a terminal, `-y` stopped and
  removed the machine and emptied the folder, `presets/` and the project folder stayed, `--keep-downloads` kept `.cache` and `.tools`
  (shown in the question only; the wipe itself was run without it). Never run against ~/.vms by me.
- Not tried: a real VS Code or Zed window from `up`, the dashboard's `u` key, a compose file with a build step or other images.

## Verified 2026-12-24 (what takes space; `vmgen tools prune`, `vmgen cache`)
- Measured on a fresh home: no tools, one base = 2.1 GB (base disk 1.7 GB, Debian image 0.4 GB). Tools only arrive with `--with`.
  In the base: C toolchain (gcc, g++, binutils, make) about 217 MB, libssl-dev 16 MB; unused leftovers of the cloud image about
  170 MB (kernel 109 MB, grub 17+19 MB, vim 45 MB). **Not changed, on purpose:** the base is the backing file of every machine, so
  it is stored once, while packages added per machine are stored per machine: moving the compiler out of the base would cost more
  with two or more machines. The Debian kernel in /boot is what `--with gpu` boots (gpu.go copies it), so it must stay.
- `vmgen tools prune` (versions no machine pins; a machine without pins keeps every version of its tools) and `vmgen cache`
  / `cache prune` (the shared cache and each machine's layer; refused while a machine runs). By hand on a real machine: node@22
  kept, an extra node@20 (152.7 MB) listed and deleted, the question defaults to no, `cache prune` refused with a machine
  running, deleted when stopped, the machine started and ran node afterwards.
- Not tried: prune with big caches (the ones I ran were nearly empty), prune of many layers, a machine that needs a deleted tool
  at its next start (tests of the store coming back exist from before), a running machine while `tools prune` runs.

## Verified 2026-12-24 (nine pieces of work side by side, PRs #36 to #45)
- CI (#37): `vmgen doctor` boots machines on GitHub's Ubuntu 26.04 runner with the Nix package, about 6 min. Ubuntu needs
  `kernel.apparmor_restrict_unprivileged_userns=0`; its own passt package is refused vmgen's socket by AppArmor.
  Not tried: release.yml (needs a tag). govulncheck can turn red with no change here.
- Idle stop (#44) was broken on main: the helper's connection comes from the LAN address since passt runs in a namespace, so it
  counted as a user. Now known by its port: `--idle 1` machines stopped after 58 and 61 s (one made by the version
  before), one with a command running stayed on. `vmgen doctor` checks the count, not the power-off.
- TAB (#36): pressed in real bash, zsh and fish, also from the Nix package. Not with a running machine.
- `vmgen cp` (#39): normal machine (300 MB checksum) and a try machine with a hostile `tar`. Tests only: full disk.
- `vmgen clone` (#40): running and stopped sources, redis data, GPU, cancel; 3.4 s nearly empty, 36-43 s for 2.2 GB on ext4.
  Not tried: btrfs/XFS sharing, databases other than redis.
- Services (#38): mysql, rabbitmq, nats, mailpit, meilisearch, rustfs answered from here; data back after stop/start (nats keeps
  none). Not tried: `upgrade` of them, all at once. MinIO is archived, hence rustfs.
- Hot reload (#43): 12 watchers noticed edits made here, median 28-30 ms; 2000 changed files in 0.72 s. `chmod` alone does not wake
  bacon or `tsc` 7, a zero-byte io_uring write does. Those and cargo-watch miss folders made here while they run.
- Presets (#45): kernel, embedded, deno, ruby, php, elixir, dotnet with `doctor --presets`; Linux 6.18.71 tinyconfig built and
  booted inside. Not tried: a real board, Rails, Phoenix, Laravel, ASP.NET.
- `info`, `stats` (#42) agreed with ps and du, and did not hold up the idle stop. Not on try, GPU or microphone machines.
- Several agents on this laptop: `vmgen doctor` has fixed machine names, so one at a time; other machines may run beside it.

## Verified 2026-12-24 (try machines: a name lookup fails at once)
- Before: QEMU's cut-off network dropped the questions, so one lookup outside the proxy took 36 s or more and doctor's check
  184 s. Now systemd-resolved is masked at each start and the name server is 127.0.0.1, where nothing listens: 3 ms.
- Whole doctor passed on main plus this: 96 s with the base built (before: over 280 s). `localhost`, apt, an allowed and a
  refused site work as before. A kept try machine, stopped and started again: 4 ms, and PyPI still answered.

## Verified 2026-12-22 (vmgen.yaml and vmgen.lock, on throwaway machines)
- Made from a file: node, jq, redis, env, setup once, a dev server at every start, both pinned in the lock. A second
  machine from an older lock got node 22.23.5 and pnpm 12.29.0 while the store had newer ones.
- `apply` (older version, service taken out, tool and allowed port added), `upgrade`, `save`; a changed checksum and a
  vmgen.yaml replaced by a link were refused; the question at a terminal; a tool deleted from the store came back.
- An extension went into a real VS Code server inside; VS Code itself was a stand-in script.
- Not tried: a second computer, mongodb and mariadb pins, a file with gui, gpu or mic on a real machine (tests only).

## Verified 2026-12-22 (`vmgen up`, and tools at boot)
- At a terminal: plan from package.json and a devcontainer.json, cancel (nothing written), make it, setup, dev server
  reached here, shell. Again: start and shell. A changed vmgen.yaml was applied. The plan alone on four real projects.
- The tool store and the cache were mounted about 0.5 s after ssh answered, so a command right after a start could miss its
  tools. vmgen-boot now mounts them before ssh; machines on an older base wait in the login profile.
- pnpm keeps its store inside the project, as it cannot hard link from the shared cache into another mount.
- A Python + Go project made with -y. Not tried on a real machine: a project with a compose file (the services themselves
  were), a Rust project, `up --code` and `--zed`, the dashboard's `u` key in a real terminal.

## Verified 2026-12-24 (try machines reach RubyGems, Packagist, Hex and NuGet)
- In real try machines: `bundle install` and `gem install`, `mix local.hex`, `local.rebar` and `deps.get`, `dotnet add package`
  and run, `composer require`. Refused and not needed: .NET's telemetry and certificate checks, packagist.org.
- Composer's archives come from api.github.com, which is not on the list: it says 403 and clones from github.com instead.
- Not tried: Rails, Phoenix, Laravel, ASP.NET, private registries.

## Verified 2026-12-25 (`--repo`: git in a machine whose project is a Git worktree)
- `vmgen doctor` commits in a worktree, sees settings and packed branches changed here, and checks that hooks and settings
  here stay untouched and that `git pack-refs` fails inside (packed there, the real refs would be deleted).
- By hand with git 2.47 inside: commit, stash, fetch, push to a local remote, tag, rebase, cherry-pick and merge with conflicts, `new`, `set --repo
  --restart`, `--without repo`, `clone --repo`, a planted link in `.git` refused at start, git here packing refs meanwhile.
- Two layouts failed first: a plain read-only `.git` (a merge or cherry-pick with a conflict never ended: git could not make
  `packed-refs.lock`) and an overlay inside ("stale file handle" once git here replaced `config`).
- Submodules (2026-12-25, by hand): a worktree with an initialised submodule (its git folder in `worktrees/NAME/modules`): status, a commit inside it and the bump commit in the worktree worked.
- Not tried: the question at a terminal, `up --repo`, bare repositories, git-lfs, a push to GitHub, VS Code and Zed, GPU machines
  (Debian's kernel), systems without user namespaces (read-only: tests only do the mounts), two machines committing at the same moment.

## Logo (2026-12-25, chosen by the owner)
- "Set apart": the big shape is this computer, the yellow square a machine. `docs/icon.svg`, `docs/cover.svg` (its text is outlines, so it needs
  no font) and `internal/tray/icon.go` (the same shapes in code) must stay alike. Not tried: the new tray icon in a real bar.

## Verified 2026-12-26 (vmgen's Nix programs are kept from Nix's cleanup)
- On a nearly full disk Nix's cleanup took vmgen's programs, and its database still listed a deleted `.drv`, so `nix-shell` failed at every run.
  `sudo nix-store --verify` repaired it. Now the programs are garbage collector roots (`~/.cache/vmgen/path-*.roots`), seen with
  `nix-store -q --roots`; the compiler that nix-shell also gives is left out. Whole doctor passed on the smaller PATH.
- Not tried: a real cleanup with the roots in place, a failing `nix-shell` with the new message (tests with fakes only).

## Verified 2026-12-26 (machines on your own server: `vmgen --on HOST`, `vmgen connect`, envs/remote.go)
- Real, but the "server" was this computer: a throwaway user sshd on 127.0.0.1 with its own HOME and VMGEN_HOME, vmgen only in
  its ~/.local/bin, and a separate HOME for the "laptop". `new`, `ls`, `run` (exit codes 0, 1, 42; 255 when unreachable),
  `shell` and `rm`'s question over a real pty, `connect`, ssh and scp to NAME.HOST.vmgen (exit 17), waking a stopped machine by
  ssh, `ssh -L` to a server inside, a wrong host key refused, `--agent`, `connect --remove` (refused while running and after a
  restart). Whole `vmgen doctor` passed with this build.
- Fakes only: hostile HOST, NAME and server answers. The clone not getting the keys is a test of the settings, not a real clone.
- Not tried: a second computer, real Tailscale or Tailscale SSH, the system sshd with PAM (also: whether machines survive your
  logout, with and without linger), VS Code and Zed, a fish login shell on the server, a server with an older vmgen, try machines.

## Not supported / open
- Without `--with gpu`, drawing is by the CPU. OpenGL is by the CPU always.
- X11-only programs do not show.
- Not tried: Electron and Tauri windows on the real desktop.
- aarch64: the Go code compiles for it, but QEMU (`qemu-system-x86_64`, `-M microvm`), the kernel and the Debian
  image are x86_64 only.
- macOS and Windows: not supported. The owner wants them through each system's own virtualization.
