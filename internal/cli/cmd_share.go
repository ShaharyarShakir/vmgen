package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

var (
	shareTagRE   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)
	guestPathRE  = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
	tagCleanRE   = regexp.MustCompile(`[^A-Za-z0-9_-]`)
	badGuestRoot = regexp.MustCompile(`^(/|/bin.*|/boot.*|/dev.*|/etc.*|/lib.*|/proc.*|/root.*|/run.*|/sbin.*|/sys.*|/usr.*|/var/lib.*|/home|/home/)$`)
)

func shareTagFor(base, vm, dir string) string {
	t0 := strings.Trim(tagCleanRE.ReplaceAllString(filepath.Base(dir), "-"), "-")
	if len(t0) > 28 {
		t0 = t0[:28]
	}
	if t0 == "" {
		t0 = "share"
	}
	t := t0
	for i := 2; ; i++ {
		taken := false
		for _, s := range registry.Shares(base, vm) {
			if s.Tag == t {
				taken = true
			}
		}
		if !taken {
			return t
		}
		t = fmt.Sprintf("%s-%d", t0, i)
	}
}

func shareGuestErr(g string) string {
	if !guestPathRE.MatchString(g) {
		return "use an absolute path with letters, digits, . _ - /"
	}
	if badGuestRoot.MatchString(g) {
		return "refusing to mount over " + g
	}
	return ""
}

// vmgen share add|ls|rm ...
func cmdShare(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	base := registry.Base()
	switch sub {
	case "add":
		return shareAdd(base, args)
	case "rm", "remove", "delete":
		return shareRm(base, args)
	case "ls", "list":
		return shareLs(base, args)
	case "-h", "--help":
		fmt.Println("usage: vmgen share add [VM] HOSTDIR [GUESTPATH] [--ro] [--restart]")
		fmt.Println("       vmgen share rm [VM] TAG")
		fmt.Println("       vmgen share ls [VM]")
		return nil
	}
	return ui.Die("usage: vmgen share add|ls|rm ...")
}

const shareAddUsage = "usage: vmgen share add [VM] HOSTDIR [GUESTPATH] [--ro|--raw] [--tag TAG] [--restart]"

func shareAdd(base string, args []string) error {
	var pos []string
	mode, stag, restart := "rw", "", false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--ro" || a == "--readonly":
			mode = "ro"
		case a == "--raw":
			mode = "raw"
		case a == "--restart":
			restart = true
		case a == "--tag":
			if i+1 >= len(args) {
				return ui.Die("--tag needs a value")
			}
			i++
			stag = args[i]
		case a == "-h" || a == "--help":
			fmt.Println(shareAddUsage)
			return nil
		case strings.HasPrefix(a, "-"):
			return ui.Die("unknown option: %s", a)
		default:
			pos = append(pos, a)
		}
	}
	vm := ""
	isDir := func(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }
	switch {
	case len(pos) > 0 && registry.Exists(base, pos[0]):
		vm, pos = pos[0], pos[1:]
	case ui.IsTerminal() && len(pos) > 0 && isDir(pos[0]):
		v, err := pickVM(base, "", "any", "use")
		if err != nil {
			return err
		}
		vm = v
	default:
		return ui.Die("%s", shareAddUsage)
	}
	if len(pos) == 0 {
		return ui.Die("%s", shareAddUsage)
	}
	if !isDir(pos[0]) {
		return ui.Die("no such folder: %s", pos[0])
	}
	dir, err := filepath.Abs(pos[0])
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return err
	}
	if strings.ContainsAny(dir, "\t\n") {
		return ui.Die("folder name has a tab or newline in it")
	}
	if strings.ContainsAny(base, " \t\n") {
		return ui.Die("VMGEN_HOME (%s) contains whitespace; virtiofs sockets need a path without spaces", base)
	}
	m, err := registry.Load(base, vm)
	if err != nil {
		return err
	}
	if stag == "" {
		stag = shareTagFor(base, vm, dir)
	}
	if !shareTagRE.MatchString(stag) {
		return ui.Die("tag must be 1-30 letters, digits, - or _")
	}
	list := registry.Shares(base, vm)
	for _, s := range list {
		if s.Tag == stag {
			return ui.Die("this VM already has a share called '%s'", stag)
		}
		if s.HostPath == dir {
			return ui.Die("%s is already shared with %s", dir, vm)
		}
	}
	guest := at(pos, 1)
	if guest == "" {
		guest = "/mnt/" + stag
	}
	if msg := shareGuestErr(guest); msg != "" {
		return ui.Die("%s", msg)
	}
	for _, s := range list {
		if s.GuestPath == guest {
			return ui.Die("%s is already used by another share", guest)
		}
	}
	list = append(list, registry.Share{Tag: stag, HostPath: dir, GuestPath: guest, Mode: mode})
	if err := registry.WriteShares(base, vm, list); err != nil {
		return err
	}
	if err := registry.WriteConf(base, m, m.Forwards()); err != nil {
		return err
	}
	ui.OK("shared %s -> %s:%s (%s, tag %s)", dir, vm, guest, mode, stag)
	if vmrun.Listening(m) {
		return restartIfRunning(base, m, restart)
	}
	ui.Info("will be mounted the next time %s starts", vm)
	return nil
}

func shareRm(base string, args []string) error {
	var pos []string
	restart := false
	for _, a := range args {
		if a == "--restart" {
			restart = true
		} else {
			pos = append(pos, a)
		}
	}
	var vm string
	if len(pos) > 0 && registry.Exists(base, pos[0]) {
		vm, pos = pos[0], pos[1:]
	} else {
		v, err := pickVM(base, "", "any", "use")
		if err != nil {
			return err
		}
		vm = v
	}
	m, err := registry.Load(base, vm)
	if err != nil {
		return err
	}
	list := registry.Shares(base, vm)
	if len(list) == 0 {
		return ui.Die("%s has no shared folders", vm)
	}
	stag := at(pos, 0)
	if stag == "" {
		if !ui.IsTerminal() {
			return ui.Die("usage: vmgen share rm [VM] TAG")
		}
		var tags []string
		for _, s := range list {
			tags = append(tags, s.Tag)
		}
		if stag = prompt.Choose("Share to remove", tags); stag == "" {
			return &ui.Fatal{Code: 1}
		}
	}
	var keep []registry.Share
	found := false
	for _, s := range list {
		if s.Tag == stag {
			found = true
		} else {
			keep = append(keep, s)
		}
	}
	if !found {
		return ui.Die("no share '%s' on %s (see: vmgen share ls %s)", stag, vm, vm)
	}
	if err := registry.WriteShares(base, vm, keep); err != nil {
		return err
	}
	if err := registry.WriteConf(base, m, m.Forwards()); err != nil {
		return err
	}
	ui.OK("removed share %s from %s (your host folder is untouched)", stag, vm)
	if vmrun.Listening(m) {
		return restartIfRunning(base, m, restart)
	}
	return nil
}

func shareLs(base string, args []string) error {
	names := registry.Names(base)
	if v := at(args, 0); v != "" {
		if !registry.Exists(base, v) {
			return ui.Die("no such VM: %s (see: vmgen ls)", v)
		}
		names = []string{v}
	}
	rows := [][]string{{"VM", "TAG", "MODE", "HOST FOLDER", "GUEST PATH"}}
	for _, n := range names {
		for _, s := range registry.Shares(base, n) {
			rows = append(rows, []string{n, s.Tag, s.Mode, s.HostPath, s.GuestPath})
		}
	}
	if len(rows) == 1 {
		extra := ""
		if len(args) > 0 {
			extra = " for " + args[0]
		}
		ui.Info("no shared folders%s. Add one: vmgen share add VM DIR", extra)
		return nil
	}
	ui.Table(rows)
	return nil
}
