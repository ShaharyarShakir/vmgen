package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"vmgen/internal/mvm"
	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func init() {
	register(cmdMVM, "mvm")
}

func cmdMVM(args []string) error {
	nixenv.Ensure()
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "setup":
		return cmdMVMSetup(args)
	case "create":
		return cmdMVMCreate(args)
	case "ls", "list":
		return cmdMVMLs(args)
	case "start":
		return cmdMVMStart(args)
	case "stop":
		return cmdMVMStop(args)
	case "ssh":
		return cmdMVMSSH(args)
	case "console", "log":
		return cmdMVMConsole(args)
	case "rm", "remove":
		return cmdMVMRm(args)
	case "info":
		return cmdMVMInfo(args)
	case "-h", "--help":
		fmt.Println("usage: vmgen mvm setup [--print]")
		fmt.Println("       vmgen mvm create NAME [-i alpine|IMAGE] [-c 1] [-r 512M] [-s 2G] [-k KEY.pub] [--kernel FILE] [--dotfiles DIR|--no-dotfiles] [--start]")
		fmt.Println("       vmgen mvm ls [--json]")
		fmt.Println("       vmgen mvm start|stop|ssh|console|rm|info [NAME]")
		return nil
	default:
		return ui.Die("usage: vmgen mvm setup | create NAME [-i IMAGE] | ls | start|stop|ssh|console|rm [NAME]")
	}
}

func cmdMVMSetup(args []string) error {
	printOnly := false
	for _, a := range args {
		if a == "--print" {
			printOnly = true
		}
	}

	cmds, err := mvm.SetupCommands()
	if err != nil {
		return ui.Die("could not generate setup commands: %v", err)
	}

	if printOnly {
		for _, c := range cmds {
			fmt.Println(c)
		}
		return nil
	}

	ui.Info("creating the microVM network (%s, %s.0/24, NAT, %d tap devices): this needs sudo once (again after a reboot)", mvm.BridgeName, mvm.NetworkPrefix, mvm.TotalSlots)
	pathEnv := os.Getenv("PATH")
	for _, c := range cmds {
		cmd := exec.Command("sudo", "env", "PATH="+pathEnv, "bash", "-c", c)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return ui.Die("failed: %s", c)
		}
	}

	ui.OK("network ready. On NixOS it is gone after a reboot: run 'vmgen mvm setup' again, or 'vmgen mvm setup --print' for the commands to put in a systemd unit")
	return nil
}

func cmdMVMCreate(args []string) error {
	name := ""
	img := "alpine"
	cpus := 1
	ram := "512M"
	size := "2G"
	key := ""
	kernel := ""
	start := false
	dots := ""
	dotsGiven := false
	noDots := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-i", "--image":
			if i+1 >= len(args) {
				return ui.Die("--image requires an argument")
			}
			img = args[i+1]
			i++
		case "-c", "--cpus":
			if i+1 >= len(args) {
				return ui.Die("--cpus requires an argument")
			}
			c, err := strconv.Atoi(args[i+1])
			if err != nil || c <= 0 {
				return ui.Die("bad cpu count '%s'", args[i+1])
			}
			cpus = c
			i++
		case "-r", "--ram":
			if i+1 >= len(args) {
				return ui.Die("--ram requires an argument")
			}
			ram = args[i+1]
			i++
		case "-s", "--size":
			if i+1 >= len(args) {
				return ui.Die("--size requires an argument")
			}
			size = args[i+1]
			i++
		case "-k", "--ssh-key":
			if i+1 >= len(args) {
				return ui.Die("--ssh-key requires an argument")
			}
			key = args[i+1]
			i++
		case "--kernel":
			if i+1 >= len(args) {
				return ui.Die("--kernel requires an argument")
			}
			kernel = args[i+1]
			i++
		case "--start":
			start = true
		case "--dotfiles":
			if i+1 >= len(args) {
				return ui.Die("--dotfiles requires an argument")
			}
			dots = args[i+1]
			dotsGiven = true
			i++
		case "--no-dotfiles":
			noDots = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return ui.Die("unknown option: %s", args[i])
			}
			if name == "" {
				name = args[i]
			} else {
				return ui.Die("unexpected argument: %s", args[i])
			}
		}
	}

	if name == "" {
		return ui.Die("usage: vmgen mvm create NAME [-i alpine|IMAGE] [-c 1] [-r 512M] [-s 2G] [-k KEY.pub] [--kernel FILE] [--dotfiles DIR|--no-dotfiles] [--start]")
	}

	if err := mvm.ValidateName(name); err != nil {
		return ui.Die("%v", err)
	}
	if err := mvm.ValidateSize(ram); err != nil {
		return ui.Die("%v", err)
	}
	if err := mvm.ValidateSize(size); err != nil {
		return ui.Die("%v", err)
	}

	if mvm.Exists(name) {
		return ui.Die("microVM '%s' already exists", name)
	}

	if noDots {
		dots = ""
	} else if !dotsGiven {
		dots = defaultDotfilesDir()
	}

	if dots != "" {
		if st, err := os.Stat(dots); err != nil || !st.IsDir() {
			return ui.Die("dotfiles folder not found: %s", dots)
		}
	}

	if _, err := exec.LookPath("firecracker"); err != nil {
		return ui.Die("firecracker not found: install firecracker (run: vmgen setup --refresh)")
	}
	for _, t := range []string{"fakeroot", "mke2fs"} {
		if _, err := exec.LookPath(t); err != nil {
			return ui.Die("%s not found (run: vmgen setup --refresh)", t)
		}
	}

	if key == "" {
		k, err := findPublicKey()
		if err != nil {
			return ui.Die("no ssh public key found (ssh-keygen -t ed25519, or pass -k FILE.pub)")
		}
		key = k
	}
	if _, err := os.Stat(key); err != nil {
		return ui.Die("no such key file: %s", key)
	}

	resolvedKernel, err := mvm.GetKernel(kernel)
	if err != nil {
		return ui.Die("%v", err)
	}

	slot, err := mvm.FreeSlot()
	if err != nil {
		return ui.Die("%v", err)
	}

	dir := mvm.VMDir(name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return ui.Die("failed to create directory: %v", err)
	}

	// Copy kernel
	kernelData, err := os.ReadFile(resolvedKernel)
	if err != nil {
		os.RemoveAll(dir)
		return ui.Die("failed to read kernel %s: %v", resolvedKernel, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kernel"), kernelData, 0644); err != nil {
		os.RemoveAll(dir)
		return ui.Die("failed to save kernel: %v", err)
	}

	var dotfilesTar string
	if dots != "" {
		tmpGz, err := os.CreateTemp("", "vmgen-dots-*.tgz")
		if err == nil {
			dotfilesTar = tmpGz.Name()
			tmpGz.Close()
			defer os.Remove(dotfilesTar)
			if err := mvm.PackDotfilesTar(dots, dotfilesTar); err != nil {
				ui.Warn("the dotfiles could not be packed for this microVM: %v", err)
				dotfilesTar = ""
			}
		}
	}

	resolvedImg := mvm.ResolveImage(img)
	rootfsPath := filepath.Join(dir, "rootfs.ext4")
	ui.Info("building the root disk from %s", resolvedImg)
	if err := mvm.BuildRootfs(resolvedImg, rootfsPath, size, key, dotfilesTar); err != nil {
		os.RemoveAll(dir)
		return ui.Die("could not build the root disk: %v", err)
	}

	ip := fmt.Sprintf("%s.%d", mvm.NetworkPrefix, 10+slot)
	metaContent := fmt.Sprintf("image=%s\ncpus=%d\nram=%s\nsize=%s\nslot=%d\nkey=%s\nip=%s\n",
		resolvedImg, cpus, ram, size, slot, key, ip)
	if err := os.WriteFile(filepath.Join(dir, "meta.env"), []byte(metaContent), 0644); err != nil {
		os.RemoveAll(dir)
		return ui.Die("failed to write meta.env: %v", err)
	}

	ui.OK("microVM %s created (%s, %s); start it: vmgen mvm start %s", name, ip, resolvedImg, name)
	if start {
		return mvmStart(name)
	}
	return nil
}

func findPublicKey() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	for _, k := range []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub"} {
		p := filepath.Join(home, ".ssh", k)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no public key found in ~/.ssh")
}

func cmdMVMLs(args []string) error {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}

	names := mvm.Names()

	if jsonOut {
		var list []*mvm.MicroVM
		for _, n := range names {
			if m, err := mvm.Load(n); err == nil {
				list = append(list, m)
			}
		}
		if list == nil {
			list = []*mvm.MicroVM{}
		}
		b, _ := json.MarshalIndent(list, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if len(names) == 0 {
		ui.Info("no microVMs yet: vmgen mvm create NAME -i alpine")
		return nil
	}

	var b strings.Builder
	b.WriteString("NAME\tSTATE\tIMAGE\tIP\tCPU\tRAM\n")
	for _, n := range names {
		if m, err := mvm.Load(n); err == nil {
			b.WriteString(fmt.Sprintf("%s\t%s\t%s\t%s\t%d\t%s\n", m.Name, m.State, m.Image, m.IPv4, m.VCPUs, m.RAM))
		}
	}
	tsvOut(b.String())
	return nil
}

func pickMVM(verb, want string, args []string) (string, error) {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}

	if name == "" {
		names := mvm.Names()
		var choices []string
		for _, n := range names {
			st := mvm.State(n)
			if want == "any" || st == want {
				if m, err := mvm.Load(n); err == nil {
					choices = append(choices, fmt.Sprintf("%s (%s %s %s)", n, st, m.Image, m.IPv4))
				}
			}
		}
		if len(choices) == 0 {
			return "", ui.Die("no microVMs to %s", verb)
		}
		if len(choices) == 1 {
			return strings.Fields(choices[0])[0], nil
		}
		if !ui.IsTerminal() {
			return "", ui.Die("usage: vmgen mvm %s NAME", verb)
		}
		picked := prompt.Choose(fmt.Sprintf("Select one to %s:", verb), choices)
		if picked == "" {
			return "", ui.Die("cancelled")
		}
		name = strings.Fields(picked)[0]
	}

	if err := mvm.ValidateName(name); err != nil {
		return "", ui.Die("%v", err)
	}
	if !mvm.Exists(name) {
		return "", ui.Die("no microVM '%s' (vmgen mvm ls)", name)
	}
	return name, nil
}

func cmdMVMStart(args []string) error {
	name, err := pickMVM("start", "stopped", args)
	if err != nil {
		return err
	}
	return mvmStart(name)
}

func mvmStart(name string) error {
	if mvm.State(name) == "running" {
		ui.Info("%s is already running", name)
		return nil
	}

	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err != nil {
		ui.Warn("/dev/kvm is not usable by you (vmgen setup): firecracker will probably fail")
	} else {
		_ = f.Close()
	}

	if err := mvm.Start(name); err != nil {
		return ui.Die("%v", err)
	}

	m, _ := mvm.Load(name)
	ip := ""
	if m != nil {
		ip = m.IPv4
	}
	ui.OK("%s started (%s); ssh in a few seconds: vmgen mvm ssh %s", name, ip, name)
	return nil
}

func cmdMVMStop(args []string) error {
	name, err := pickMVM("stop", "running", args)
	if err != nil {
		return err
	}

	if mvm.State(name) == "stopped" {
		ui.Info("%s is not running", name)
		return nil
	}

	if err := mvm.Stop(name); err != nil {
		return ui.Die("could not stop %s: %v", name, err)
	}
	ui.OK("%s stopped", name)
	return nil
}

func cmdMVMSSH(args []string) error {
	var mvmArgs []string
	var cmdArgs []string
	split := false
	for _, a := range args {
		if a == "--" {
			split = true
			continue
		}
		if split {
			cmdArgs = append(cmdArgs, a)
		} else {
			mvmArgs = append(mvmArgs, a)
		}
	}

	name, err := pickMVM("ssh", "running", mvmArgs)
	if err != nil {
		return err
	}

	if mvm.State(name) != "running" {
		return ui.Die("%s is not running (vmgen mvm start %s)", name, name)
	}

	m, err := mvm.Load(name)
	if err != nil {
		return ui.Die("%v", err)
	}

	privKey := strings.TrimSuffix(m.Key, ".pub")
	if k := os.Getenv("MVM_KEY_PRIV"); k != "" {
		privKey = k
	}

	sshArgs := append([]string{}, vmrun.SSHOpts...)
	sshArgs = append(sshArgs, "-i", privKey, fmt.Sprintf("root@%s", m.IPv4))
	sshArgs = append(sshArgs, cmdArgs...)

	c := exec.Command("ssh", sshArgs...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}

func cmdMVMConsole(args []string) error {
	name, err := pickMVM("console", "running", args)
	if err != nil {
		return err
	}

	logFile := filepath.Join(mvm.VMDir(name), "console.log")
	ui.Info("boot log of %s (Ctrl-C to leave; the console is read-only, use 'vmgen mvm ssh %s' to log in)", name, name)

	c := exec.Command("tail", "-n", "60", "-f", logFile)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}

func cmdMVMRm(args []string) error {
	forceYes := false
	var rest []string
	for _, a := range args {
		if a == "-y" || a == "--yes" {
			forceYes = true
		} else {
			rest = append(rest, a)
		}
	}

	name, err := pickMVM("rm", "any", rest)
	if err != nil {
		return err
	}

	if !forceYes {
		if !ui.IsTerminal() {
			return ui.Die("use -y to confirm removal in non-interactive mode")
		}
		if !prompt.Confirm(fmt.Sprintf("Remove microVM '%s' and delete all its data?", name)) {
			return nil
		}
	}

	if err := mvm.Remove(name); err != nil {
		return ui.Die("could not remove %s: %v", name, err)
	}
	ui.OK("removed %s", name)
	return nil
}

func cmdMVMInfo(args []string) error {
	name, err := pickMVM("info", "any", args)
	if err != nil {
		return err
	}

	m, err := mvm.Load(name)
	if err != nil {
		return ui.Die("%v", err)
	}

	b, _ := json.MarshalIndent(m, "", "  ")
	fmt.Println(string(b))
	return nil
}
