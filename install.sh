#!/bin/sh
# vmgen installer: checks this computer, tells you what is missing, installs the program, runs `vmgen doctor`.
# It never installs distribution packages itself: it prints the command for you to run.
#
#   sh install.sh [--version vX.Y.Z] [--dir DIR] [--no-doctor] [--check] [--uninstall]
#
# --check only reports what is missing and installs nothing.

set -eu

REPO="ShaharyarShakir/vmgen"
DIR="${VMGEN_INSTALL_DIR:-$HOME/.local/bin}"
VERSION=""
DOCTOR=1
CHECK=0
UNINSTALL=0

say() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

usage() {
	say "usage: sh install.sh [--version vX.Y.Z] [--dir DIR] [--no-doctor] [--check] [--uninstall]"
	say "--check only reports what is missing and installs nothing."
}

while [ $# -gt 0 ]; do
	case "$1" in
	--version) [ $# -ge 2 ] || die "--version needs a value"; VERSION=$2; shift ;;
	--dir) [ $# -ge 2 ] || die "--dir needs a value"; DIR=$2; shift ;;
	--no-doctor) DOCTOR=0 ;;
	--check) CHECK=1 ;;
	--uninstall) UNINSTALL=1 ;;
	-h | --help) usage; exit 0 ;;
	*) die "unknown option: $1 (try --help)" ;;
	esac
	shift
done

if [ "$UNINSTALL" = 1 ]; then
	rm -f "$DIR/vmgen"
	say "removed $DIR/vmgen"
	say "Your machines and downloads are still in ~/.vms; vmgen reset (before removing the program) clears them."
	exit 0
fi

# --- what this computer is --------------------------------------------------------------------------------------

[ "$(uname -s)" = Linux ] || die "vmgen runs on Linux only (this is $(uname -s))"
case "$(uname -m)" in
x86_64 | amd64) ;;
*) die "vmgen needs an x86_64 computer (this is $(uname -m))" ;;
esac

# ID and ID_LIKE of /etc/os-release; OS_RELEASE can point elsewhere for tests
ids=""
if [ -r "${OS_RELEASE:-/etc/os-release}" ]; then
	ids=$(sed -n 's/^\(ID\|ID_LIKE\)=//p' "${OS_RELEASE:-/etc/os-release}" | tr -d '"'"'" | tr '\n' ' ')
fi
family=other
for id in $ids; do
	case "$id" in
	ubuntu) family=ubuntu; break ;;
	nixos) family=nixos; break ;;
	arch) family=arch ;;
	debian) [ "$family" = other ] && family=debian ;;
	fedora) [ "$family" = other ] && family=fedora ;;
	esac
done

# --- what is missing --------------------------------------------------------------------------------------------

# distributions keep some programs off a user's PATH (Arch has virtiofsd in /usr/lib); vmgen looks there too
PATH="$PATH:/usr/libexec:/usr/lib:/usr/sbin:/sbin"

problems=""   # one line each: what is wrong
pkgs=""       # distribution packages to install

problem() { problems="$problems
  - $1"; }

# pkg_for PROGRAM: the package that has it, on this distribution
pkg_for() {
	case "$family:$1" in
	arch:qemu-system-x86_64) echo qemu-system-x86 ;;
	arch:qemu-img) echo qemu-img ;;
	arch:virtiofsd) echo virtiofsd ;;
	arch:passt | arch:pasta) echo passt ;;
	arch:nft) echo nftables ;;
	arch:sfdisk) echo util-linux ;;
	arch:ssh | arch:ssh-keygen) echo openssh ;;
	debian:qemu-system-x86_64) echo qemu-system-x86 ;;
	debian:qemu-img) echo qemu-utils ;;
	debian:virtiofsd) echo virtiofsd ;;
	debian:passt | debian:pasta) echo passt ;;
	debian:nft) echo nftables ;;
	debian:sfdisk) echo fdisk ;;
	debian:ssh | debian:ssh-keygen) echo openssh-client ;;
	fedora:qemu-system-x86_64) echo qemu-system-x86-core ;;
	fedora:qemu-img) echo qemu-img ;;
	fedora:virtiofsd) echo virtiofsd ;;
	fedora:passt | fedora:pasta) echo passt ;;
	fedora:nft) echo nftables ;;
	fedora:sfdisk) echo util-linux ;;
	fedora:ssh | fedora:ssh-keygen) echo openssh-clients ;;
	esac
}

need() { # need PROGRAM WHAT-IT-IS-FOR
	if ! have "$1"; then
		p=$(pkg_for "$1")
		if [ -n "$p" ]; then
			problem "$1 is missing ($2); package: $p"
			case " $pkgs " in *" $p "*) ;; *) pkgs="$pkgs $p" ;; esac
		else
			problem "$1 is missing ($2)"
		fi
	fi
}

need qemu-system-x86_64 "runs the machines"
need qemu-img "makes the machines' disks"
need virtiofsd "shares your project folder"
need passt "the machines' network"
need sfdisk "sizes the disks"
need ssh "reaches a machine"
need ssh-keygen "makes vmgen's own key"
# without these two vmgen still works, but a server on this computer that listens on every address
# stays reachable from inside a machine
need nft "closes this computer's own addresses to the machines (not needed to start, but advised)"
need pasta "comes with passt; part of the same advice"

# versions: older virtiofsd cannot serve a folder read-only, older passt cannot keep localhost away
if have virtiofsd && ! virtiofsd --help 2>&1 | grep -q -- '--readonly'; then
	problem "virtiofsd is too old: vmgen needs 1.11 or later (--readonly)"
fi
if have passt; then
	h=$(passt --help 2>&1 || true)
	case "$h" in
	*--map-host-loopback*--dns-host* | *--dns-host*--map-host-loopback*) ;;
	*) problem "passt is too old: vmgen needs 2024_10_30 or later (--dns-host)" ;;
	esac
fi

kvm_ok=1
if [ ! -e /dev/kvm ]; then
	kvm_ok=0
	problem "there is no /dev/kvm: turn virtualization on in the firmware (inside a VM or WSL2: nested virtualization)"
elif [ ! -r /dev/kvm ] || [ ! -w /dev/kvm ]; then
	kvm_ok=0
	problem "no permission for /dev/kvm; run: sudo usermod -aG kvm \$USER   then log out and in"
fi

# --- tell the user ----------------------------------------------------------------------------------------------

blocked=0
if [ -n "$problems" ]; then
	say "This computer is missing:$problems"
	say ""
	if [ "$family" = ubuntu ]; then
		say "Ubuntu's own virtiofsd and passt do not work with vmgen. Use Nix instead:"
		say "  git clone git@github.com:$REPO.git && cd vmgen && nix profile install ."
		say "(https://shaharyarshakir.github.io/vmgen/install/)"
	elif [ "$family" = nixos ]; then
		say "On NixOS vmgen fetches what it needs by itself; nothing to install here."
	elif [ -n "$pkgs" ]; then
		case "$family" in
		arch) say "Install them with:  sudo pacman -S$pkgs" ;;
		debian) say "Install them with:  sudo apt install$pkgs" ;;
		fedora) say "Install them with:  sudo dnf install$pkgs" ;;
		esac
		say "(too-old versions, or other distributions: the Nix package brings its own: nix profile install . in a clone)"
	else
		say "Install the programs above with your distribution's package manager, or use Nix:"
		say "  git clone git@github.com:$REPO.git && cd vmgen && nix profile install ."
	fi
	say ""
	# a missing kvm, an old virtiofsd or passt and missing programs mean no machine starts
	[ "$family" = nixos ] && [ "$kvm_ok" = 1 ] || blocked=1
else
	say "This computer has everything vmgen needs."
fi

if [ "$CHECK" = 1 ]; then
	[ "$blocked" = 0 ] || exit 1
	exit 0
fi

# --- the program ------------------------------------------------------------------------------------------------

have tar || die "tar is needed"
have sha256sum || die "sha256sum is needed"
tmp=$(mktemp -d) || die "cannot make a temporary folder"
trap 'rm -rf "$tmp"' EXIT INT TERM

# fetch URL FILE: public repositories over curl; a private one needs gh (gh auth login)
if [ -z "$VERSION" ]; then
	if have curl && tag=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" 2>/dev/null | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1) && [ -n "$tag" ]; then
		VERSION=$tag
	elif have gh && tag=$(gh release view -R "$REPO" --json tagName -q .tagName 2>/dev/null) && [ -n "$tag" ]; then
		VERSION=$tag
	else
		die "cannot find the latest release of $REPO. If the repository is private, sign in with: gh auth login   (or give --version vX.Y.Z)"
	fi
fi
case "$VERSION" in v*) ;; *) VERSION="v$VERSION" ;; esac
tarball="vmgen-$VERSION-linux-amd64.tar.gz"
say "Installing vmgen $VERSION to $DIR"

if have curl && curl -fsSL -o "$tmp/$tarball" "https://github.com/$REPO/releases/download/$VERSION/$tarball" 2>/dev/null &&
	curl -fsSL -o "$tmp/SHA256SUMS" "https://github.com/$REPO/releases/download/$VERSION/SHA256SUMS" 2>/dev/null; then
	:
elif have gh && gh release download "$VERSION" -R "$REPO" -D "$tmp" -p "$tarball" -p SHA256SUMS >/dev/null 2>&1; then
	:
else
	die "cannot download $tarball. If the repository is private, sign in with: gh auth login   (and install gh); otherwise check the version"
fi

(cd "$tmp" && grep " $tarball\$" SHA256SUMS | sha256sum -c - >/dev/null 2>&1) || die "the download does not match SHA256SUMS; nothing installed"
mkdir "$tmp/x"
tar -xzf "$tmp/$tarball" -C "$tmp/x" vmgen || die "cannot unpack $tarball"
mkdir -p "$DIR"
install -m 755 "$tmp/x/vmgen" "$DIR/vmgen.new" && mv -f "$DIR/vmgen.new" "$DIR/vmgen"
say "Installed $("$DIR/vmgen" --version 2>/dev/null || echo vmgen)"

case ":$PATH:" in
*":$DIR:"*) ;;
*) say "Note: $DIR is not in your PATH. Add it, for example:  export PATH=\"$DIR:\$PATH\"   (in your shell's startup file)" ;;
esac

# --- check it ---------------------------------------------------------------------------------------------------

if [ "$blocked" = 1 ]; then
	say ""
	say "vmgen is installed, but no machine will start until the list above is done. Then run:  vmgen doctor"
	exit 2
fi

if [ "$DOCTOR" = 1 ]; then
	say ""
	say "Running vmgen doctor (makes a throwaway machine; the first run builds the base, 2 minutes and about 2 GB)..."
	"$DIR/vmgen" doctor || {
		say ""
		say "vmgen doctor reported a problem (above)."
		exit 3
	}
fi
say ""
say "Next:  cd ~/your-project && vmgen up      (or just: vmgen   for the dashboard)"
say "TAB completion:  vmgen completion bash|zsh|fish   (https://shaharyarshakir.github.io/vmgen/reference/commands/#completion)"
