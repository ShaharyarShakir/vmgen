package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/dotfiles"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var portRe = regexp.MustCompile(`^[0-9]{1,5}$`)
var machineNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
var envVarRegex = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*=`)

// checkPath rejects paths that could break out of a one-line .nspawn entry or a shell word.
func checkPath(p string) bool {
	return p != "" && !strings.ContainsAny(p, "\x00\n\r") && !strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// nspawnPath escapes the ':' separator inside a Bind= path.
func nspawnPath(p string) string { return strings.ReplaceAll(p, ":", `\:`) }

// CreateOpts defines the parameters for creating a new machine container inside a hub.
type CreateOpts struct {
	Hub        string
	Distro     string
	User       string
	NoHost     bool
	Packages   string
	Scripts    []string
	Binds      []string
	HubBinds   []string
	Envs       []string
	Dotfiles   string
	NoDotfiles bool

	// Fast builds the machine from a reusable base (see fast.go) instead of from nothing.
	// BasePackages are installed into the base; anything else requested is added after the copy.
	Fast         bool
	BasePackages string
	Timing       bool
	BaseOnly     bool // build (or find) the shared base and stop: "space warm"
	// Editor puts code-server in the base; Extras lets the shell setup install ripgrep, fzf and a recent
	// Neovim. Both are off unless asked for: not every project needs them.
	Editor, Extras bool
}

// DistroSuite resolves distro names to family, package manager commands, and base images.
type DistroSuite struct {
	Distro string // e.g. "debian:12", "ubuntu:24.04", "fedora:43", "arch"
	Family string // "deb", "rpm", "arch"
	Group  string // "sudo" or "wheel"
	Suite  string // for debootstrap (bookworm, noble, etc.)
	Mirror string // debian/ubuntu mirror URL
	Image  string // container image if pulling via podman
}

func ubuntuCodename(release string) string {
	switch release {
	case "20.04":
		return "focal"
	case "22.04":
		return "jammy"
	case "24.04":
		return "noble"
	case "25.04":
		return "plucky"
	case "25.10":
		return "questing"
	case "26.04":
		return "resolute"
	default:
		return ""
	}
}

// ResolveDistro resolves distro and release strings.
func ResolveDistro(spec string) (*DistroSuite, error) {
	if spec == "" {
		spec = "debian:12"
	}
	parts := strings.SplitN(spec, ":", 2)
	d := parts[0]
	r := ""
	if len(parts) == 2 {
		r = parts[1]
	}

	ds := &DistroSuite{
		Family: "deb",
		Group:  "sudo",
	}

	switch d {
	case "debian":
		if r == "" {
			r = "12"
		}
		switch r {
		case "11":
			ds.Suite = "bullseye"
		case "12":
			ds.Suite = "bookworm"
		case "13":
			ds.Suite = "trixie"
		default:
			matched, _ := regexp.MatchString(`^[a-z]+$`, r)
			if !matched {
				return nil, fmt.Errorf("bad debian release '%s'", r)
			}
			ds.Suite = r
		}
		ds.Mirror = "http://deb.debian.org/debian"
		ds.Distro = "debian:" + r

	case "ubuntu":
		if r == "" {
			r = "24.04"
		}
		if matched, _ := regexp.MatchString(`^[0-9]{2}\.[0-9]{2}$`, r); matched {
			ds.Suite = ubuntuCodename(r)
			if ds.Suite == "" {
				return nil, fmt.Errorf("unknown ubuntu release '%s' (try 26.04, 24.04 or 22.04)", r)
			}
		} else if matched, _ := regexp.MatchString(`^[a-z]+$`, r); matched {
			ds.Suite = r
		} else {
			return nil, fmt.Errorf("bad ubuntu release '%s'", r)
		}
		ds.Mirror = "http://archive.ubuntu.com/ubuntu"
		ds.Distro = "ubuntu:" + r

	case "fedora":
		if r == "" {
			r = "43"
		}
		matched, _ := regexp.MatchString(`^[0-9]{2}$`, r)
		if !matched && r != "rawhide" {
			return nil, fmt.Errorf("bad fedora release '%s' (e.g. fedora:44, fedora:43, fedora:42)", r)
		}
		ds.Family = "rpm"
		ds.Group = "wheel"
		ds.Image = "registry.fedoraproject.org/fedora:" + r
		ds.Distro = "fedora:" + r

	case "arch":
		if r != "" && r != "latest" {
			return nil, fmt.Errorf("arch is rolling: use -d arch (no version)")
		}
		ds.Family = "arch"
		ds.Group = "wheel"
		ds.Image = "docker.io/library/archlinux:latest"
		ds.Distro = "arch"

	default:
		return nil, fmt.Errorf("machines can be ubuntu, fedora, arch or debian (e.g. ubuntu:26.04, fedora:44, arch, debian:13), not '%s'. Run 'vmgen machine distros'", spec)
	}

	return ds, nil
}

// HubSystemdVersion queries the major systemd version in the hub.
func HubSystemdVersion(base, hubName string) int {
	cmd, err := space.HubSSH(base, hubName, false, "systemd-nspawn --version 2>/dev/null | awk 'NR==1{print $2}'")
	if err != nil {
		return 0
	}
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	s := strings.TrimSpace(string(out))
	if idx := strings.Index(s, "."); idx > 0 {
		s = s[:idx]
	}
	v, _ := strconv.Atoi(s)
	return v
}

// HubFamily inspects /etc/os-release of the hub to find deb/rpm/arch.
func HubFamily(base, hubName string) string {
	cmd, err := space.HubSSH(base, hubName, false, "cat /etc/os-release")
	if err != nil {
		return "deb"
	}
	out, err := cmd.Output()
	if err != nil {
		return "deb"
	}
	text := strings.ToLower(string(out))
	if strings.Contains(text, "id=fedora") || strings.Contains(text, "id_like=\"fedora") || strings.Contains(text, "id_like=rhel") {
		return "rpm"
	}
	if strings.Contains(text, "id=arch") || strings.Contains(text, "id_like=arch") {
		return "arch"
	}
	return "deb"
}

// Create sets up and installs a new machine container inside a hub.
func Create(base, name string, opts CreateOpts) error {
	if !machineNameRe.MatchString(name) {
		return ui.Die("machine name '%s': lowercase letters, digits and hyphens (max 31)", name)
	}

	targetHub, err := PickHub(base, opts.Hub)
	if err != nil {
		return err
	}

	hubMeta, err := registry.Load(base, targetHub)
	if err != nil {
		return err
	}
	if !vmrun.Listening(hubMeta) {
		return ui.Die("hub %s is stopped (start it: vmgen start %s)", targetHub, targetHub)
	}

	suite, err := ResolveDistro(opts.Distro)
	if err != nil {
		return ui.Die("%v", err)
	}

	user := opts.User
	if user == "" {
		user = os.Getenv("USER")
		if user == "" {
			user = "dev"
		}
	}
	if matched, _ := regexp.MatchString(`^[a-z_][a-z0-9_-]*$`, user); !matched {
		return ui.Die("bad username '%s'", user)
	}

	pkgs := strings.TrimSpace(opts.Packages)
	if pkgs != "" {
		if !sh.PkgList(pkgs) {
			return ui.Die("bad package list '%s'", pkgs)
		}
	}
	if bp := strings.TrimSpace(opts.BasePackages); bp != "" && !sh.PkgList(bp) {
		return ui.Die("bad base package list '%s'", bp)
	}
	for _, e := range opts.Envs {
		if !envVarRegex.MatchString(e) || strings.ContainsAny(e, "\n\r\x00") {
			return ui.Die("bad --env '%s' (use NAME=value)", e)
		}
	}
	if !strings.Contains(" "+pkgs+" ", " zsh ") {
		if pkgs != "" {
			pkgs += " zsh"
		} else {
			pkgs = "zsh"
		}
	}

	// Dotfiles directory validation
	dots := opts.Dotfiles
	if opts.NoDotfiles {
		dots = ""
	} else if dots == "" {
		dots = dotfiles.DefaultDir()
	}
	if dots == "none" {
		dots = ""
	}
	if dots != "" {
		if st, err := os.Stat(dots); err != nil || !st.IsDir() {
			return ui.Die("dotfiles folder not found: %s", dots)
		}
	}

	// Check if machine already exists
	checkCmd, err := space.HubSSH(base, targetHub, false, fmt.Sprintf("sudo test -e /var/lib/machines/%s", name))
	if err == nil && checkCmd.Run() == nil {
		return ui.Die("machine '%s' already exists in %s", name, targetHub)
	}

	uid := os.Getuid()
	gid := os.Getgid()

	// Hub features
	hubHasHost := false
	if len(HostShares(registry.Shares(base, targetHub))) > 0 {
		hubHasHost = true
	}

	hostHome, _ := os.UserHomeDir()
	bindConf, mkdirBindLines, perr := planBinds(hostHome, opts, hubHasHost, registry.Shares(base, targetHub))
	if perr != nil {
		return ui.Die("%v", perr)
	}
	var bindsList strings.Builder
	bindsList.WriteString(bindConf)

	sysVer := HubSystemdVersion(base, targetHub)
	netMode := "dropin"
	if sysVer >= 259 {
		netMode = "nspawn"
	}

	resolvConf := "copy-host"
	checkRes, err := space.HubSSH(base, targetHub, false, "test -e /run/systemd/resolve/resolv.conf")
	if err == nil && checkRes.Run() == nil {
		resolvConf = "replace-uplink"
	}

	var nspawnConf strings.Builder
	nspawnConf.WriteString(fmt.Sprintf("[Exec]\nBoot=yes\nPrivateUsers=no\nResolvConf=%s\n", resolvConf))
	if netMode == "nspawn" {
		nspawnConf.WriteString("[Network]\nNamespacePath=/proc/1/ns/net\n")
	}
	if bindsList.Len() > 0 {
		nspawnConf.WriteString("[Files]\n")
		nspawnConf.WriteString(bindsList.String())
	}

	hubFam := HubFamily(base, targetHub)
	mFamily := suite.Family

	var mBuild, mPk string
	podmanEnsure := "command -v podman >/dev/null || { ( apt-get update -qq && apt-get install -y -qq podman ) 2>/dev/null || ( dnf install -y -q podman ) 2>/dev/null || ( pacman -S --noconfirm --needed podman ) 2>/dev/null; }"
	fetchImg := func(img string) string {
		return fmt.Sprintf(`mkdir -p "$M"; podman pull -q %s >/dev/null; c=$(podman create %s /bin/true); podman export "$c" | tar -x -C "$M"; podman rm "$c" >/dev/null`, sh.Quote(img), sh.Quote(img))
	}

	if mFamily == "deb" && hubFam != "deb" {
		mFamily = "debimg"
	}

	switch mFamily {
	case "rpm":
		mBuild = podmanEnsure + "\n" + fetchImg(suite.Image) + "\n" +
			`systemd-nspawn -q -D "$M" --pipe dnf install -y -q --setopt=install_weak_deps=False systemd dbus-broker passwd sudo shadow-utils util-linux glibc-langpack-en </dev/null`
		mPk = "dnf install -y -q"
		ui.Info("building %s (%s) in %s: downloads the Fedora root and installs systemd, a few minutes", name, suite.Distro, targetHub)

	case "arch":
		mBuild = podmanEnsure + "\n" + fetchImg(suite.Image) + "\n" +
			`systemd-nspawn -q -D "$M" --pipe bash -c "pacman-key --init && pacman-key --populate archlinux && for i in 1 2 3; do pacman -Syyu --noconfirm --needed sudo shadow dbus && break; [ \$i = 3 ] && exit 1; sleep 5; done" </dev/null`
		mPk = "pacman -S --noconfirm --needed"
		ui.Info("building %s (%s) in %s: downloads the Arch root and updates it, a few minutes", name, suite.Distro, targetHub)

	case "debimg":
		debImg := "docker.io/library/debian:" + suite.Suite
		if strings.HasPrefix(suite.Distro, "ubuntu") {
			parts := strings.SplitN(suite.Distro, ":", 2)
			debImg = "docker.io/library/ubuntu:" + parts[1]
		}
		mBuild = podmanEnsure + "\n" + fetchImg(debImg) + "\n" +
			`systemd-nspawn -q -D "$M" --pipe bash -c "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq systemd systemd-sysv dbus sudo ca-certificates passwd locales" </dev/null`
		mPk = "DEBIAN_FRONTEND=noninteractive apt-get install -y -qq"
		mFamily = "deb"
		ui.Info("building %s (%s) in %s: downloads the official image and installs systemd, a few minutes", name, suite.Distro, targetHub)

	default: // deb native via debootstrap
		mBuild = fmt.Sprintf(`debootstrap --include=systemd,systemd-sysv,dbus,sudo,ca-certificates,passwd,locales %s "$M" %s`, suite.Suite, suite.Mirror)
		mPk = "DEBIAN_FRONTEND=noninteractive apt-get install -y -qq"
		ui.Info("building %s (%s) in %s: debootstrap takes a few minutes", name, suite.Distro, targetHub)
	}

	var dropinScript string
	if netMode == "dropin" {
		dropinScript = fmt.Sprintf(`
mkdir -p /etc/systemd/system/systemd-nspawn@%s.service.d
line=$(systemctl cat systemd-nspawn@.service 2>/dev/null | sed -n 's/^ExecStart=//p' | head -1)
[ -n "$line" ] || line="$(command -v systemd-nspawn) --quiet --keep-unit --boot --link-journal=try-guest --settings=override --machine=%%i"
line=$(printf '%%s\n' "$line" | sed -e 's/ --network-veth / /g' -e 's/ --network-veth$//')
case " $line " in *" --network-namespace-path="*) ;; *) line+=" --network-namespace-path=/proc/1/ns/net" ;; esac
printf '[Service]\nExecStart=\nExecStart=%%s\n' "$line" > /etc/systemd/system/systemd-nspawn@%s.service.d/vmgen-netns.conf
mkdir -p /etc/systemd/system/systemd-nspawn@.service.d
cat > /etc/systemd/system/systemd-nspawn@.service.d/vmgen-binds.conf << 'EOF'
[Service]
ExecStartPre=-/bin/sh -c 'if [ -f "/etc/systemd/nspawn/%%i.nspawn" ]; then sed -n "s/^Bind\(ReadOnly\)\?=\([^:]*\).*/\2/p" "/etc/systemd/nspawn/%%i.nspawn" | while read -r p; do [ -n "$$$$p" ] && mkdir -p "$$$$p" 2>/dev/null || true; done; fi'
EOF
systemctl daemon-reload
`, name, name)
	} else {
		dropinScript = `
mkdir -p /etc/systemd/system/systemd-nspawn@.service.d
cat > /etc/systemd/system/systemd-nspawn@.service.d/vmgen-binds.conf << 'EOF'
[Service]
ExecStartPre=-/bin/sh -c 'if [ -f "/etc/systemd/nspawn/%i.nspawn" ]; then sed -n "s/^Bind\(ReadOnly\)\?=\([^:]*\).*/\2/p" "/etc/systemd/nspawn/%i.nspawn" | while read -r p; do [ -n "$$p" ] && mkdir -p "$$p" 2>/dev/null || true; done; fi'
EOF
systemctl daemon-reload
`
	}

	gitConfigB64 := HostGitConfigB64()

	pkgInstallCmd := ""
	if pkgs != "" {
		if mFamily == "deb" {
			pkgInstallCmd = fmt.Sprintf("apt-get update -qq && %s %s", mPk, pkgs)
		} else {
			pkgInstallCmd = fmt.Sprintf("%s %s", mPk, pkgs)
		}
	}

	var mkdirBinds strings.Builder
	mkdirBinds.WriteString(mkdirBindLines)

	scriptText := fmt.Sprintf(`set -euo pipefail
M=/var/lib/machines/%s
%s
echo %s > "$M/etc/hostname"
systemctl --root="$M" mask systemd-networkd.service systemd-resolved.service >/dev/null 2>&1 || true
systemctl --root="$M" enable dbus.socket >/dev/null 2>&1 || true
systemd-nspawn -q -D "$M" --pipe bash -s <<'INNER'
%s
INNER
mkdir -p /etc/systemd/nspawn /var/lib/machines/.vmgen
%s
cat > /etc/systemd/nspawn/%s.nspawn <<'NSPAWN'
%s
NSPAWN
%s
printf 'distro=%%s\nuser=%%s\npackages=%%s\n' '%s' '%s' '%s' > /var/lib/machines/.vmgen/%s.env
`,
		name,
		mBuild,
		name,
		innerSetup(gid, user, pkgInstallCmd, uid, suite.Group, gitConfigB64),
		mkdirBinds.String(),
		name,
		nspawnConf.String(),
		dropinScript,
		suite.Distro, user, pkgs, name,
	)

	t0 := time.Now()
	var marks []string
	mark := func(what string) {
		marks = append(marks, fmt.Sprintf("  %-34s %5.1fs", what, time.Since(t0).Seconds()))
		t0 = time.Now()
	}

	fastDone, dotsBaked := false, false
	if opts.Fast {
		fastDone, dotsBaked = createFast(base, targetHub, name, fastParams{
			suite: suite, mFamily: mFamily, mBuild: mBuild, mPk: mPk, user: user, uid: uid, gid: gid,
			pkgs: pkgs, basePkgs: opts.BasePackages, dots: dots, gitConfigB64: gitConfigB64,
			mkdirBinds: mkdirBinds.String(), nspawnConf: nspawnConf.String(), dropinScript: dropinScript,
			baseOnly: opts.BaseOnly, editor: opts.Editor, extras: opts.Extras,
		}, mark)
	}

	if opts.BaseOnly {
		if !fastDone {
			return ui.Die("the base could not be built (see above); nothing was changed")
		}
		if opts.Timing {
			for _, m := range marks {
				fmt.Println(m)
			}
		}
		ui.OK("the shared base for %s is ready: the next 'space new' with this distro copies it", suite.Distro)
		return nil
	}
	if !fastDone {
		cmd, err := space.HubSSH(base, targetHub, false, "sudo bash -s")
		if err != nil {
			return err
		}
		cmd.Stdin = strings.NewReader(scriptText)
		if err := cmd.Run(); err != nil {
			cleanCmd, _ := space.HubSSH(base, targetHub, false, fmt.Sprintf(
				"sudo rm -rf /var/lib/machines/%s /var/lib/machines/.vmgen/%s.env /etc/systemd/nspawn/%s.nspawn /etc/systemd/system/systemd-nspawn@%s.service.d",
				name, name, name, name,
			))
			if cleanCmd != nil {
				_ = cleanCmd.Run()
			}
			return ui.Die("building %s failed (cleaned up; try running again)", name)
		}

		mark("build from scratch")
	}
	if dots != "" && !dotsBaked {
		ui.Info("installing zsh, Starship and dotfiles in %s", name)
		if script, err := dotfiles.GuestScriptOpts(user, dots, dotfiles.Options{Extras: opts.Extras}); err == nil {
			if scriptCmd, err := space.HubSSH(base, targetHub, false, fmt.Sprintf("sudo systemd-nspawn -q -D /var/lib/machines/%s --pipe bash -s", name)); err == nil {
				scriptCmd.Stdin = strings.NewReader(script)
				_ = scriptCmd.Run()
			}
		}
	}

	// Run user scripts
	for _, sc := range opts.Scripts {
		body, err := os.ReadFile(sc)
		if err != nil {
			ui.Warn("could not read script %s: %v", sc, err)
			continue
		}
		ui.Info("running %s in %s", filepath.Base(sc), name)
		envPrefix := ""
		for _, e := range opts.Envs {
			envPrefix += fmt.Sprintf("%s=%s ", sh.Quote(strings.SplitN(e, "=", 2)[0]), sh.Quote(strings.SplitN(e, "=", 2)[1]))
		}
		cmd, err := space.HubSSH(base, targetHub, false, fmt.Sprintf("sudo systemd-nspawn -q -D /var/lib/machines/%s --pipe env %sbash -s", name, envPrefix))
		if err == nil {
			cmd.Stdin = strings.NewReader(string(body))
			if err := cmd.Run(); err != nil {
				ui.Warn("script %s failed in %s (the machine exists)", filepath.Base(sc), name)
			}
		}
	}

	mark("scripts and dotfiles")
	if opts.Timing {
		ui.Info("timing for %s:", name)
		for _, m := range marks {
			fmt.Println(m)
		}
	}
	ui.OK("machine %s is ready in %s:  vmgen machine enter %s", name, targetHub, name)
	return nil
}

// underDir reports whether p is dir or inside it ("/home/ab" is not inside "/home/a").
func underDir(p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// planBinds turns the requested binds into the [Files] lines of the .nspawn file and the mkdir lines that
// prepare the mount points inside the machine. Every path is cleaned and checked: a bind must stay inside
// a folder the hub shares (see HostShares) even through "..", a sibling prefix such as
// /home/user2, or a symlink; no control characters, so a path cannot add lines to the .nspawn file.
func planBinds(hostHome string, opts CreateOpts, hubHasHost bool, shares []registry.Share) (conf, mkdirs string, err error) {
	var c, m strings.Builder
	if hubHasHost && !opts.NoHost {
		c.WriteString("Bind=/mnt/host\n")
		m.WriteString(`mkdir -p "$M/mnt/host"` + "\n")
	}
	if hostHome == "" || !filepath.IsAbs(hostHome) {
		return "", "", fmt.Errorf("cannot tell where your home folder is")
	}
	home := filepath.Clean(hostHome)
	realHome, e := filepath.EvalSymlinks(home)
	if e != nil {
		realHome = home
	}
	for _, b := range opts.Binds {
		parts := strings.SplitN(b, ":", 2)
		if len(parts) != 2 || !strings.HasPrefix(parts[1], "/") {
			return "", "", fmt.Errorf("bad bind '%s' (use HOSTDIR:/path/in/machine)", b)
		}
		if !checkPath(parts[0]) || !checkPath(parts[1]) {
			return "", "", fmt.Errorf("bad bind %q (no control characters in paths)", b)
		}
		src, dst := filepath.Clean(parts[0]), filepath.Clean(parts[1])
		if !underDir(src, home) {
			return "", "", fmt.Errorf("%s is outside your home folder, which is all the hub can see", src)
		}
		if st, e := os.Stat(src); e != nil || !st.IsDir() {
			return "", "", fmt.Errorf("no such folder: %s", src)
		}
		if real, e := filepath.EvalSymlinks(src); e != nil || !underDir(real, realHome) {
			return "", "", fmt.Errorf("%s leads outside your home folder (symlink)", src)
		}
		inHub, ok := HubPath(shares, src)
		if !ok {
			return "", "", fmt.Errorf("the hub does not share %s (add its parent: vmgen hub projects DIR... --restart)", src)
		}
		if real, e := filepath.EvalSymlinks(src); e != nil {
			return "", "", e
		} else if _, ok := HubPath(shares, real); !ok {
			return "", "", fmt.Errorf("%s leads outside the folders the hub shares (symlink)", src)
		}
		c.WriteString(fmt.Sprintf("Bind=%s:%s\n", nspawnPath(inHub), nspawnPath(dst)))
		m.WriteString(`mkdir -p "$M"` + sh.Quote(dst) + "\n")
	}
	for _, hb := range opts.HubBinds {
		parts := strings.SplitN(hb, ":", 2)
		if len(parts) != 2 || !strings.HasPrefix(parts[0], "/") || !strings.HasPrefix(parts[1], "/") || !checkPath(hb) {
			return "", "", fmt.Errorf("bad hub bind '%s'", hb)
		}
		c.WriteString(fmt.Sprintf("Bind=%s:%s\n", nspawnPath(filepath.Clean(parts[0])), nspawnPath(filepath.Clean(parts[1]))))
	}
	// the shared tools store (read-only) and the shared package cache, when the hub has them
	for _, s := range shares {
		if s.Tag == "vmgen-tools" {
			c.WriteString("BindReadOnly=/opt/vmgen-tools\n")
		} else if s.Tag == "vmgen-cache" {
			c.WriteString("Bind=/var/cache/vmgen\n")
		}
	}
	return c.String(), m.String(), nil
}
