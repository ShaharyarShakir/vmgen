# vmgen security

vmgen is built for one person on their own computer. It is **not ready to run untrusted code or to serve
production**. Report problems to the owner.

## What is enforced
- VM ports listen on `127.0.0.1` only; VMs get no SMB or 9p share of your home folder.
- A space sees its project folder, the shared tool store (read-only) and the package cache.
- Your ssh-agent is forwarded only when asked (`space git NAME agent on`, `VMGEN_FORWARD_AGENT=1`).
- The web UI listens on loopback, needs a token, checks Host and Origin, and keeps its cookie on `vmgen.localhost`.

## Known gaps (from reading the code; none are fixed)
1. A space is not a security boundary: no user namespace (`PrivateUsers=no`), and all spaces share the hub's
   network. A space can reach other spaces' servers, databases and editors.
2. The hub mounts your whole home folder read-write (`/mnt/host`), so an escape from a space reaches it.
3. The browser editor (code-server) has no password: anything on the hub's network can use it.
4. Space databases use fixed passwords (`dev`/`dev` and similar).
5. The package cache is writable by every space, so one space can poison another's packages.
6. code-server and Starship are installed with `curl | sh`, without checksum verification.
7. ssh connections to VMs do not verify host keys.
8. `vmgen machine create` machines see your whole home folder by default (`--no-host` opts out).
9. The web token appears in the process list while `serve --open` or `vmgen app` opens a browser.
10. VMs and spaces can reach every service on this computer's `127.0.0.1` through QEMU's address `10.0.2.2`.

## Not audited in the last pass
Web file manager, labs, containers, k8s, microVMs, cloud-init scripts, and the AI gateway beyond its access check.
