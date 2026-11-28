package cli

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/catalog"
	ddisk "vmgen/internal/datadisk"
	"vmgen/internal/hub"
	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/toolchain"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// vmgen create [-d distro] [-R release] [-i image-url] [-n name] [-s size] [-r ram] [-c cpus]
//
//	[-p port] [-f forward] [-u user] [-P password] [-k ssh-key] [-e packages] [-S script] [--env KEY=VALUE]
//	[--managed] [--spec-hash] [--data-disk size] [--reuse-data] [--idle min] [--auto-forward] [--nic spec]
//	[--hub] [--cockpit] [--refresh] [-y] [--dry-run] [--list] [-h] [-I]
func cmdCreate(args []string) (err error) {
	var distro, release, imageURL, name, size, ram, cpus, port, vmuser, vmpass, key, extra, managed, specHash, datadisk, idle, nic, hub, dots, tools string
	var fwd, scripts, envs []string
	var cockpit, refresh, yes, wiz, dry, noDots, standalone bool

	i := 0
	for i < len(args) {
		a := args[i]
		if createNeedsValue[a] && i+1 >= len(args) {
			return ui.Die("option requires a value")
		}
		switch a {
		case "-d", "--distro":
			i++
			distro = args[i]
		case "-R", "--release":
			i++
			release = args[i]
		case "-i", "--image-url":
			i++
			imageURL = args[i]
		case "-n", "--name":
			i++
			name = args[i]
		case "-s", "--size":
			i++
			size = args[i]
		case "-r", "--ram":
			i++
			ram = args[i]
		case "-c", "--cpus":
			i++
			cpus = args[i]
		case "-p", "--port":
			i++
			port = args[i]
		case "-f", "--forward":
			i++
			fwd = append(fwd, args[i])
		case "-u", "--user":
			i++
			vmuser = args[i]
		case "-P", "--password":
			i++
			vmpass = args[i]
		case "-k", "--ssh-key":
			i++
			key = args[i]
		case "-e", "--packages":
			i++
			extra = args[i]
		case "-S", "--script":
			i++
			scripts = append(scripts, args[i])
		case "--env":
			i++
			if err := envCheck(args[i]); err != nil {
				return err
			}
			envs = append(envs, args[i])
		case "--managed":
			i++
			managed = args[i]
		case "--spec-hash":
			i++
			specHash = args[i]
		case "--data-disk":
			i++
			datadisk = args[i]
		case "--reuse-data":
		case "--idle":
			i++
			idle = args[i]
		case "--auto-forward":
		case "--nic":
			i++
			nic = args[i]
		case "--hub":
			hub = "1"
		case "-t", "--tools":
			i++
			tools = args[i]
		case "--dotfiles":
			i++
			dots = args[i]
		case "--no-dotfiles":
			noDots = true
		case "--cockpit":
			cockpit = true
		case "--refresh":
			refresh = true
		case "--standalone", "--copy":
			standalone = true
		case "-y", "--yes":
			yes = true
		case "--dry-run":
			dry = true
		case "--list":
			return cmdImages(nil)
		case "-h", "--help":
			fmt.Println("usage: vmgen create [-d DISTRO] [-n NAME] [-c CPUS] [-r RAM] [-s DISK]")
			fmt.Println("                    [-u USER] [-k KEY] [-p PORT] [-f HOST:GUEST] [-t TOOLS]")
			fmt.Println("                    [-e \"PKGS\"] [-S SCRIPT] [--cockpit] [--data-disk DISK]")
			fmt.Println("                    [--idle MINS] [--auto-forward] [--standalone] [-y] [--dry-run]")
			return nil
		case "-I", "--interactive":
			wiz = true
		default:
			return ui.Die("unknown option: %s (try --help)", a)
		}
		i++
	}

	if strings.Contains(distro, ":") {
		parts := strings.SplitN(distro, ":", 2)
		distro = parts[0]
		release = parts[1]
	}

	if wiz || (name == "" && ui.IsTerminal()) {
		return runWizard(args)
	}

	if name == "" {
		return ui.Die("--name is required (or run without arguments in a terminal for the wizard)")
	}

	if distro == "" && imageURL == "" {
		return ui.Die("choose a distro with -d (ubuntu, debian, fedora, arch) or give -i <image-url>")
	}

	sizeSet := size
	if size == "" {
		size = "20G"
	}
	if ram == "" {
		ram = "4G"
	}
	if cpus == "" {
		cpus = "2"
	}
	if vmuser == "" {
		vmuser = "dev"
	}

	if e := registry.NameError(registry.Base(), name); e != "" {
		return ui.Die("VM name: %s", e)
	}
	if !regexp.MustCompile(`^[0-9]+[MGT]$`).MatchString(size) {
		return ui.Die("bad disk size '%s' (e.g. 20G)", size)
	}
	if !regexp.MustCompile(`^[0-9]+[MG]$`).MatchString(ram) {
		return ui.Die("bad RAM '%s' (e.g. 4G)", ram)
	}
	cpusInt, err := strconv.Atoi(cpus)
	if err != nil || cpusInt < 1 {
		return ui.Die("bad CPU count '%s'", cpus)
	}
	cpus = strconv.Itoa(cpusInt)
	if !regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`).MatchString(vmuser) {
		return ui.Die("bad username '%s'", vmuser)
	}
	if idle != "" && !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(idle) {
		return ui.Die("bad --idle '%s' (minutes, e.g. 30)", idle)
	}
	if datadisk != "" && !regexp.MustCompile(`^[0-9]+[MGT]$`).MatchString(datadisk) {
		return ui.Die("bad data disk size '%s' (e.g. 20G)", datadisk)
	}
	if datadisk != "" {
		kept := filepath.Join(registry.Base(), ".data", name+".qcow2")
		if _, err := os.Stat(kept); err == nil {
			reuse := false
			for _, a := range args {
				if a == "--reuse-data" {
					reuse = true
					break
				}
			}
			if !reuse {
				return ui.Die("data kept from an earlier '%s' exists (%s): pass --reuse-data to attach it, or delete that file", name, kept)
			}
		}
	}
	if extra != "" && !sh.PkgList(extra) {
		return ui.Die("bad package list '%s'", extra)
	}
	if cpusInt > runtime.NumCPU() {
		ui.Warn("VM gets %s CPUs but the host only has %d", cpus, runtime.NumCPU())
	}
	if _, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err != nil {
		ui.Warn("/dev/kvm is not usable by you; the VM will be very slow (kvm group?)")
	}
	if cockpit {
		found := false
		for _, f := range fwd {
			if f == "9090:9090" {
				found = true
				break
			}
		}
		if !found {
			fwd = append(fwd, "9090:9090")
		}
	}
	for _, s := range scripts {
		if err := scriptPrepare(s); err != nil {
			return err
		}
	}
	if len(envs) > 0 && len(scripts) == 0 {
		ui.Warn("--env has no effect without --script")
	}

	if noDots {
		dots = ""
	} else if dots == "" {
		dots = defaultDotfilesDir()
	}
	if dots != "" {
		if st, e := os.Stat(dots); e != nil || !st.IsDir() {
			return ui.Die("dotfiles folder not found: %s", dots)
		}
		if !regexp.MustCompile(`^[A-Za-z0-9._/@+-]+$`).MatchString(dots) {
			return ui.Die("the dotfiles path has spaces or special characters: use a symlink with a plain name")
		}
	}

	switch distro {
	case "ubuntu", "debian", "fedora", "arch":
	default:
		if imageURL == "" {
			if !catalog.Has(distro) {
				return ui.Die("unknown distro '%s' (ubuntu, debian, fedora, arch, an id from 'vmgen images', or -i <image-url>)", distro)
			}
		}
	}
	url, tag, kind, err := resolveImage(distro, release, imageURL)
	if err != nil {
		return err
	}

	if hub != "" {
		if kind != "cloud" || (distro != "ubuntu" && distro != "debian" && distro != "fedora" && distro != "arch") {
			return ui.Die("a hub must be a Fedora, Arch, Ubuntu or Debian cloud image")
		}
		if datadisk == "" {
			return ui.Die("a hub needs a data disk (its machines live on it)")
		}
	}
	if kind != "cloud" && datadisk != "" {
		return ui.Die("a data disk needs cloud-init to format and mount it: not available for %s images", kind)
	}
	if kind != "cloud" {
		if len(scripts) != 0 || cockpit || extra != "" {
			return ui.Die("'%s' is an %s image without cloud-init: scripts, packages and cockpit cannot be applied on first boot (install them yourself, or use a cloud image)", distro, kind)
		}
		if sizeSet == "" {
			switch kind {
			case "iso":
				size = "40G"
			case "quickget":
				size = "64G"
			}
		}
	} else {
		key, err = pickKey(key)
		if err != nil {
			return err
		}
	}

	if port == "" {
		port = strconv.Itoa(registry.PickPort(registry.Base(), name))
	}
	if !regexp.MustCompile(`^[0-9]+$`).MatchString(port) {
		return ui.Die("bad ssh port '%s'", port)
	}
	if registry.Listening(PortIntStr(port)) {
		return ui.Die("host port %s is already in use", port)
	}
	seen := map[int]bool{PortIntStr(port): true}
	for _, f := range fwd {
		parts := strings.SplitN(f, ":", 2)
		if len(parts) != 2 || !regexp.MustCompile(`^[0-9]{1,5}$`).MatchString(parts[0]) || !regexp.MustCompile(`^[0-9]{1,5}$`).MatchString(parts[1]) {
			return ui.Die("bad forward '%s' (use HOST:GUEST, e.g. 8080:80)", f)
		}
		hp, _ := strconv.Atoi(parts[0])
		if seen[hp] {
			return ui.Die("host port %d is used twice", hp)
		}
		seen[hp] = true
		if registry.Listening(hp) {
			return ui.Die("host port %d is already in use on this machine", hp)
		}
		for _, cp := range registry.ClaimedPorts(registry.Base()) {
			if cp == hp {
				ui.Warn("host port %d is also configured on another VM (fine unless both run at once)", hp)
				break
			}
		}
	}

	pwGenerated := false
	if kind == "cloud" && vmpass == "" {
		vmpass = randPW()
		pwGenerated = true
	}

	if wiz {
		printPlan(name, tag, kind, size, ram, cpus, port, vmuser, key, dots, fwd, cockpit, extra, scripts)
		if !yes {
			if !prompt.Confirm("Create this VM?") {
				ui.Info("cancelled")
				return nil
			}
		}
	}

	if dry {
		printPlan(name, tag, kind, size, ram, cpus, port, vmuser, key, dots, fwd, cockpit, extra, scripts)
		fmt.Printf("image URL: %s\n", url)
		return nil
	}

	base := registry.Base()
	if kind != "cloud" {
		return createNoInit(base, name, distro, tag, kind, size, ram, cpus, port, url, fwd, extra, scripts, managed, specHash, nic, standalone)
	}

	// zsh is the login shell everywhere; the dotfiles config is the default too.
	var dotScript string
	if dots != "" {
		sc, e := guestDotfilesScript(vmuser, dots)
		if e != nil {
			return e
		}
		dotScript = sc
	}

	nixenv.Ensure()

	imgDir := filepath.Join(base, ".images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		return err
	}

	vmDir := filepath.Join(base, name)
	if err := os.Mkdir(vmDir, 0o700); err != nil {
		return err
	}
	started, keep := false, false
	defer func() { // a failed create leaves nothing behind (a kept VM stays)
		if keep {
			return
		}
		if started {
			vmrun.Kill(base, name)
		}
		os.RemoveAll(vmDir)
		for _, ext := range []string{".conf", ".sh", ".ports", ".meta", ".shares"} {
			os.Remove(filepath.Join(base, name+ext))
		}
		fmt.Fprintf(os.Stderr, "cleaned up partial VM '%s'\n", name)
	}()

	img := filepath.Join(imgDir, tag+".qcow2")
	imgPart := img + ".part"
	if _, err := os.Stat(img); err != nil || refresh {
		ui.Info("downloading %s", url)
		c := exec.Command("wget", "-q", "--show-progress", "-O", imgPart, url)
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		if err := c.Run(); err != nil {
			os.Remove(imgPart)
			return ui.Die("download failed: %s", url)
		}
		c = exec.Command("qemu-img", "info", imgPart)
		c.Stdout = nil
		c.Stderr = nil
		if err := c.Run(); err != nil {
			os.Remove(imgPart)
			return ui.Die("downloaded file is not a valid disk image")
		}
		if err := os.Rename(imgPart, img); err != nil {
			return err
		}
	} else {
		ui.Info("using cached image %s (--refresh to re-download)", tag+".qcow2")
	}

	disk := filepath.Join(vmDir, "disk.qcow2")
	if standalone {
		if err := prompt.Spin(fmt.Sprintf("Preparing %s standalone disk", size), func() error {
			if e := exec.Command("cp", "--reflink=auto", img, disk).Run(); e != nil {
				return e
			}
			return exec.Command("qemu-img", "resize", "-q", disk, size).Run()
		}); err != nil {
			return ui.Die("disk preparation failed (is %s smaller than the image?)", size)
		}
	} else {
		if err := prompt.Spin(fmt.Sprintf("Preparing %s disk (thin CoW)", size), func() error {
			relBacking, err := filepath.Rel(vmDir, img)
			backingPath := relBacking
			if err != nil || strings.HasPrefix(backingPath, "../..") {
				backingPath = img
			}
			c := exec.Command("qemu-img", "create", "-f", "qcow2", "-b", backingPath, "-F", "qcow2", disk, size)
			if out, e := c.CombinedOutput(); e != nil {
				return fmt.Errorf("%v: %s", e, strings.TrimSpace(string(out)))
			}
			return nil
		}); err != nil {
			return ui.Die("disk preparation failed: %v", err)
		}
	}

	var c *exec.Cmd
	var dataDiskPath string
	if datadisk != "" {
		dataDiskPath = filepath.Join(vmDir, "data.qcow2")
		kept := filepath.Join(base, ".data", name+".qcow2")
		if _, err := os.Stat(kept); err == nil {
			if err := os.MkdirAll(filepath.Join(base, ".data"), 0o755); err != nil {
				return err
			}
			if err := os.Rename(kept, dataDiskPath); err != nil {
				return err
			}
			c = exec.Command("qemu-img", "resize", "-q", dataDiskPath, datadisk)
			_ = c.Run()
			ui.Info("re-attached the data disk kept from the earlier %s", name)
		} else {
			c = exec.Command("qemu-img", "create", "-q", "-f", "qcow2", dataDiskPath, datadisk)
			if err := c.Run(); err != nil {
				return ui.Die("could not create the data disk")
			}
		}
	}

	pkgs := "git, curl, htop, rsync"
	if cockpit {
		pkgs += ", cockpit"
	}
	for _, p := range strings.Fields(extra) {
		pkgs += ", " + p
	}
	pkgs += ", zsh" // dotfiles_packages
	hubDisk := hub != "" && datadisk != ""
	if hubDisk {
		pkgs += ", btrfs-progs" // the data disk is formatted by a runcmd step, after the packages are in
	}
	// the shell setup runs after the user's scripts, as one more script
	if dotScript != "" {
		dd, e := os.MkdirTemp("", "vmgen-dotfiles.")
		if e != nil {
			return ui.Die("could not create the dotfiles script")
		}
		defer os.RemoveAll(dd)
		dp := filepath.Join(dd, "dotfiles.sh")
		if e := os.WriteFile(dp, []byte(dotScript), 0o700); e != nil {
			return ui.Die("could not create the dotfiles script")
		}
		scripts = append(scripts, dp)
	}
	keyData, err := os.ReadFile(key)
	if err != nil {
		return ui.Die("could not read ssh key: %s", key)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "#cloud-config\nhostname: %s\nusers:\n  - name: %s\n    groups: [wheel, sudo]\n    shell: /bin/zsh\n    sudo: ALL=(ALL) NOPASSWD:ALL\n    lock_passwd: false\n", name, vmuser)
	fmt.Fprintf(&b, "    plain_text_passwd: '%s'\n    ssh_authorized_keys:\n      - %s\nssh_pwauth: false\npackage_update: true\npackages: [%s]\n",
		strings.ReplaceAll(vmpass, "'", "''"), strings.TrimRight(string(keyData), "\n"), pkgs)
	if datadisk != "" && hub == "" { // a hub's data disk is prepared by hubdisk.sh (btrfs), see runcmd
		mountPoint := "/data"
		fmt.Fprintf(&b, "fs_setup:\n  - label: vmgen-data\n    filesystem: ext4\n    device: /dev/disk/by-id/virtio-vmgendata\n    partition: none\n    overwrite: false\nmounts:\n  - [ \"LABEL=vmgen-data\", %s, ext4, \"defaults,nofail\", \"0\", \"2\" ]\n", mountPoint)
	}
	if len(scripts) > 0 || hubDisk {
		b.WriteString("write_files:\n")
		if hubDisk {
			fmt.Fprintf(&b, "  - path: /var/lib/vmgen/hubdisk.sh\n    permissions: '0755'\n    encoding: b64\n    content: %s\n", base64.StdEncoding.EncodeToString([]byte(ddisk.Script("/var/lib/machines"))))
		}
		for idx, sp := range scripts {
			content, err := os.ReadFile(sp)
			if err != nil {
				return err
			}
			if !bytesHasPrefix(content, []byte("#!")) {
				content = append([]byte("#!/bin/bash\n"), content...)
			}
			fmt.Fprintf(&b, "  - path: /var/lib/vmgen/scripts/%s.sh\n    permissions: '0755'\n    encoding: b64\n    content: %s\n", scriptSlug(idx+1, sp), base64.StdEncoding.EncodeToString(content))
		}
		if len(envs) > 0 && len(scripts) > 0 {
			var envBody strings.Builder
			for _, e := range envs {
				k, v, _ := strings.Cut(e, "=")
				envBody.WriteString(k + "=" + sh.Quote(v) + "\n")
			}
			fmt.Fprintf(&b, "  - path: /var/lib/vmgen/env\n    permissions: '0600'\n    encoding: b64\n    content: %s\n", base64.StdEncoding.EncodeToString([]byte(envBody.String())))
		}
	}
	if cockpit || len(scripts) > 0 || datadisk != "" {
		b.WriteString("runcmd:\n")
		if datadisk != "" && hub == "" {
			fmt.Fprintf(&b, "  - [sh, -c, \"mkdir -p /data; chown %s: /data\"]\n", vmuser)
		}
		if hubDisk {
			b.WriteString("  - [bash, /var/lib/vmgen/hubdisk.sh]\n") // mounts the data disk, then creates .vmgen on it
		} else if hub != "" {
			b.WriteString("  - [sh, -c, \"mkdir -p /var/lib/machines/.vmgen\"]\n")
		}
		if hub != "" {
			g := os.Getgid()
			fmt.Fprintf(&b, "  - [sh, -c, \"getent group %d >/dev/null || groupadd -g %d hostgrp; usermod -g %d %s\"]\n", g, g, g, vmuser)
			if gcb := hostGitconfigB64(); gcb != "" {
				fmt.Fprintf(&b, "  - [sh, -c, \"echo %s | base64 -d > /home/%s/.gitconfig; chown %s: /home/%s/.gitconfig\"]\n", gcb, vmuser, vmuser, vmuser)
			}
		}
		if cockpit {
			b.WriteString("  - [sh, -c, \"systemctl enable --now cockpit.socket || true\"]\n")
			b.WriteString("  - [sh, -c, \"command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1 && firewall-cmd --permanent --add-service=cockpit && firewall-cmd --reload || true\"]\n")
		}
		for idx, sp := range scripts {
			slug := scriptSlug(idx+1, sp)
			fmt.Fprintf(&b, "  - [sh, -c, \"set -a; [ -f /var/lib/vmgen/env ] && . /var/lib/vmgen/env; set +a; /var/lib/vmgen/scripts/%s.sh >/var/log/vmgen-script-%s.log 2>&1; echo $? >/var/lib/vmgen/scripts/%s.exit\"]\n", slug, slug, slug)
		}
	}

	userData := filepath.Join(vmDir, "user-data")
	if err := os.WriteFile(userData, []byte(b.String()), 0o600); err != nil {
		return err
	}

	metaData := fmt.Sprintf("instance-id: %s-%d\nlocal-hostname: %s\n", name, time.Now().Unix(), name)
	metaDataPath := filepath.Join(vmDir, "meta-data")
	if err := os.WriteFile(metaDataPath, []byte(metaData), 0o600); err != nil {
		return err
	}

	seedISO := filepath.Join(vmDir, "seed.iso")
	c = exec.Command("cloud-localds", seedISO, userData, metaDataPath)
	if out, e := c.CombinedOutput(); e != nil {
		return ui.Die("cloud-localds failed: %s", strings.TrimSpace(string(out)))
	}

	m := &registry.Meta{
		Name:       name,
		Distro:     distro,
		Tag:        tag,
		URL:        url,
		Port:       port,
		VMUser:     vmuser,
		CPUs:       cpus,
		RAM:        ram,
		Size:       size,
		FwdStr:     strings.Join(fwd, " "),
		Cockpit:    boolToStr(cockpit),
		Key:        key,
		Created:    time.Now().Format("2006-01-02T15:04:05-07:00"),
		ClonedFrom: "",
		Managed:    managed,
		SpecHash:   specHash,
		Kind:       kind,
		DataDisk:   datadisk,
		Idle:       idle,
		AutoFwd:    "",
		Hub:        hub,
		NIC:        nic,
	}
	if tools != "" {
		ui.Info("ensuring shared toolchains (%s) in host store...", tools)
		_ = toolchain.Install(base, strings.Split(tools, ","), os.Stdout, os.Stderr)
		toolsDir := toolchain.ToolsDir(base)
		cacheDir := toolchain.CacheDir(base)
		_ = os.MkdirAll(toolsDir, 0o755)
		_ = toolchain.EnsureCaches(base)
		var sh = registry.Shares(base, name)
		sh = append(sh, registry.Share{Tag: "vmgen-tools", HostPath: toolsDir, GuestPath: "/opt/vmgen-tools", Mode: "ro", ReadOnly: true})
		sh = append(sh, registry.Share{Tag: "vmgen-cache", HostPath: cacheDir, GuestPath: "/var/cache/vmgen", Mode: "rw", ReadOnly: false})
		_ = registry.WriteShares(base, name, sh)
	}
	if err := registry.WriteConf(base, m, fwd); err != nil {
		return err
	}
	if err := m.Write(base); err != nil {
		return err
	}
	sshAutosync(base)

	ui.Info("booting %s", name)
	if err := vmrun.Start(base, m); err != nil {
		if b, e := os.ReadFile(filepath.Join(base, name, "vmgen.log")); e == nil {
			lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
			if len(lines) > 15 {
				lines = lines[len(lines)-15:]
			}
			fmt.Fprintln(os.Stderr, strings.Join(lines, "\n"))
		}
		return ui.Die("quickemu failed to start the VM")
	}
	started = true

	if !vmrun.WaitSSH(m) {
		keep = true
		return ui.Die("VM is up but SSH never answered. It was kept: check 'vmgen ssh %s' or %s/vmgen.log", name, vmDir)
	}
	keep = true

	sshArgs := append([]string{"-p", port, "-i", strings.TrimSuffix(key, ".pub")}, vmrun.SSHOpts...)
	sshArgs = append(sshArgs, vmuser+"@localhost", "cloud-init status --wait")
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	if err := prompt.Spin("Provisioning with cloud-init (installing packages)", func() error {
		return exec.CommandContext(ctx, "ssh", sshArgs...).Run()
	}); err != nil {
		ui.Warn("cloud-init finished with problems (the VM is usable). Details from inside the VM:")
		diagArgs := append([]string{"-p", port, "-i", strings.TrimSuffix(key, ".pub")}, vmrun.SSHOpts...)
		diagArgs = append(diagArgs, vmuser+"@localhost",
			"cloud-init status --long 2>&1 | head -20; echo \"--- log warnings/errors\"; sudo grep -hE \"WARNING|ERROR|Traceback\" /var/log/cloud-init.log 2>/dev/null | cut -c1-220 | head -15")
		dc := exec.Command("ssh", diagArgs...)
		dc.Stderr = os.Stderr
		dc.Stdout = os.Stderr
		_ = dc.Run()
	}

	if len(scripts) > 0 {
		provisionReport(port, key, vmuser)
	}

	ui.OK("%s is ready  (%s)", name, tag)
	fmt.Println()
	fmt.Printf("  ssh        vmgen ssh %s        (or: ssh -p %s %s@localhost)\n", name, port, vmuser)
	for _, f := range fwd {
		parts := strings.SplitN(f, ":", 2)
		fmt.Printf("  forward    localhost:%s  ->  VM:%s\n", parts[0], parts[1])
		if parts[1] == "9090" && cockpit {
			fmt.Printf("  cockpit    https://localhost:%s   (login: %s)\n", parts[0], vmuser)
		}
	}
	fmt.Println(passwordLine(vmpass, vmDir, pwGenerated, ui.IsTerminal()))
	fmt.Printf("  manage     vmgen ls | stop %s | start %s | rm %s\n", name, name, name)
	return nil
}

// passwordLine shows the password on a terminal only: web jobs and pipes keep their output in logs.
func passwordLine(pass, vmDir string, generated, terminal bool) string {
	if !terminal {
		return fmt.Sprintf("  password   not shown (see %s/user-data)", vmDir)
	}
	if generated {
		return fmt.Sprintf("  password   %s   (generated; also stored in %s/user-data)", pass, vmDir)
	}
	return "  password   " + pass
}

// randPW generates a random 16-character alphanumeric password, matching the bash
// randpw(): head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | cut -c1-16
func randPW() string {
	data := make([]byte, 24)
	f, e := os.Open("/dev/urandom")
	if e == nil {
		if _, e2 := f.Read(data); e2 == nil {
			f.Close()
			return filterBase64(data)
		}
		f.Close()
	}
	return ""
}

func filterBase64(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for _, r := range enc {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() >= 16 {
		return b.String()[:16]
	}
	return b.String()
}

func PortIntStr(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// scriptPrepare validates a script file (exists, readable, non-empty, text, <=100KB).
func scriptPrepare(path string) error {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return ui.Die("script not found or not readable: %s", path)
	}
	size := info.Size()
	if size == 0 {
		return ui.Die("script is empty: %s", path)
	}
	const scriptMax = 102400
	if size > scriptMax {
		return ui.Die("script too large (max %d KB): %s", scriptMax/1024, path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, byteVal := range content {
		if byteVal == 0 {
			return ui.Die("not a text script (contains NUL bytes): %s", path)
		}
	}
	return nil
}

func scriptSlug(n int, path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	var slug strings.Builder
	for _, r := range name {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			slug.WriteRune(r)
		} else {
			slug.WriteRune('-')
		}
	}
	name = strings.TrimLeft(slug.String(), "-")
	if name == "" {
		name = "script"
	}
	if len(name) > 40 {
		name = name[:40]
	}
	return fmt.Sprintf("%02d-%s", n, name)
}

// pickKey selects an SSH key: -k if given, otherwise first of ed25519/ecdsa/rsa in ~/.ssh,
// generating ed25519 if none exist.
func pickKey(key string) (string, error) {
	if key != "" {
		if _, err := os.Stat(key); err != nil {
			return "", ui.Die("ssh key not found: %s", key)
		}
		return key, nil
	}
	home, _ := os.UserHomeDir()
	for _, k := range []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub"} {
		p := filepath.Join(home, ".ssh", k)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if !ui.IsTerminal() || !prompt.Confirm("No SSH key found in ~/.ssh. Generate an ed25519 key now?") {
		return "", ui.Die("no SSH public key found (create one: ssh-keygen -t ed25519, or pass -k <file.pub>)")
	}
	_ = os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	priv := filepath.Join(home, ".ssh", "id_ed25519")
	pub := priv + ".pub"
	c := exec.Command("ssh-keygen", "-t", "ed25519", "-f", priv, "-N", "", "-q")
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		return "", ui.Die("could not generate ssh key: %s", err)
	}
	return pub, nil
}

// resolveImage resolves a distro/release or image_url to (url, tag, kind).
func resolveImage(distro, release, imageURL string) (string, string, string, error) {
	if imageURL != "" {
		return imageURL, "custom-" + strconv.FormatUint(uint64(registry.CksumStr(imageURL+"\n")), 10), "cloud", nil
	}
	switch distro {
	case "ubuntu":
		if release == "" {
			release = "24.04"
		}
		cn := release
		if regexp.MustCompile(`^[0-9]{2}\.[0-9]{2}$`).MatchString(release) {
			cn = ubuntuCodename(release)
			if cn == "" {
				return "", "", "", ui.Die("unknown ubuntu release '%s' (see: vmgen releases, or pass a codename)", release)
			}
		}
		url := fmt.Sprintf("https://cloud-images.ubuntu.com/%s/current/%s-server-cloudimg-amd64.img", cn, cn)
		return url, "ubuntu-" + cn, "cloud", nil
	case "debian":
		if release == "" {
			release = "13"
		}
		cn := release
		switch release {
		case "11":
			cn = "bullseye"
		case "12":
			cn = "bookworm"
		case "13":
			cn = "trixie"
		case "14":
			cn = "forky"
		}
		dir := fmt.Sprintf("https://cloud.debian.org/images/cloud/%s/latest/", cn)
		f, err := findFile(dir, `debian-[0-9]+-genericcloud-amd64\.qcow2`, "")
		if err != nil || f == "" {
			return "", "", "", ui.Die("no debian genericcloud image found at %s", dir)
		}
		return dir + f, "debian-" + cn, "cloud", nil
	case "fedora":
		rel := release
		flavor := "cloud"
		if isFedoraFlavor(release) {
			flavor = release
			rel = ""
		}
		if rel == "" || rel == "latest" {
			latest, err := latestFedoraRelease()
			if err != nil || latest == "" {
				return "", "", "", ui.Die("could not determine the latest fedora release")
			}
			rel = latest
		}
		return resolveFedora(flavor, rel)
	case "arch":
		if release != "" && release != "latest" {
			return "", "", "", ui.Die("arch cloud images are rolling; only 'latest' exists")
		}
		return "https://geo.mirror.pkgbuild.com/images/latest/Arch-Linux-x86_64-cloudimg.qcow2", "arch-latest", "cloud", nil
	default:
		if catalog.Has(distro) {
			if release != "" {
				return "", "", "", ui.Die("'%s' has no releases to pick: the newest is used", distro)
			}
			res, err := catalog.Resolve(distro)
			if err != nil {
				return "", "", "", err
			}
			return res.URL, res.Tag, res.Kind, nil
		}
		return "", "", "", ui.Die("unknown distro '%s' (ubuntu, debian, fedora, arch, an id from 'vmgen images', or -i <image-url>)", distro)
	}
}

func ubuntuCodename(release string) string {
	switch release {
	case "24.04":
		return "noble"
	case "22.04":
		return "jammy"
	case "20.04":
		return "focal"
	case "24.10":
		return "oracular"
	case "25.04":
		return "plucky"
	}

	out, err := exec.Command("curl", "-fsSL", "--max-time", "20", "https://changelogs.ubuntu.com/meta-release").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(string(out), "\n")
	var currentCodename string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Dist:") {
			currentCodename = strings.TrimSpace(strings.TrimPrefix(line, "Dist:"))
		} else if strings.HasPrefix(line, "Version:") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "Version:"))
			if strings.HasPrefix(v, release) {
				return currentCodename
			}
		}
	}
	return ""
}

func isFedoraFlavor(s string) bool {
	switch strings.ToLower(s) {
	case "cloud", "server", "workstation", "kde", "silverblue", "kinoite", "sway-atomic", "budgie-atomic", "cosmic-atomic",
		"security", "astronomy", "design", "games", "jam", "python-classroom", "scientific",
		"xfce", "i3", "cinnamon", "mate", "lxqt", "lxde", "soas", "budgie", "cosmic", "sway", "miraclewm":
		return true
	}
	return false
}

func resolveFedora(flavor, release string) (string, string, string, error) {
	flavor = strings.ToLower(flavor)
	if flavor == "" || flavor == "cloud" {
		dir := fmt.Sprintf("https://dl.fedoraproject.org/pub/fedora/linux/releases/%s/Cloud/x86_64/images/", release)
		f, err := findFile(dir, `Fedora-Cloud-Base[A-Za-z0-9._-]*x86_64\.qcow2`, "UKI")
		if err != nil || f == "" {
			return "", "", "", ui.Die("no fedora cloud image found at %s", dir)
		}
		return dir + f, "fedora-" + release, "cloud", nil
	}

	var subDir, pattern string
	switch flavor {
	case "workstation":
		subDir = "Workstation/x86_64/iso/"
		pattern = `Fedora-Workstation-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "kde":
		subDir = "KDE/x86_64/iso/"
		pattern = `Fedora-KDE-Desktop-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "server":
		subDir = "Server/x86_64/iso/"
		pattern = `Fedora-Server-dvd-[A-Za-z0-9._-]*x86_64\.iso`
	case "silverblue":
		subDir = "Silverblue/x86_64/iso/"
		pattern = `Fedora-Silverblue-Installer-[A-Za-z0-9._-]*x86_64\.iso`
	case "kinoite":
		subDir = "Kinoite/x86_64/iso/"
		pattern = `Fedora-Kinoite-Installer-[A-Za-z0-9._-]*x86_64\.iso`
	case "sway-atomic":
		subDir = "Sway-Atomic/x86_64/iso/"
		pattern = `Fedora-Sway_Atomic-Installer-[A-Za-z0-9._-]*x86_64\.iso`
	case "budgie-atomic":
		subDir = "Budgie-Atomic/x86_64/iso/"
		pattern = `Fedora-Budgie_Atomic-Installer-[A-Za-z0-9._-]*x86_64\.iso`
	case "cosmic-atomic":
		subDir = "COSMIC-Atomic/x86_64/iso/"
		pattern = `Fedora-COSMIC_Atomic-Installer-[A-Za-z0-9._-]*x86_64\.iso`
	case "security":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Security-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "astronomy":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Astronomy_KDE-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "design":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Design_suite-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "games":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Games-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "jam":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Jam_KDE-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "python-classroom":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Python-Classroom-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "scientific":
		subDir = "Labs/x86_64/iso/"
		pattern = `Fedora-Scientific_KDE-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "xfce":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-Xfce-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "i3":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-i3-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "cinnamon":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-Cinnamon-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "mate":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-MATE_Compiz-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "lxqt":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-LXQt-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "lxde":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-LXDE-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "soas":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-SoaS-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "budgie":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-Budgie-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "cosmic":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-COSMIC-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "sway":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-Sway-Live-[A-Za-z0-9._-]*x86_64\.iso`
	case "miraclewm":
		subDir = "Spins/x86_64/iso/"
		pattern = `Fedora-MiracleWM-Live-[A-Za-z0-9._-]*x86_64\.iso`
	default:
		return "", "", "", ui.Die("unknown fedora flavor %q", flavor)
	}

	dir := fmt.Sprintf("https://dl.fedoraproject.org/pub/fedora/linux/releases/%s/%s", release, subDir)
	f, err := findFile(dir, pattern, "")
	if err != nil || f == "" {
		return "", "", "", ui.Die("no fedora %s image found at %s", flavor, dir)
	}
	return dir + f, fmt.Sprintf("fedora-%s-%s", flavor, release), "iso", nil
}

func latestFedoraRelease() (string, error) {
	out, err := exec.Command("curl", "-fsSL", "--max-time", "20", "https://dl.fedoraproject.org/pub/fedora/linux/releases/").Output()
	if err != nil {
		return "", err
	}
	re := regexp.MustCompile(`href="([0-9]+)/"`)
	var releases []int
	for _, m := range re.FindAllStringSubmatch(string(out), -1) {
		if n, e := strconv.Atoi(m[1]); e == nil && n >= 39 {
			releases = append(releases, n)
		}
	}
	if len(releases) == 0 {
		return "", nil
	}
	max := releases[0]
	for _, n := range releases[1:] {
		if n > max {
			max = n
		}
	}
	return strconv.Itoa(max), nil
}

func findFile(dirURL, pattern, exclude string) (string, error) {
	out, err := exec.Command("curl", "-fsSL", "--max-time", "20", dirURL).Output()
	if err != nil {
		return "", err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	var reEx *regexp.Regexp
	if exclude != "" {
		reEx, _ = regexp.Compile(exclude)
	}

	rawMatches := re.FindAllString(string(out), -1)
	var matches []string
	seen := make(map[string]bool)
	for _, m := range rawMatches {
		if reEx != nil && reEx.MatchString(m) {
			continue
		}
		if !seen[m] {
			seen[m] = true
			matches = append(matches, m)
		}
	}
	if len(matches) == 0 {
		return "", nil
	}
	sort.SliceStable(matches, func(i, j int) bool { return verLess(matches[i], matches[j]) }) // sort -V
	return matches[len(matches)-1], nil
}

func boolToStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func hostGitconfigB64() string {
	return hub.HostGitConfigB64()
}

func bytesHasPrefix(haystack, needle []byte) bool {
	if len(haystack) < len(needle) {
		return false
	}
	for i := range needle {
		if haystack[i] != needle[i] {
			return false
		}
	}
	return true
}

func provisionReport(port, key, vmuser string) {
	sshArgs := append([]string{"-p", port, "-i", strings.TrimSuffix(key, ".pub")}, vmrun.SSHOpts...)
	sshArgs = append(sshArgs, "-o", "BatchMode=yes", vmuser+"@localhost",
		"cd /var/lib/vmgen/scripts 2>/dev/null && for f in *.exit; do [ -e \"$f\" ] && echo \"${f%.exit} $(cat \"$f\")\"; done")
	out, _ := exec.Command("ssh", sshArgs...).Output()
	if len(out) == 0 {
		ui.Warn("could not read the provisioning scripts' status (see /var/log/vmgen-script-*.log in the VM)")
		return
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		slug := parts[0]
		code := parts[1]
		if code == "0" {
			ui.OK("script %s finished   (log: /var/log/vmgen-script-%s.log in the VM)", slug, slug)
		} else {
			ui.Warn("script %s failed (exit %s). Last lines of its log:", slug, code)
			sshArgs2 := append([]string{"-p", port, "-i", strings.TrimSuffix(key, ".pub")}, vmrun.SSHOpts...)
			sshArgs2 = append(sshArgs2, vmuser+"@localhost", fmt.Sprintf("tail -n 15 /var/log/vmgen-script-%s.log", slug))
			if out2, e := exec.Command("ssh", sshArgs2...).Output(); e == nil {
				for _, l := range strings.Split(strings.TrimSpace(string(out2)), "\n") {
					ui.Warn("    %s", l)
				}
			}
		}
	}
}

// createNeedsValue lists the options that take a value (bash: need $#).
var createNeedsValue = map[string]bool{"-d": true, "--distro": true, "-R": true, "--release": true, "-i": true, "--image-url": true, "-n": true, "--name": true, "-s": true, "--size": true, "-r": true, "--ram": true, "-c": true, "--cpus": true, "-p": true, "--port": true, "-f": true, "--forward": true, "-u": true, "--user": true, "-P": true, "--password": true, "-k": true, "--ssh-key": true, "-e": true, "--packages": true, "-S": true, "--script": true, "--env": true, "--managed": true, "--spec-hash": true, "--data-disk": true, "--idle": true, "--nic": true, "--dotfiles": true, "-t": true, "--tools": true}

func printPlan(name, tag, kind, size, ram, cpus, port, vmuser, key, dots string, fwd []string, cockpit bool, extra string, scripts []string) {
	pf := "none"
	if len(fwd) > 0 {
		pf = strings.Join(fwd, " ")
	}
	home, _ := os.UserHomeDir()
	if home != "" && strings.HasPrefix(key, home) {
		key = "~" + strings.TrimPrefix(key, home)
	}
	if dots == "" {
		dots = "none"
	}
	ck, pk := "no", "git curl htop rsync zsh"
	if cockpit {
		ck, pk = "yes", pk+" cockpit"
	}
	if extra != "" {
		pk += " " + extra
	}
	sc := "none"
	if len(scripts) > 0 {
		sc = ""
		for _, x := range scripts {
			sc += filepath.Base(x) + " "
		}
	}
	rows := [][2]string{
		{"Name", name}, {"Image", tag},
		{"Resources", fmt.Sprintf("%s CPU / %s RAM / %s disk", cpus, ram, size)},
		{"User", vmuser}, {"Shell", "zsh + Starship"}, {"Dotfiles", dots},
		{"SSH", fmt.Sprintf("localhost:%s  (key: %s)", port, key)},
		{"Forwards", pf}, {"Cockpit", ck}, {"Packages", pk}, {"Scripts", sc},
	}
	for _, r := range rows {
		fmt.Printf("%-10s %s\n", r[0], r[1])
	}
}

func createNoInit(base, name, distro, tag, kind, size, ram, cpus, port, url string, fwd []string, extra string, scripts []string, managed, specHash, nic string, standalone bool) error {
	imgDir := filepath.Join(base, ".images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		return err
	}

	vmDir := filepath.Join(base, name)
	if err := os.Mkdir(vmDir, 0o700); err != nil {
		return err
	}

	started, keep := false, false
	defer func() {
		if keep {
			return
		}
		if started {
			vmrun.Kill(base, name)
		}
		os.RemoveAll(vmDir)
		for _, ext := range []string{".conf", ".sh", ".ports", ".meta", ".shares"} {
			os.Remove(filepath.Join(base, name+ext))
		}
		fmt.Fprintf(os.Stderr, "cleaned up partial VM '%s'\n", name)
	}()

	var isofile string
	installed := ""
	disk := filepath.Join(vmDir, "disk.qcow2")

	if kind == "iso" {
		isofile = filepath.Base(url)
		installed = "0"
		img := filepath.Join(imgDir, isofile)
		imgPart := img + ".part"
		if _, err := os.Stat(img); err != nil {
			ui.Info("downloading %s", url)
			c := exec.Command("wget", "-q", "--show-progress", "-O", imgPart, url)
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			if err := c.Run(); err != nil {
				os.Remove(imgPart)
				return ui.Die("download failed: %s", url)
			}
			if err := os.Rename(imgPart, img); err != nil {
				return err
			}
		} else {
			ui.Info("using cached image %s", isofile)
		}
		if err := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", disk, size).Run(); err != nil {
			return ui.Die("could not create the %s disk", size)
		}
	} else if kind == "quickget" {
		installed = "0"
		entry, _ := catalog.Resolve(distro)
		var qgOS, qgRel, qgEd string
		if entry != nil {
			qgOS, qgRel, qgEd = entry.OS, entry.Release, entry.Edition
		}
		if err := quickgetImport(base, name, qgOS, qgRel, qgEd); err != nil {
			return err
		}
	} else {
		// disk
		img := filepath.Join(imgDir, tag+".qcow2")
		imgPart := img + ".part"
		if _, err := os.Stat(img); err != nil {
			ui.Info("downloading %s", url)
			c := exec.Command("wget", "-q", "--show-progress", "-O", imgPart, url)
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			if err := c.Run(); err != nil {
				os.Remove(imgPart)
				return ui.Die("download failed: %s", url)
			}
			c = exec.Command("qemu-img", "info", imgPart)
			if err := c.Run(); err != nil {
				os.Remove(imgPart)
				return ui.Die("downloaded file is not a valid disk image")
			}
			if err := os.Rename(imgPart, img); err != nil {
				return err
			}
		} else {
			ui.Info("using cached image %s", tag+".qcow2")
		}

		if standalone {
			if err := prompt.Spin(fmt.Sprintf("Preparing %s standalone disk", size), func() error {
				if e := exec.Command("cp", "--reflink=auto", img, disk).Run(); e != nil {
					return e
				}
				return exec.Command("qemu-img", "resize", "-q", disk, size).Run()
			}); err != nil {
				return ui.Die("disk preparation failed (is %s smaller than the image?)", size)
			}
		} else {
			if err := prompt.Spin(fmt.Sprintf("Preparing %s disk (thin CoW)", size), func() error {
				relBacking, err := filepath.Rel(vmDir, img)
				backingPath := relBacking
				if err != nil || strings.HasPrefix(backingPath, "../..") {
					backingPath = img
				}
				c := exec.Command("qemu-img", "create", "-f", "qcow2", "-b", backingPath, "-F", "qcow2", disk, size)
				if out, e := c.CombinedOutput(); e != nil {
					return fmt.Errorf("%v: %s", e, strings.TrimSpace(string(out)))
				}
				return nil
			}); err != nil {
				return ui.Die("disk preparation failed: %v", err)
			}
		}
	}

	m := &registry.Meta{
		Name:       name,
		Distro:     distro,
		Tag:        tag,
		URL:        url,
		Port:       port,
		VMUser:     "",
		CPUs:       cpus,
		RAM:        ram,
		Size:       size,
		FwdStr:     strings.Join(fwd, " "),
		Cockpit:    "0",
		Key:        "",
		Created:    time.Now().Format("2006-01-02T15:04:05-07:00"),
		ClonedFrom: "",
		Managed:    managed,
		SpecHash:   specHash,
		Kind:       kind,
		IsoFile:    isofile,
		Installed:  installed,
		DataDisk:   "",
		Idle:       "",
		AutoFwd:    "",
		Hub:        "",
		NIC:        nic,
	}

	if err := registry.WriteConf(base, m, fwd); err != nil {
		return err
	}
	if err := m.Write(base); err != nil {
		return err
	}
	sshAutosync(base)

	ui.Info("booting %s", name)
	if err := vmrun.Start(base, m); err != nil {
		if b, e := os.ReadFile(filepath.Join(base, name, "vmgen.log")); e == nil {
			lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
			if len(lines) > 15 {
				lines = lines[len(lines)-15:]
			}
			fmt.Fprintln(os.Stderr, strings.Join(lines, "\n"))
		}
		return ui.Die("quickemu failed to start the VM")
	}
	started = true
	keep = true

	ui.OK("%s is running  (%s, no cloud-init)", name, tag)
	fmt.Println()
	if kind == "iso" || kind == "quickget" {
		fmt.Println("  next       open the console (web UI: 'vmgen serve' -> " + name + " -> Console) and run the installer")
		fmt.Println("  when done  vmgen eject " + name + "        (detaches the ISO; then: vmgen start " + name + ")")
	} else {
		fmt.Println("  login      with the account the image ships with; use the web console")
	}
	for _, f := range fwd {
		parts := strings.Split(f, ":")
		if len(parts) == 2 {
			fmt.Printf("  forward    localhost:%s  ->  VM:%s\n", parts[0], parts[1])
		}
	}
	fmt.Printf("  ssh        port %s is forwarded to the VM's port 22; enable sshd inside it if you want ssh\n", port)
	return nil
}

func quickgetImport(base, name, qgOS, qgRelease, qgEdition string) error {
	if _, err := exec.LookPath("quickget"); err != nil {
		return ui.Die("quickget not found (it ships with quickemu)")
	}
	stage := filepath.Join(base, ".quickget-"+name)
	_ = os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	ui.Info("downloading with quickget: %s %s %s (can be several GB; not cached between VMs)", qgOS, qgRelease, qgEdition)
	args := []string{qgOS, qgRelease}
	if qgEdition != "" {
		args = append(args, qgEdition)
	}
	cmd := exec.Command("quickget", args...)
	cmd.Dir = stage
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return ui.Die("quickget failed: %v", err)
	}

	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	var confFile string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
			confFile = filepath.Join(stage, e.Name())
			break
		}
	}
	if confFile == "" {
		return ui.Die("quickget produced no configuration")
	}

	stem := strings.TrimSuffix(filepath.Base(confFile), ".conf")
	stemDir := filepath.Join(stage, stem)
	if st, err := os.Stat(stemDir); err != nil || !st.IsDir() {
		return ui.Die("quickget produced no folder named %s", stem)
	}

	targetVMDir := filepath.Join(base, name)
	_ = os.RemoveAll(targetVMDir)
	if err := os.Rename(stemDir, targetVMDir); err != nil {
		return err
	}

	confData, err := os.ReadFile(confFile)
	if err != nil {
		return err
	}
	replaced := strings.ReplaceAll(string(confData), `"`+stem+`/`, `"`+name+`/`)
	return os.WriteFile(filepath.Join(targetVMDir, "base.conf"), []byte(replaced), 0o644)
}
