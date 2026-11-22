package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
)

// space backup | backups | restore | resume | autostart: keep a workspace's machine safe, and bring workspaces back up.

const machinesRoot = "/var/lib/machines"

var backupNameRE = regexp.MustCompile(`^(.+)-([0-9]{8}-[0-9]{6})$`)

// BackupDir is where workspace backups live.
func BackupDir(base string) string { return filepath.Join(base, ".backups") }

// dirSize adds up the sizes of the files under a folder.
func backupSize(dir string) int64 {
	var n int64
	_ = filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			n += fi.Size()
		}
		return nil
	})
	return n
}

// humanSize prints a size the way du -h does (4.0K, 1.2M).
func humanSize(n int64) string {
	const k = 1024.0
	f := float64(n)
	for _, u := range []string{"B", "K", "M", "G", "T"} {
		if f < k || u == "T" {
			if u == "B" {
				return fmt.Sprintf("%d", n)
			}
			return fmt.Sprintf("%.1f%s", f, u)
		}
		f /= k
	}
	return fmt.Sprint(n)
}

func spaceBackup(base, name string) error {
	sp, err := space.Load(base, name)
	if err != nil {
		return ui.Die("no such space '%s'", name)
	}
	h, m := sp.Hub, sp.Machine
	d := filepath.Join(BackupDir(base), name+"-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(d, 0o755); err != nil {
		return ui.Die("cannot create %s: %v", d, err)
	}
	was := space.MachineState(base, h, m) == "running"
	if was {
		ui.Info("stopping %s for a consistent copy", m)
		if c, e := space.HubSudo(base, h, false, "machinectl", "poweroff", m); e == nil {
			_ = c.Run()
		}
		for i := 0; i < 40 && space.MachineState(base, h, m) == "running"; i++ {
			time.Sleep(time.Second)
		}
		if space.MachineState(base, h, m) == "running" {
			ui.Warn("%s is still running after 40 s; the copy may not be consistent", m)
		}
	}
	fail := func(msg string) error {
		_ = os.RemoveAll(d)
		if was {
			_, _ = startSpace(sp)
		}
		return ui.Die("%s", msg)
	}
	ui.Info("saving the machine to %s", d)
	tarName, comp := "root.tar", ""
	if p, e := exec.LookPath("zstd"); e == nil {
		tarName, comp = "root.tar.zst", p
	}
	exp, err := space.HubSudo(base, h, false, "machinectl", "export-tar", m, "-")
	if err != nil {
		return fail("the backup failed")
	}
	out, err := os.Create(filepath.Join(d, tarName))
	if err != nil {
		return fail("the backup failed")
	}
	pipe, err := exp.StdoutPipe()
	if err != nil {
		out.Close()
		return fail("the backup failed")
	}
	exp.Stderr = os.Stderr
	var zc *exec.Cmd
	if comp != "" {
		zc = exec.Command(comp, "-q", "-T0")
		zc.Stdin, zc.Stdout, zc.Stderr = pipe, out, os.Stderr
		if err := zc.Start(); err != nil {
			out.Close()
			return fail("the backup failed")
		}
	}
	if err := exp.Start(); err != nil {
		if zc != nil && zc.Process != nil {
			_ = zc.Process.Kill() // it waits for input that will never come
			_ = zc.Wait()
		}
		out.Close()
		return fail("the backup failed")
	}
	var cerr error
	if zc != nil {
		cerr = zc.Wait()
	} else {
		_, cerr = io.Copy(out, pipe)
	}
	eerr := exp.Wait()
	out.Close()
	if cerr != nil || eerr != nil {
		return fail("the backup failed")
	}
	if b, e := os.ReadFile(filepath.Join(space.Dir(base), name+".env")); e == nil {
		_ = os.WriteFile(filepath.Join(d, "space.env"), b, 0o644)
	}
	grab := func(file, remote string) {
		if c, e := space.HubSudo(base, h, false, "sh", "-c", remote); e == nil {
			if b, e := c.Output(); e == nil && len(b) > 0 {
				_ = os.WriteFile(filepath.Join(d, file), b, 0o644)
			}
		}
	}
	grab("nspawn", "cat /etc/systemd/nspawn/"+m+".nspawn 2>/dev/null")
	grab("machine.env", "cat "+machinesRoot+"/.vmgen/"+m+".env 2>/dev/null")
	grab("services.tar", "tar -C "+machinesRoot+"/.vmgen/svc -cf - "+sh.Quote(name)+" 2>/dev/null")
	if was {
		if _, e := startSpace(sp); e != nil {
			ui.Warn("could not start %s again", name)
		}
	}
	ui.OK("backup of %s: %s  (%s). Restore: vmgen space restore %s", name, d, humanSize(backupSize(d)), filepath.Base(d))
	return nil
}

// spaceBackups lists the backup folders (newest last).
func spaceBackups(base string) []string {
	ents, _ := os.ReadDir(BackupDir(base))
	var out []string
	for _, e := range ents {
		if _, err := os.Stat(filepath.Join(BackupDir(base), e.Name(), "space.env")); err == nil && e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func spaceRestore(base string, args []string) error {
	if len(args) == 0 {
		return ui.Die("usage: vmgen space restore BACKUP-FOLDER   (made by: vmgen space backup NAME)")
	}
	d := args[0]
	if !strings.Contains(d, "/") { // a bare name from `space backups`
		d = filepath.Join(BackupDir(base), d)
	}
	if len(args) > 1 && args[1] == "-n" {
		return ui.Die("restoring under another name is not supported yet (the machine name is part of its settings); remove the old space first")
	}
	_, e1 := os.Stat(filepath.Join(d, "space.env"))
	_, e2 := os.Stat(filepath.Join(d, "nspawn"))
	if e1 != nil || e2 != nil {
		return ui.Die("usage: vmgen space restore BACKUP-FOLDER   (made by: vmgen space backup NAME)")
	}
	b, _ := os.ReadFile(filepath.Join(d, "space.env"))
	var h, mach string
	for _, l := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(l, "machine="):
			mach = strings.TrimPrefix(l, "machine=")
		case strings.HasPrefix(l, "hub="):
			h = strings.TrimPrefix(l, "hub=")
		}
	}
	n := strings.TrimPrefix(mach, "sp-")
	if mach == "" || n == "" || h == "" {
		return ui.Die("%s is not a complete backup (space.env lacks hub or machine)", d)
	}
	if err := checkBackupIdentity(h, mach); err != nil {
		return ui.Die("%s is not a usable backup: %v", d, err)
	}
	if space.Exists(base, n) {
		return ui.Die("space '%s' exists: remove it first (vmgen space rm %s)", n, n)
	}
	ui.Info("restoring %s into %s", mach, h)
	imp, err := space.HubSudo(base, h, false, "machinectl", "import-tar", "-", mach)
	if err != nil {
		return ui.Die("import failed")
	}
	imp.Stdout, imp.Stderr = os.Stdout, os.Stderr
	if zst := filepath.Join(d, "root.tar.zst"); fileExists2(zst) {
		zc := exec.Command("zstd", "-dcq", zst)
		pr, perr := zc.StdoutPipe()
		if perr != nil {
			return ui.Die("import failed")
		}
		imp.Stdin = pr
		if err := zc.Start(); err != nil {
			return ui.Die("import failed (is zstd installed?)")
		}
		if err := imp.Run(); err != nil {
			_ = zc.Wait()
			return ui.Die("import failed")
		}
		_ = zc.Wait()
	} else {
		f, err := os.Open(filepath.Join(d, "root.tar"))
		if err != nil {
			return ui.Die("import failed: no root.tar in %s", d)
		}
		defer f.Close()
		imp.Stdin = f
		if err := imp.Run(); err != nil {
			return ui.Die("import failed")
		}
	}
	feed := func(file, remote string) {
		f, err := os.Open(filepath.Join(d, file))
		if err != nil {
			return
		}
		defer f.Close()
		if c, e := space.HubSSH(base, h, false, remote); e == nil {
			c.Stdin = f
			_ = c.Run()
		}
	}
	feed("nspawn", "sudo tee /etc/systemd/nspawn/"+mach+".nspawn >/dev/null")
	feed("machine.env", "sudo mkdir -p "+machinesRoot+"/.vmgen && sudo tee "+machinesRoot+"/.vmgen/"+mach+".env >/dev/null")
	feed("services.tar", "sudo mkdir -p "+machinesRoot+"/.vmgen/svc && sudo tar -C "+machinesRoot+"/.vmgen/svc -xf -")
	if err := os.MkdirAll(space.Dir(base), 0o755); err != nil {
		return ui.Die("%v", err)
	}
	if f, err := os.OpenFile(filepath.Join(space.Dir(base), n+".env"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err != nil {
		return ui.Die("%v", err) // also when another run restored or created it meanwhile: never overwrite
	} else {
		_, werr := f.Write(b)
		if cerr := f.Close(); werr != nil || cerr != nil {
			return ui.Die("could not write the space record")
		}
	}
	ui.OK("space %s restored:  vmgen space open %s", n, n)
	return nil
}

func fileExists2(p string) bool { _, err := os.Stat(p); return err == nil }

func spaceResume(base string, args []string) error {
	only := ""
	if len(args) > 0 {
		only = args[0]
	}
	cnt := 0
	for _, n := range space.Names(base) {
		if only != "" && only != n {
			continue
		}
		sp, err := space.Load(base, n)
		if err != nil || (only == "" && sp.Autostart != "1") {
			continue
		}
		ui.Info("resuming %s", n)
		if _, err := startSpace(sp); err != nil {
			ui.Warn("%s could not be resumed", n)
			continue
		}
		cnt++
	}
	if cnt > 0 {
		ui.OK("%d space(s) resumed", cnt)
	} else {
		ui.Info("nothing to resume (mark spaces with: vmgen space autostart NAME on)")
	}
	return nil
}

func spaceAutostart(base string, args []string) error {
	name, mode := "", "on"
	for _, a := range args {
		if a == "on" || a == "off" {
			mode = a
		} else if name == "" {
			name = a
		}
	}
	n, err := resolveSpaceName(base, name, "autostart")
	if err != nil {
		return err
	}
	switch mode {
	case "on":
		if err := space.SetKey(base, n, "autostart", "1"); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("%s will be started by 'vmgen space resume' (and when the web UI starts)", n)
	default:
		if err := space.SetKey(base, n, "autostart", ""); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("%s will not be started automatically", n)
	}
	return nil
}

// cmdSpacePlus routes the subcommands in this file; ok says whether sub was one of them.
func cmdSpacePlus(sub string, args []string) (bool, error) {
	base := registry.Base()
	switch sub {
	case "backup":
		n, err := resolveSpaceName(base, firstArg(args), "back up")
		if err != nil {
			return true, err
		}
		return true, spaceBackup(base, n)
	case "backups":
		for _, b := range spaceBackups(base) {
			fmt.Printf("%s  %s\n", b, humanSize(backupSize(filepath.Join(BackupDir(base), b))))
		}
		return true, nil
	case "restore":
		return true, spaceRestore(base, args)
	case "resume":
		return true, spaceResume(base, args)
	case "autostart":
		return true, spaceAutostart(base, args)
	}
	return false, nil
}

func firstArg(a []string) string {
	if len(a) > 0 {
		return a[0]
	}
	return ""
}

var (
	backupMachineRe = regexp.MustCompile(`^sp-[a-z0-9][a-z0-9-]{0,24}$`)
	backupHubRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

// checkBackupIdentity validates the hub and machine names read from a backup folder before they are
// used in paths and shell commands on the hub (a backup folder can come from anywhere).
func checkBackupIdentity(hub, machine string) error {
	if !backupHubRe.MatchString(hub) {
		return fmt.Errorf("bad hub name %q", hub)
	}
	if !backupMachineRe.MatchString(machine) {
		return fmt.Errorf("bad machine name %q", machine)
	}
	return nil
}
