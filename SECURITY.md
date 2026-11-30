# vmgen security

vmgen is built for one person on their own computer. It is **not ready to run untrusted code or to serve
production**. Report problems to the owner.

## What is enforced
- VM ports listen on `127.0.0.1` only; VMs get no SMB or 9p share of your home folder.
- A hub sees only the folders named with `--projects` / `vmgen hub projects` (nothing by default).
- A space sees its project folder, the shared tool store (read-only) and the package cache.
- A space has its own network: internet and DNS only, plus the ports bridged for it.
- Your ssh-agent is forwarded only when asked (`space git NAME agent on`, `VMGEN_FORWARD_AGENT=1`).
- The web UI listens on loopback, needs a token, checks Host and Origin, and keeps its cookie on `vmgen.localhost`.

## Known gaps (from reading the code; none are fixed)
1. A space is not a security boundary: no user namespace (`PrivateUsers=no`). Root in a space that escapes lands
   in the hub.
2. Such an escape reaches every folder the hub shares, read-write. Hubs made before project folders still share
   your whole home folder until you run `vmgen hub projects HUB DIR... --restart`.
3. The browser editor (code-server) has no password: any program on this computer can use its forwarded port.
4. Space databases use fixed passwords (`dev`/`dev` and similar). Only their own space and this computer reach them.
5. The package cache is writable by every space, so one space can poison another's packages.
6. code-server and Starship are installed with `curl | sh`, without checksum verification.
7. ssh connections to VMs do not verify host keys.
8. `vmgen machine create` machines see all the folders the hub shares by default (`--no-host` opts out) and
   share the hub's network.
9. The web token appears in the process list while `serve --open` or `vmgen app` opens a browser.
10. VMs and `machine` machines (not spaces) can reach every service on this computer's `127.0.0.1` through
    `10.0.2.2`.
11. Space creation runs its setup scripts on the hub's network, before the space has its own.
12. The internet is open to spaces: there is no list of allowed hosts.

Agent runs (`vmgen agent`) add: no sudo, no ssh agent, memory and process limits, a per-run gateway key. Gaps 1,
5 and 12 apply to them. Without `--sandbox` they change the project folder directly. With it, the hub still
holds the real folder read-write: the sandbox limits the agent, not an escape from its space.

## Not audited in the last pass
Web file manager, labs, containers, k8s, microVMs, cloud-init scripts, and the AI gateway beyond its access check.
