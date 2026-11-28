package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"
	"vmgen/internal/datadisk"
	"vmgen/internal/dotfiles"
	"vmgen/internal/sh"
	"vmgen/internal/space"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
)

// A new machine used to be built from nothing every time: debootstrap or an image export, then
// packages, dotfiles and the code-server download, several minutes. The fast path builds all of that
// once into a "base" and gives each machine a copy of it:
//
//	/var/lib/machines/.vmgen/bases/KEY        read-only template, built the first time it is needed
//	/var/lib/machines/NAME                    a copy (cp --reflink=auto: instant on btrfs and xfs)
//
// Only what is specific to the machine is done after the copy: its name, binds, network settings,
// and any packages that are not already in the base.

// BaseVersion changes when the way a base is built changes, so old bases are not reused.
const BaseVersion = "4" // 4: PLATFORMIO_CORE_DIR in the profile; 2: crux cache variables in the profile; 3: vmgen-clone in /usr/local/bin

// CodeServerInstall is the official installer for code-server (standalone, into the user's home).
const CodeServerInstall = `curl -fsSL https://code-server.dev/install.sh | sh -s -- --method standalone`

// BaseInput is everything that decides what a base contains.
type BaseInput struct {
	Distro, Suite, Family string
	User                  string
	UID, GID              int
	Packages              string // installed in the base
	DotfilesScript        string // run in the base, "" for none
	Editor                bool   // code-server is installed in the base
}

// BaseKey names a base: the same inputs always give the same key, any change gives a new one.
func BaseKey(in BaseInput) string {
	pk := strings.Fields(in.Packages)
	sort.Strings(pk)
	h := sha256.New()
	fmt.Fprintf(h, "v%s\n%s\n%s\n%s\n%s\n%d\n%d\n%s\n%s\neditor=%t\n", BaseVersion, in.Distro, in.Suite, in.Family, in.User, in.UID, in.GID, strings.Join(pk, " "), in.DotfilesScript, in.Editor)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Delta returns the words of want that are not in have (the packages a machine still needs after the copy).
func Delta(want, have string) string {
	in := map[string]bool{}
	for _, w := range strings.Fields(have) {
		in[w] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.Fields(want) {
		if !in[w] && !seen[w] {
			out = append(out, w)
			seen[w] = true
		}
	}
	return strings.Join(out, " ")
}

// BasesDir is where bases live inside the hub.
const BasesDir = "/var/lib/machines/.vmgen/bases"

// baseScript builds (or finds) the base. It prints VMGEN:BASE=REUSED or VMGEN:BASE=BUILT.
// mBuild leaves a root file system in $M; innerSetup is the user/sudo/profile part.
func baseScript(key, mBuild, innerSetup, dotsScript, user string, codeServer bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `set -euo pipefail
mkdir -p %[1]s
exec 9>/var/lib/machines/.vmgen/base.lock
flock 9
B=%[1]s/%[2]s
# On btrfs a base is a subvolume, so a new machine is a snapshot of it: instant, whatever its size.
if [ -f "$B/.vmgen-base-ok" ]; then
  if [ "$(stat -f -c %%T "$B")" = btrfs ] && ! btrfs subvolume show "$B" >/dev/null 2>&1; then
    # a base from before this: move its files into a subvolume once
    rm -rf "$B.sub"
    btrfs subvolume create "$B.sub" >/dev/null && cp -a --reflink=auto "$B/." "$B.sub/" && rm -rf "$B" && mv -T "$B.sub" "$B"
  fi
  echo VMGEN:BASE=REUSED; exit 0
fi
M="$B.tmp"
rm -rf "$M" "$B"
trap 'rm -rf "$M"' EXIT
if [ "$(stat -f -c %%T %[1]s)" = btrfs ]; then btrfs subvolume create "$M" >/dev/null; fi
`, BasesDir, key)
	b.WriteString(nspawnBind)
	b.WriteString(nspawnBind)
	b.WriteString(mBuild + "\n")
	b.WriteString(`systemctl --root="$M" mask systemd-networkd.service systemd-resolved.service >/dev/null 2>&1 || true
systemctl --root="$M" enable dbus.socket >/dev/null 2>&1 || true
systemd-nspawn -q -D "$M" $BIND --pipe bash -s <<'VMGEN_INNER_EOF'
` + innerSetup + `
VMGEN_INNER_EOF
`)
	if strings.TrimSpace(dotsScript) != "" {
		b.WriteString(`systemd-nspawn -q -D "$M" --pipe bash -s <<'VMGEN_DOTS_EOF' || { echo "VMGEN:ERR=dotfiles failed in the base, not keeping it" >&2; exit 1; }
` + dotsScript + `
VMGEN_DOTS_EOF
`)
	}
	if codeServer { // only when the space wants the browser editor: VS Code and Zed connect over ssh instead
		fmt.Fprintf(&b, `systemd-nspawn -q -D "$M" --pipe bash -s <<'VMGEN_CS_EOF' || echo "VMGEN:WARN=code-server install failed in the base (it is installed in each space instead)" >&2
set -e
runuser -l %[1]s -c '%[2]s'
chown -R %[1]s: /home/%[1]s/.local /home/%[1]s/.config 2>/dev/null || true
VMGEN_CS_EOF
`, user, CodeServerInstall)
	}
	b.WriteString(`rm -f "$M/etc/machine-id" "$M/var/lib/dbus/machine-id"
: > "$M/etc/machine-id"
touch "$M/.vmgen-base-ok"
mv "$M" "$B"
trap - EXIT
echo VMGEN:BASE=BUILT
`)
	return b.String()
}

// CloneInput is what is specific to one machine.
type CloneInput struct {
	Name, Key, User  string
	UID, GID         int
	GitConfigB64     string
	MkdirBinds       string // shell lines
	NspawnConf       string
	DropinScript     string
	DeltaInstallCmd  string // run inside the machine, "" for none
	Distro, Packages string // recorded in the machine's .env file
}

// cloneScript copies the base to a new machine and finishes it. It prints VMGEN:FS=<filesystem type>.
func cloneScript(c CloneInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, `set -euo pipefail
B=%[1]s/%[2]s
M=/var/lib/machines/%[3]s
T=/var/lib/machines/.vmgen/new-%[3]s.$$
[ -f "$B/.vmgen-base-ok" ] || { echo "the base %[2]s is missing" >&2; exit 1; }
[ ! -e "$M" ] || { echo "machine %[3]s already exists" >&2; exit 1; }
mkdir -p /var/lib/machines/.vmgen
echo "VMGEN:FS=$(stat -f -c %%T "$B")"
# Copy beside the final place and rename, so a half-copied machine never has its real name and a
# failure here can never delete a machine that already existed.
rm -rf "$T"
trap 'rm -rf "$T"' EXIT
if btrfs subvolume show "$B" >/dev/null 2>&1; then btrfs subvolume snapshot "$B" "$T" >/dev/null; else cp -a --reflink=auto "$B" "$T"; fi
[ ! -e "$M" ] || { echo "machine %[3]s already exists" >&2; exit 1; }
mv -T "$T" "$M"
trap 'rm -rf "$M" /var/lib/machines/.vmgen/%[3]s.env /etc/systemd/nspawn/%[3]s.nspawn /etc/systemd/system/systemd-nspawn@%[3]s.service.d' EXIT
echo VMGEN:CLONE=OWNED
rm -f "$M/.vmgen-base-ok"
echo %[3]s > "$M/etc/hostname"
: > "$M/etc/machine-id"
`, BasesDir, c.Key, c.Name)
	if c.GitConfigB64 != "" {
		fmt.Fprintf(&b, `echo '%[1]s' | base64 -d > "$M/home/%[2]s/.gitconfig"; chown %[3]d:%[4]d "$M/home/%[2]s/.gitconfig"
`, c.GitConfigB64, c.User, c.UID, c.GID)
	}
	b.WriteString(c.MkdirBinds)
	if c.DeltaInstallCmd != "" {
		b.WriteString(nspawnBind + `systemd-nspawn -q -D "$M" $BIND --pipe bash -s <<'VMGEN_PKG_EOF'
` + c.DeltaInstallCmd + `
VMGEN_PKG_EOF
`)
	}
	fmt.Fprintf(&b, `mkdir -p /etc/systemd/nspawn /var/lib/machines/.vmgen
cat > /etc/systemd/nspawn/%[1]s.nspawn <<'NSPAWN'
%[2]s
NSPAWN
%[3]s
printf 'distro=%%s\nuser=%%s\npackages=%%s\n' %[4]s %[5]s %[6]s > /var/lib/machines/.vmgen/%[1]s.env
trap - EXIT
`, c.Name, c.NspawnConf, c.DropinScript, sh.Quote(c.Distro), sh.Quote(c.User), sh.Quote(c.Packages))
	return b.String()
}

// SharedCache is where a machine sees the cache folder shared by all spaces.
const SharedCache = "/var/cache/vmgen"

// PkgInstallCmd installs list with the machine's package manager, reusing the shared download cache when the
// machine has it (every space after the first finds the packages already downloaded), and for apt it first
// tries without "apt-get update" (the base already has fresh lists) and updates only if that fails.
func PkgInstallCmd(family, install, list string) string {
	if list == "" {
		return ""
	}
	switch family {
	case "deb":
		c := fmt.Sprintf(`C=; if [ -d %[1]s ]; then mkdir -p %[1]s/apt/partial; C="-o Dir::Cache::archives=%[1]s/apt"; fi; `, SharedCache)
		return c + fmt.Sprintf("{ %[1]s $C %[2]s || { apt-get update -qq && %[1]s $C %[2]s; }; }", install, list)
	case "rpm":
		c := fmt.Sprintf(`C=; if [ -d %[1]s ]; then mkdir -p %[1]s/dnf; C="--setopt=cachedir=%[1]s/dnf --setopt=keepcache=1"; fi; `, SharedCache)
		return c + fmt.Sprintf("%s $C %s", install, list)
	}
	return fmt.Sprintf("%s %s", install, list)
}

// nspawnBind is a shell fragment: the flag that gives a systemd-nspawn run the shared cache, if the hub has it.
const nspawnBind = `BIND=; [ -d ` + SharedCache + ` ] && BIND=--bind=` + SharedCache + "\n"

// parseMarks reads the VMGEN:KEY=VALUE lines a script printed.
func parseMarks(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), "VMGEN:"); ok {
			if k, v, ok := strings.Cut(rest, "="); ok {
				m[k] = v
			}
		}
	}
	return m
}

// profileEnv puts the shared tool store and caches on the PATH inside a machine.
var profileEnv = strings.ReplaceAll(profileEnvTmpl, "__CACHE_ENV__", toolchain.CacheExports("  "))

const profileEnvTmpl = `cat > /etc/profile.d/99-vmgen-env.sh <<'ENVEOF'
if [ -d /etc/vmgen/shims ]; then
  export MISE_DATA_DIR="/opt/vmgen-tools"
  export MISE_CONFIG_DIR="/opt/vmgen-tools"
  [ -f "/opt/vmgen-tools/pins/$(uname -n).toml" ] && export MISE_GLOBAL_CONFIG_FILE="/opt/vmgen-tools/pins/$(uname -n).toml"
  export PATH="/etc/vmgen/shims:/opt/vmgen-tools/bin:$PATH"
elif [ -d /opt/vmgen-tools/shims ]; then
  export MISE_DATA_DIR="/opt/vmgen-tools"
  export MISE_CONFIG_DIR="/opt/vmgen-tools"
  export PATH="/opt/vmgen-tools/shims:/opt/vmgen-tools/bin:$PATH"
fi
if [ -d /var/cache/vmgen ]; then
__CACHE_ENV__fi
ENVEOF
chmod 644 /etc/profile.d/99-vmgen-env.sh
cat > /usr/local/bin/vmgen-clone <<'VMGEN_CLONE_EOF'
` + GitCloneHelper + `VMGEN_CLONE_EOF
chmod 755 /usr/local/bin/vmgen-clone`

// innerSetup is run inside a new machine's root: its user, sudo and the shared tool environment.
// pkgInstallCmd installs packages first (it may be empty); gitB64 is an optional base64 .gitconfig.
func innerSetup(gid int, user, pkgInstallCmd string, uid int, group, gitB64 string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "set -e\ngroupadd -g %d %s 2>/dev/null || true\n%s\nuseradd -m -u %d -g %d -s /bin/zsh -G %s %s\n", gid, user, pkgInstallCmd, uid, gid, group, user)
	if gitB64 != "" {
		fmt.Fprintf(&b, "echo '%s' | base64 -d > /home/%s/.gitconfig; chown %d:%d /home/%s/.gitconfig\n", gitB64, user, uid, gid, user)
	} else {
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "echo '%s ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/90-vmgen; chmod 440 /etc/sudoers.d/90-vmgen\nmkdir -p /etc/profile.d\n%s\n", user, profileEnv)
	return b.String()
}

type fastParams struct {
	suite                                *DistroSuite
	mFamily, mBuild, mPk, user           string
	uid, gid                             int
	pkgs, basePkgs, dots, gitConfigB64   string
	mkdirBinds, nspawnConf, dropinScript string
	baseOnly                             bool
	editor, extras                       bool // code-server in the base; ripgrep, fzf and a recent Neovim from the dotfiles
}

// createFast makes the machine from a base. done is false when the caller must build from scratch
// instead (nothing is left behind in that case); dotsBaked says the dotfiles are already in the machine.
func createFast(base, hubName, name string, p fastParams, mark func(string)) (done, dotsBaked bool) {
	baseHave := strings.TrimSpace(p.basePkgs + " zsh")
	pkgCmd := func(list string) string { return PkgInstallCmd(p.mFamily, p.mPk, list) }
	dotsScript := ""
	if p.dots != "" {
		if s, err := dotfilesGuestScript(p.user, p.dots, dotfiles.Options{Extras: p.extras}); err == nil {
			dotsScript = s
		}
	}
	key := BaseKey(BaseInput{Distro: p.suite.Distro, Suite: p.suite.Suite, Family: p.mFamily, User: p.user, UID: p.uid, GID: p.gid, Packages: baseHave, DotfilesScript: dotsScript, Editor: p.editor})

	run := func(script string, stream bool) (string, error) {
		cmd, err := hubSSHFunc(base, hubName, false, "sudo bash -s")
		if err != nil {
			return "", err
		}
		var out bytes.Buffer
		cmd.Stdin = strings.NewReader(script)
		cmd.Stdout = &out
		if stream {
			cmd.Stderr = os.Stderr
		}
		err = cmd.Run()
		return out.String(), err
	}

	ui.Info("preparing the base for %s (built once, then every new space copies it)", p.suite.Distro)
	out, err := run(baseScript(key, p.mBuild, innerSetup(p.gid, p.user, pkgCmd(baseHave), p.uid, p.suite.Group, ""), dotsScript, p.user, p.editor), true)
	if err != nil {
		ui.Warn("could not prepare the base (%v); building the machine from scratch instead", err)
		return false, false
	}
	if parseMarks(out)["BASE"] == "BUILT" {
		ui.OK("base %s built; the next spaces with this distro start from it", key)
		mark("build base (first time only)")
	} else {
		mark("find base")
	}

	if p.baseOnly {
		return true, true
	}
	out, err = run(cloneScript(CloneInput{
		Name: name, Key: key, User: p.user, UID: p.uid, GID: p.gid, GitConfigB64: p.gitConfigB64,
		MkdirBinds: p.mkdirBinds, NspawnConf: p.nspawnConf, DropinScript: p.dropinScript,
		DeltaInstallCmd: pkgCmd(Delta(p.pkgs, baseHave)), Distro: p.suite.Distro, Packages: p.pkgs,
	}), true)
	if err != nil {
		// The script cleans up after itself; this is only for when the connection died first, and only
		// when the script says it had made the machine (never delete one that was already there).
		if parseMarks(out)["CLONE"] != "OWNED" {
			ui.Warn("copying the base failed (%v); building the machine from scratch instead", err)
			return false, false
		}
		if c, e := hubSSHFunc(base, hubName, false, fmt.Sprintf("sudo rm -rf /var/lib/machines/%s /var/lib/machines/.vmgen/%s.env /etc/systemd/nspawn/%s.nspawn /etc/systemd/system/systemd-nspawn@%s.service.d", name, name, name, name)); e == nil {
			_ = c.Run()
		}
		ui.Warn("copying the base failed (%v); building the machine from scratch instead", err)
		return false, false
	}
	switch fs := parseMarks(out)["FS"]; fs {
	case "btrfs", "xfs":
		mark("copy base (" + fs + ", instant)")
	default:
		mark("copy base (" + fs + ", full copy)")
	}
	return true, p.dots == "" || dotsScript != ""
}

// seams for tests
var (
	hubSSHFunc          = space.HubSSH
	dotfilesGuestScript = dotfiles.GuestScriptOpts
)

// HubDataDiskScript is the cloud-init script that makes the hub's data disk btrfs (see package datadisk).
func HubDataDiskScript(mp string) string { return datadisk.Script(mp) }
