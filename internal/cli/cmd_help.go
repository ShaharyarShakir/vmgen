package cli

import (
	"fmt"
)

func init() {
	register(cmdHelp, "help")
}

const UsageText = `vmgen 4.0-go - cloud-init VMs on quickemu

usage: vmgen                        full-screen dashboard (also: vmgen ui; VMGEN_PLAIN=1 prints this help)
       vmgen [create] [options]     create a VM (wizard when run in a terminal without -n)
       vmgen env new NAME [FOLDER] -l LAYERS   environment built from layers, in its own microVM (env help)
       vmgen ls [--json]            list VMs and whether they are running
       vmgen info [NAME] [--json]   details; --json is stable machine-readable output (no secrets)
       vmgen start [-a|--all] [NAME...]
       vmgen stop [-f] [-a|--all] [NAME...]        graceful shutdown; -f kills immediately
       vmgen clone [SRC] [DST] [--thin] [--start]
       vmgen snapshot [NAME] [TAG]   disk snapshot (VM must be stopped; offers to stop it)
       vmgen snapshots [NAME]        list snapshots
       vmgen restore [-y] [NAME] [TAG]
       vmgen snapshot-rm [-y] [NAME] [TAG]
       vmgen ssh [NAME] [-- cmd]
       vmgen console [NAME] [--spice|--serial|--web]   a VM's console from the terminal (cloud-init images too: serial or SPICE)
       vmgen push [NAME] SRC [DEST]  copy a file/folder into the VM (rsync); --watch keeps syncing
       vmgen pull NAME REMOTE [LOCAL]
       vmgen provision [NAME] SCRIPT [--env K=V]   run a script as root on a running VM now
       vmgen dotfiles [NAME...] [--all] [--dotfiles DIR]   re-install zsh + the dotfiles-vmgen config in existing VMs (after editing it)
       vmgen plan | apply [-f FILE] [--prune] [--replace] [-y]   declarative: make the VMs match vmgen.toml
       vmgen export                  write a vmgen.toml from the VMs that exist
       vmgen resize [NAME] [--cpus N] [--ram 8G] [--disk 40G]   change resources (stops the VM; disks only grow)
       vmgen share add [NAME] DIR [GUESTPATH] [--ro] [--restart]   mount a host folder in the VM (virtiofs, live)
       vmgen forward add [NAME] HOST:GUEST [--restart]   open a port later   (forward ls | forward rm [NAME] HOSTPORT)
       vmgen share ls [NAME] | share rm [NAME] TAG [--restart]
       vmgen serve [--port N]       local web UI + API on 127.0.0.1 (token URL is printed)
       vmgen service install|uninstall|status|url|logs   keep the web UI running in the background (systemd user service)
       vmgen ssh-config [--install|--remove|--print]   "ssh NAME" / scp / VS Code Remote for every VM
       vmgen containers [--hub H] ls|logs|exec|stats|images|run...   Containers manager for a hub (podman/docker)
       vmgen lab [ls|create|start|stop|rm|targets]   practice labs: a cybersecurity lab with Kali, Parrot or Fedora Security and optional targets
       vmgen inventory [--ini|--yaml|--json]   Ansible inventory of your VMs
       vmgen rm [-y] [--keep-data] [-a|--all] [NAME...]
       vmgen prune [-y] [-n|--dry-run] [-a|--all] [--images] [--data] [--sockets]   reclaim disk space from unused images, downloads, orphaned disks, and dead sockets
       vmgen cache [ls|prune [KIND]] [-n] [-y]   see everything vmgen downloaded and free what no VM needs (never touches VMs)
       vmgen images [ls|check|add]   image catalog: cloud images, installer ISOs (Parrot, Kali), prebuilt disks, your own
       vmgen eject [NAME]            after an ISO install finishes: detach the installer so the VM boots from its disk
       vmgen idle [NAME MINUTES|off]  stop VMs nobody uses after N minutes; ssh/push/web UI start them again   (idle check | watch)
       vmgen autoforward [NAME on|off | run NAME]   forward ports the VM starts listening on (auto, like VS Code)
       vmgen hub create [NAME] [--projects DIR]...   one shared VM that runs many light machines (nspawn containers), like WSL
       vmgen hub projects [HUB] [DIR...] [--restart]  show or replace the only folders of yours the hub sees
       vmgen machine create|ls|distros|start|stop|rm|enter|run NAME   machines in the hub (Ubuntu 22.04-26.04, Fedora, Debian; cheap, no VM each)
       vmgen box create|ls|enter|run|stop|rm|export NAME   distrobox environments (share your home, display and ssh agent with the host)
       vmgen container run|ls|start|stop|rm|logs|exec NAME   plain podman/docker containers, published on 127.0.0.1 only
       vmgen mvm setup|create|ls|start|stop|ssh|console|rm   native microVMs: Firecracker on this machine's own KVM (one sudo step for networking)
       vmgen doctor [--fix]   check the host, hubs and spaces and repair what can be
       vmgen login claude|ls|rm      save a coding agent login once; "space new --agents" and "space agents NAME on" use it
       vmgen agent new "TASK" [FOLDER] | ls | logs | attach | stop | rm ID   a coding agent in a space of its own
       vmgen space create|open|zed|ls|start|stop|shell|ssh|enter|rm|upgrade|pkg|tools|git|svc|ports|display|backup|rebuild|resume   a project folder + a hub machine + VS Code in the browser (like Codespaces)
       vmgen kernel boards|setup|fetch|build|rootfs|run|gdb|module|new-module   Linux kernel, driver and embedded work on QEMU boards, inside a space
       vmgen tools add|ls|rm|update|prune|caches   manage shared read-only toolchains (Node, Go, Rust, Zig, C/C++, Java) and package caches
       vmgen k8s create|ls|start|stop|kubeconfig|kubectl|pods|k9s|rm   k3s Kubernetes clusters from VMs (multi-node)
       vmgen k9s [NAME]              open k9s terminal UI for a cluster
       vmgen termix start|stop|rm|status|hosts   Termix: a web SSH terminal manager next to the vmgen UI
       vmgen floci start|stop|rm|logs|status|env|aws|terraform   Floci: a local AWS (S3, SQS, Lambda...) in a container, for Terraform practice (aws: run AWS CLI against it)
       vmgen setup [--refresh]       check this machine (kvm, podman, tools) and print the exact fix for anything missing
       vmgen config [KEY [VALUE]]   settings (create-form defaults)
       vmgen releases               releases available per distro

push/pull options:
  --exclude PATTERN          skip matching files (repeatable)      --gitignore  honour .gitignore files
  --delete                   mirror: remove files not in the source  -n, --dry-run  show what would change
  -w, --watch                (push) re-sync on every change; Ctrl-C to stop
  rsync rules apply: "dir" copies the folder itself into DEST, "dir/" copies its contents.

share: needs a restart to apply on a running VM. Files appear owned by the VM user; edits are instant both ways.
  Changes made in the VM go straight to the host folder; use --ro to prevent that.

create options:
  -d, --distro DISTRO[:REL]  ubuntu | debian | fedora | arch | any id from 'vmgen images' (e.g. parrot-security, kali, rocky-9)
                             ISO ids have no cloud-init: the VM boots the installer and you install it in the console
  -R, --release REL          release, alternative to DISTRO:REL (number or codename)
  -i, --image-url URL        any other cloud image (qcow2/img) instead of -d
  -n, --name NAME            VM name: letters, digits, hyphens
  -c, --cpus N               CPU cores            (default 2)
  -r, --ram SIZE             RAM, e.g. 4G         (default 4G)
  -s, --size SIZE            disk, e.g. 20G       (default 20G)
  -f, --forward HOST:GUEST   open a port, repeatable   e.g. -f 8080:80 -f 5432:5432
  -p, --port PORT            host SSH port        (default: free port picked per name)
  -u, --user NAME            VM user              (default dev)
  -P, --password PW          VM user password     (default: random)
  -k, --ssh-key FILE.pub     key to authorize     (default: ~/.ssh/id_ed25519.pub, then others)
  -e, --packages "a b c"     extra packages to install on first boot
  -S, --script FILE          run FILE once as root on first boot, after packages (repeatable; like EC2 user data)
      --env KEY=VALUE        variable for the script(s); stored 0600 in the VM (repeatable)
      --dotfiles DIR         zsh config copied into the VM (default: the dotfiles-vmgen shipped with vmgen)
      --no-dotfiles          keep zsh as the login shell but skip the dotfiles config
      --cockpit              install Cockpit and forward 9090
      --data-disk SIZE       a second disk mounted at /data that survives rebuilding the VM (declarative replace keeps it)
      --auto-forward         forward every port the VM starts listening on to localhost (while 'vmgen serve' runs, or: autoforward run NAME)
      --idle MINUTES         stop the VM after this long without connections or CPU use; ssh etc. start it again
      --standalone           create a full standalone disk copy instead of a thin CoW overlay
      --refresh              re-download the cached base image
  -I, --interactive          force the wizard even with other options given
  -y, --yes                  skip the final confirmation
      --dry-run              show what would be created and exit
  -h, --help

Commands that take a VM name show a menu of the matching VMs when you leave it out (at a terminal).

VMs live in $VMGEN_HOME (default ~/.vms). Run 'vmgen' with no arguments for the wizard.`

func cmdHelp(args []string) error {
	fmt.Println(UsageText)
	return nil
}
