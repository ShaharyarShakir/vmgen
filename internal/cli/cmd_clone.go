package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var hostnameLine = regexp.MustCompile(`(?m)^hostname: .*$`)

func copyFile(src, dst string) error {
	c := exec.Command("cp", "--reflink=auto", src, dst)
	return c.Run()
}

// vmgen clone [--thin] [--start] [-y] SRC [DST]
func cmdClone(args []string) (err error) {
	yes, start, thin := false, false, false
	var pos []string
	for _, a := range args {
		switch {
		case a == "--start":
			start = true
		case a == "--thin":
			thin = true
		case a == "-y" || a == "--yes":
			yes = true
		case strings.HasPrefix(a, "-"):
			return ui.Die("unknown option: %s", a)
		default:
			pos = append(pos, a)
		}
	}
	base := registry.Base()
	src, err := pickVM(base, at(pos, 0), "any", "use")
	if err != nil {
		return err
	}
	if err := vmrun.EnsureStopped(base, src, yes); err != nil {
		return err
	}
	m, err := registry.Load(base, src)
	if err != nil {
		return err
	}
	srcDisk := filepath.Join(base, src, "disk.qcow2")
	if m.Kind == "quickget" {
		return ui.Die("cloning Windows/macOS (quickget) VMs is not supported: their TPM and firmware state would not carry over. Snapshot it instead.")
	}
	if _, e := os.Stat(srcDisk); e != nil {
		return ui.Die("%s is missing its disk", src)
	}
	srcUD := filepath.Join(base, src, "user-data")
	if m.Kind == "cloud" {
		if _, e := os.Stat(srcUD); e != nil {
			return ui.Die("%s is missing its user-data", src)
		}
	}
	dst := at(pos, 1)
	if dst == "" {
		if !ui.IsTerminal() {
			return ui.Die("usage: vmgen clone [--thin] [--start] [-y] SRC [DST]")
		}
		def := src + "-clone"
		if registry.NameError(base, def) != "" {
			def = registry.SuggestName(base, src+"-clone")
		}
		for {
			dst = prompt.Input("Name for the clone", def)
			e := registry.NameError(base, dst)
			if e == "" {
				break
			}
			ui.Warn("%s", e)
		}
	}
	if e := registry.NameError(base, dst); e != "" {
		return ui.Die("clone name: %s", e)
	}
	nixenv.Ensure()

	// the clone keeps the source's settings but gets its own name, ssh port and host ports
	n := *m
	n.Name, n.ClonedFrom, n.Managed, n.SpecHash = dst, src, "", ""
	n.Created = time.Now().Format("2006-01-02T15:04:05-07:00")
	n.Port = strconv.Itoa(registry.PickPort(base, dst))
	used := map[int]bool{n.PortInt(): true}
	for _, c := range registry.ClaimedPorts(base) {
		used[c] = true
	}
	var newFwd []string
	for _, f := range m.Forwards() {
		h, g, _ := strings.Cut(f, ":")
		hp, _ := strconv.Atoi(h)
		for used[hp] || registry.Listening(hp) {
			hp++
		}
		used[hp] = true
		newFwd = append(newFwd, fmt.Sprintf("%d:%s", hp, g[strings.LastIndex(g, ":")+1:]))
	}
	n.FwdStr = strings.Join(newFwd, " ")

	dir := filepath.Join(base, dst)
	keep := false
	defer func() { // a failed clone leaves nothing behind
		if !keep {
			os.RemoveAll(dir)
			for _, ext := range []string{".conf", ".meta"} {
				os.Remove(filepath.Join(base, dst+ext))
			}
		}
	}()
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	os.Chmod(dir, 0o700)
	if thin {
		ui.Info("Creating thin clone overlay from %s ...", src)
		relBacking, err := filepath.Rel(dir, srcDisk)
		backingPath := relBacking
		if err != nil || strings.HasPrefix(backingPath, "../..") {
			backingPath = srcDisk
		}
		c := exec.Command("qemu-img", "create", "-f", "qcow2", "-b", backingPath, "-F", "qcow2", filepath.Join(dir, "disk.qcow2"))
		if out, err := c.CombinedOutput(); err != nil {
			return ui.Die("thin disk overlay failed: %s", strings.TrimSpace(string(out)))
		}
	} else {
		ui.Info("Copying %s's disk ...", src)
		if copyFile(srcDisk, filepath.Join(dir, "disk.qcow2")) != nil {
			return ui.Die("disk copy failed")
		}
	}
	if m.DataDisk != "" {
		if thin {
			ui.Info("Creating thin data disk overlay from %s ...", src)
			srcData := filepath.Join(base, src, "data.qcow2")
			relData, err := filepath.Rel(dir, srcData)
			backingData := relData
			if err != nil || strings.HasPrefix(backingData, "../..") {
				backingData = srcData
			}
			c := exec.Command("qemu-img", "create", "-f", "qcow2", "-b", backingData, "-F", "qcow2", filepath.Join(dir, "data.qcow2"))
			if out, err := c.CombinedOutput(); err != nil {
				return ui.Die("thin data disk overlay failed: %s", strings.TrimSpace(string(out)))
			}
		} else {
			ui.Info("Copying %s's data disk ...", src)
			if copyFile(filepath.Join(base, src, "data.qcow2"), filepath.Join(dir, "data.qcow2")) != nil {
				return ui.Die("data disk copy failed")
			}
		}
	}
	if m.Kind != "cloud" {
		if err := registry.WriteConf(base, &n, newFwd); err != nil {
			return err
		}
		if err := n.Write(base); err != nil {
			return err
		}
		sshAutosync(base)
		keep = true
		ui.OK("cloned %s -> %s  (no cloud-init: start it with: vmgen start %s)", src, dst, dst)
		return nil
	}
	ud, err := os.ReadFile(srcUD)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "user-data"), []byte(hostnameLine.ReplaceAllString(string(ud), "hostname: "+dst)), 0o600); err != nil {
		return err
	}
	// a new instance-id makes cloud-init treat the first boot as a new machine (hostname, ssh host keys)
	meta := fmt.Sprintf("instance-id: %s-%d\nlocal-hostname: %s\n", dst, time.Now().Unix(), dst)
	if err := os.WriteFile(filepath.Join(dir, "meta-data"), []byte(meta), 0o644); err != nil {
		return err
	}
	if out, e := exec.Command("cloud-localds", filepath.Join(dir, "seed.iso"), filepath.Join(dir, "user-data"), filepath.Join(dir, "meta-data")).CombinedOutput(); e != nil {
		return ui.Die("cloud-localds failed: %s", strings.TrimSpace(string(out)))
	}
	if err := registry.WriteConf(base, &n, newFwd); err != nil {
		return err
	}
	if err := n.Write(base); err != nil {
		return err
	}
	sshAutosync(base)
	keep = true

	ui.OK("cloned %s -> %s", src, dst)
	if start || (ui.IsTerminal() && !yes && prompt.Confirm("Start "+dst+" now?")) {
		if err := cmdStart([]string{dst}); err != nil {
			return ui.Die("quickemu failed to start %s", dst)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
		defer cancel()
		a := append([]string{"-p", n.Port, "-i", n.KeyPath()}, vmrun.SSHOpts...)
		a = append(a, n.VMUser+"@localhost", "cloud-init status --wait")
		ui.Info("Provisioning with cloud-init (installing packages) ...")
		if exec.CommandContext(ctx, "ssh", a...).Run() != nil {
			ui.Warn("cloud-init finished with warnings (the clone is usable)")
		}
		ui.OK("%s is up", dst)
	}
	fmt.Println()
	fmt.Printf("  ssh        vmgen ssh %s        (or: ssh -p %s %s@localhost)\n", dst, n.Port, n.VMUser)
	for _, f := range newFwd {
		h, g, _ := strings.Cut(f, ":")
		fmt.Printf("  forward    localhost:%s  ->  VM:%s\n", h, g)
		if g == "9090" && n.Cockpit != "" && n.Cockpit != "0" {
			fmt.Printf("  cockpit    https://localhost:%s   (login: %s)\n", h, n.VMUser)
		}
	}
	fmt.Printf("  note       same user, password and key as %s; host ports shifted so both can run\n", src)
	return nil
}
