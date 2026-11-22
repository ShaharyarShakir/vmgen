package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"vmgen/internal/sh"

	"vmgen/internal/k8s"
	"vmgen/internal/nixenv"
	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func init() {
	register(cmdK8s, "k8s")
	register(cmdK9s, "k9s", "k89")
	register(cmdSwitch, "_switch")
}

func cmdSwitch(args []string) error {
	if len(args) == 0 {
		return ui.Die("usage: vmgen _switch SOCKET")
	}
	return k8s.RunSwitch(args[0])
}

func cmdK8s(args []string) error {
	if len(args) == 0 {
		base := registry.Base()
		names := k8s.Names(base)
		if len(names) == 0 {
			ui.Info("no clusters yet: create one with 'vmgen k8s create demo --agents 1'")
			return nil
		}
		return cmdK9s(nil)
	}

	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "ls", "list":
		return cmdK8sLs(subArgs)
	case "start":
		return cmdK8sStart(subArgs)
	case "stop":
		return cmdK8sStop(subArgs)
	case "kubeconfig":
		return cmdK8sKubeconfig(subArgs)
	case "env":
		return cmdK8sEnv(subArgs)
	case "kubectl":
		return cmdK8sKubectl(subArgs)
	case "pods":
		return cmdK8sPods(subArgs)
	case "talosctl":
		return cmdK8sTalosctl(subArgs)
	case "k9s", "tui":
		return cmdK9s(subArgs)
	case "rm", "delete":
		return cmdK8sRm(subArgs)
	case "create", "new":
		return cmdK8sCreate(subArgs)
	case "-h", "--help":
		fmt.Println("usage: vmgen k8s                     open k9s TUI for the cluster")
		fmt.Println("       vmgen k8s [NAME]              open k9s TUI for a specific cluster")
		fmt.Println("       vmgen k8s create NAME [--servers 1|3] [--agents N] [-d ubuntu:24.04] [-c CPUS] [-r RAM] [-s DISK] [--k3s-version vX]")
		fmt.Println("       vmgen k8s create NAME --talos [--servers 1|3] [--agents N] [-r RAM] [--talos-version vX.Y.Z] [--talos-disk /dev/vda]")
		fmt.Println("       vmgen k8s create NAME --microshift [-d rocky:9|centos:9|rhel:9] [-c CPUS] [-r RAM] [-s DISK]")
		fmt.Println("       vmgen k8s talosctl NAME ARGS...")
		fmt.Println("       vmgen k8s ls")
		fmt.Println("       vmgen k8s start|stop|rm [-y] NAME")
		fmt.Println("       vmgen k8s kubeconfig|env NAME")
		fmt.Println("       vmgen k8s kubectl NAME [ARGS...]")
		fmt.Println("       vmgen k8s pods [NAME] [-n NAMESPACE] [--raw]")
		fmt.Println("       vmgen k8s k9s [NAME]")
		return nil
	default:
		base := registry.Base()
		if k8s.Exists(base, sub) {
			return cmdK9s(args)
		}
		return ui.Die("usage: vmgen k8s [NAME] (opens k9s) or vmgen k8s create|ls|start|stop|kubeconfig|kubectl|pods|k9s|rm")
	}
}

func cmdK8sLs(args []string) error {
	base := registry.Base()
	names := k8s.Names(base)
	if len(names) == 0 {
		ui.Info("no clusters yet: vmgen k8s create demo --agents 2")
		return nil
	}

	var b strings.Builder
	b.WriteString("CLUSTER\tSERVERS\tAGENTS\tAPI\tRUNNING\n")
	for _, n := range names {
		c, err := k8s.Load(base, n)
		if err != nil {
			continue
		}
		nodes := k8s.Nodes(c)
		up := 0
		exist := 0
		for _, node := range nodes {
			if registry.Exists(base, node) {
				exist++
				m, err := registry.Load(base, node)
				if err == nil && (vmrun.Listening(m) || vmrun.QemuPID(base, node) > 0) {
					up++
				}
			}
		}
		runningStr := fmt.Sprintf("%d/%d", up, len(nodes))
		if exist == 0 {
			runningStr = "missing VMs"
		} else if exist < len(nodes) {
			runningStr = fmt.Sprintf("%d/%d (partial)", up, len(nodes))
		}
		b.WriteString(fmt.Sprintf("%s\t%d\t%d\t127.0.0.1:%d\t%s\n",
			c.Name, c.Servers, c.Agents, c.API, runningStr))
	}
	tsvOut(b.String())
	return nil
}

func cmdK8sStart(args []string) error {
	base := registry.Base()
	want := ""
	if len(args) > 0 {
		want = args[0]
	}
	name, err := k8s.PickCluster(base, want, "start")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}

	nodes := k8s.Nodes(c)
	var missingNodes []string
	for _, node := range nodes {
		if !registry.Exists(base, node) {
			missingNodes = append(missingNodes, node)
		}
	}
	if len(missingNodes) == len(nodes) {
		return ui.Die("cluster %s node VMs do not exist (%s). Was the cluster deleted? Recreate with: vmgen k8s rm -y %s && vmgen k8s create %s",
			name, strings.Join(missingNodes, ", "), name, name)
	}
	if len(missingNodes) > 0 {
		return ui.Die("cluster %s is missing node VMs: %s", name, strings.Join(missingNodes, ", "))
	}

	if err := k8s.EnsureSwitch(c.Dir); err != nil {
		return ui.Die("%v", err)
	}

	failed := 0
	for _, node := range nodes {
		if err := cmdStart([]string{node}); err != nil {
			failed++
		}
	}
	if failed > 0 {
		return ui.Die("%d node VM(s) failed to start", failed)
	}

	ui.OK("cluster %s is starting", name)
	return nil
}

func cmdK8sStop(args []string) error {
	base := registry.Base()
	want := ""
	if len(args) > 0 {
		want = args[0]
	}
	name, err := k8s.PickCluster(base, want, "stop")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}

	for _, node := range k8s.Nodes(c) {
		if registry.Exists(base, node) {
			_ = cmdStop([]string{node})
		}
	}

	k8s.StopSwitch(c.Dir)
	ui.OK("cluster %s stopped", name)
	return nil
}

func cmdK8sKubeconfig(args []string) error {
	base := registry.Base()
	want := ""
	if len(args) > 0 {
		want = args[0]
	}
	name, err := k8s.PickCluster(base, want, "kubeconfig")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}
	fmt.Println(filepath.Join(c.Dir, "kubeconfig"))
	return nil
}

func cmdK8sEnv(args []string) error {
	nixenv.Ensure()
	base := registry.Base()
	want := ""
	if len(args) > 0 {
		want = args[0]
	}
	name, err := k8s.PickCluster(base, want, "env")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}
	fmt.Printf("export KUBECONFIG=%s\n", filepath.Join(c.Dir, "kubeconfig"))
	fmt.Println("alias k=kubectl 2>/dev/null || true")
	return nil
}

func cmdK8sKubectl(args []string) error {
	nixenv.Ensure()
	base := registry.Base()
	want := ""
	var rest []string
	if len(args) > 0 {
		want = args[0]
		rest = args[1:]
	}
	name, err := k8s.PickCluster(base, want, "kubectl")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}

	server1 := fmt.Sprintf("%s-s1", c.Name)
	if !registry.Exists(base, server1) {
		return ui.Die("cluster %s master node %s does not exist (recreate with: vmgen k8s rm -y %s && vmgen k8s create %s)", name, server1, name, name)
	}

	m, err := registry.Load(base, server1)
	if err == nil && !vmrun.Listening(m) {
		ui.Info("cluster %s is stopped; starting cluster...", name)
		if err := cmdK8sStart([]string{name}); err != nil {
			return err
		}
	}

	kubeconfigPath := filepath.Join(c.Dir, "kubeconfig")
	if kPath, err := exec.LookPath("kubectl"); err == nil {
		cmd := exec.Command(kPath, rest...)
		cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfigPath)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	if c.Flavor == "talos" {
		return ui.Die("kubectl is not installed on this computer (Talos nodes have no ssh to fall back to)")
	}
	if c.Flavor == "microshift" {
		sshArgs := append([]string{server1, "--", "sudo", "kubectl"}, rest...)
		return cmdSSH(sshArgs)
	}
	// Fallback to running kubectl on server-1 node over SSH
	sshArgs := append([]string{server1, "--", "sudo", "k3s", "kubectl"}, rest...)
	return cmdSSH(sshArgs)
}

func cmdK8sPods(args []string) error {
	nixenv.Ensure()
	clusterName := ""
	namespace := "-A"
	raw := false

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "-n", "--namespace":
			if i+1 >= len(args) {
				return ui.Die("-n requires an argument")
			}
			namespace = args[i+1]
			i++
		case "--raw":
			raw = true
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			clusterName = a
		}
		i++
	}

	base := registry.Base()
	cName, err := k8s.PickCluster(base, clusterName, "pods")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, cName)
	if err != nil {
		return ui.Die("%v", err)
	}

	server1 := fmt.Sprintf("%s-s1", c.Name)
	if !registry.Exists(base, server1) {
		return ui.Die("cluster %s master node %s does not exist (recreate with: vmgen k8s rm -y %s && vmgen k8s create %s)", cName, server1, cName, cName)
	}

	m, err := registry.Load(base, server1)
	if err == nil && !vmrun.Listening(m) {
		ui.Warn("cluster %s (%s) is not running (start it: vmgen k8s start %s)", cName, server1, cName)
	}

	kubeconfigPath := filepath.Join(c.Dir, "kubeconfig")
	cols := "NS:.metadata.namespace,NAME:.metadata.name,READY:.status.containerStatuses[*].ready,PHASE:.status.phase,RESTARTS:.status.containerStatuses[*].restartCount,NODE:.spec.nodeName,AGE:.metadata.creationTimestamp,WHY:.status.containerStatuses[*].state.waiting.reason"

	var kargs []string
	if namespace == "-A" {
		kargs = append(kargs, "-A")
	} else {
		kargs = append(kargs, "-n", namespace)
	}

	if raw {
		kargs = append([]string{"get", "pods", "--no-headers", "-o", "custom-columns=" + cols}, kargs...)
	} else {
		kargs = append([]string{"get", "pods", "-o", "wide"}, kargs...)
	}

	if kPath, err := exec.LookPath("kubectl"); err == nil {
		cmd := exec.Command(kPath, kargs...)
		cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfigPath)
		out, err := cmd.Output()
		if err != nil {
			return ui.Die("kubectl failed: %v", err)
		}
		if raw {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			for _, l := range lines {
				if l != "" {
					fmt.Println(strings.Join(strings.Fields(l), "|"))
				}
			}
		} else {
			fmt.Print(string(out))
		}
		return nil
	}

	// Run on node via SSH
	cmd := exec.Command(os.Args[0], append([]string{"ssh", server1, "--", "sudo", "k3s", "kubectl"}, kargs...)...)
	out, err := cmd.Output()
	if err != nil {
		return ui.Die("kubectl failed on %s: %v", server1, err)
	}
	if raw {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		for _, l := range lines {
			if l != "" {
				fmt.Println(strings.Join(strings.Fields(l), "|"))
			}
		}
	} else {
		fmt.Print(string(out))
	}
	return nil
}

func cmdK9s(args []string) error {
	nixenv.Ensure()
	base := registry.Base()

	want := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if want == "" && !strings.HasPrefix(a, "-") && k8s.Exists(base, a) {
			want = a
		} else {
			rest = append(rest, a)
		}
	}

	name, err := k8s.PickCluster(base, want, "k9s")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}

	server1 := fmt.Sprintf("%s-s1", c.Name)
	if !registry.Exists(base, server1) {
		return ui.Die("cluster %s master node %s does not exist (recreate with: vmgen k8s rm -y %s && vmgen k8s create %s)", name, server1, name, name)
	}

	m, err := registry.Load(base, server1)
	if err == nil && !vmrun.Listening(m) {
		ui.Info("cluster %s is stopped; starting cluster...", name)
		if err := cmdK8sStart([]string{name}); err != nil {
			return err
		}
	}

	kubeconfigPath := filepath.Join(c.Dir, "kubeconfig")
	if _, err := os.Stat(kubeconfigPath); err != nil {
		return ui.Die("kubeconfig not found for cluster %s at %s", name, kubeconfigPath)
	}

	kPath, err := exec.LookPath("k9s")
	if err != nil {
		if _, nerr := exec.LookPath("nix-shell"); nerr == nil {
			cmdArgs := []string{"-p", "k9s", "--run"}
			inner := fmt.Sprintf("k9s --kubeconfig %s", sh.Quote(kubeconfigPath))
			if len(rest) > 0 {
				inner += " " + strings.Join(rest, " ")
			}
			cmdArgs = append(cmdArgs, inner)
			cmd := exec.Command("nix-shell", cmdArgs...)
			cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfigPath)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		}
		return ui.Die("k9s not found on host (install k9s or run: nix-shell -p k9s)")
	}

	k9sArgs := append([]string{"--kubeconfig", kubeconfigPath}, rest...)
	cmd := exec.Command(kPath, k9sArgs...)
	cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfigPath)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func cmdK8sRm(args []string) error {
	base := registry.Base()
	var targets []string
	forceYes := false
	all := false

	for _, a := range args {
		switch a {
		case "-y", "--yes":
			forceYes = true
		case "-a", "--all":
			all = true
		default:
			if !strings.HasPrefix(a, "-") {
				targets = append(targets, a)
			}
		}
	}

	allClusters := k8s.Names(base)
	if len(allClusters) == 0 {
		return ui.Die("no clusters yet (create one: vmgen k8s create)")
	}

	if all {
		targets = allClusters
	} else if len(targets) == 0 {
		if !ui.IsTerminal() {
			return ui.Die("cluster name is required (available: %s)", strings.Join(allClusters, ", "))
		}
		var opts []string
		for _, cn := range allClusters {
			c, err := k8s.Load(base, cn)
			if err == nil {
				opts = append(opts, cn+"\t"+fmt.Sprintf("%d server(s), %d agent(s)", c.Servers, c.Agents))
			} else {
				opts = append(opts, cn)
			}
		}
		picked := prompt.MultiChoose("Select clusters to remove (Space to toggle, Enter to confirm, Esc to cancel):", opts, nil)
		if len(picked) == 0 {
			ui.Info("cancelled")
			return nil
		}
		targets = picked
	}

	if !forceYes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to delete without -y when not on a terminal")
		}
		msg := fmt.Sprintf("Delete %d cluster(s) (%s) and all their VMs?", len(targets), strings.Join(targets, ", "))
		if len(targets) == 1 {
			msg = fmt.Sprintf("Delete cluster '%s' and all its VMs?", targets[0])
		}
		if !prompt.Confirm(msg) {
			ui.Info("cancelled")
			return nil
		}
	}

	for _, cName := range targets {
		c, err := k8s.Load(base, cName)
		if err != nil {
			ui.Warn("could not load cluster %s: %v", cName, err)
			continue
		}
		for _, node := range k8s.Nodes(c) {
			if registry.Exists(base, node) {
				_ = cmdStop([]string{node})
				_ = cmdRm([]string{node, "-y"})
			}
		}
		k8s.StopSwitch(c.Dir)
		_ = os.RemoveAll(c.Dir)
		ui.OK("cluster %s removed", cName)
	}
	return nil
}

func cmdK8sCreate(args []string) error {
	cl := ""
	servers := 1
	agents := 2
	distro := "ubuntu:24.04"
	cpus := "2"
	ram := ""
	size := "20G"
	ver := ""
	talos, agentsSet, serversSet := false, false, false
	talosVer, talosDisk := "", "/dev/vda"
	microshift, distroSet := false, false

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "--servers":
			if i+1 >= len(args) {
				return ui.Die("--servers requires an argument")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || (n != 1 && n != 3) {
				return ui.Die("--servers must be 1 or 3 (k3s embedded etcd needs an odd number)")
			}
			servers = n
			serversSet = true
			i++
		case "--agents":
			if i+1 >= len(args) {
				return ui.Die("--agents requires an argument")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 0 || n > 6 {
				return ui.Die("--agents: a number from 0 to 6")
			}
			agents = n
			agentsSet = true
			i++
		case "-d":
			if i+1 >= len(args) {
				return ui.Die("-d requires an argument")
			}
			distro = args[i+1]
			distroSet = true
			i++
		case "-c":
			if i+1 >= len(args) {
				return ui.Die("-c requires an argument")
			}
			cpus = args[i+1]
			i++
		case "-r":
			if i+1 >= len(args) {
				return ui.Die("-r requires an argument")
			}
			ram = args[i+1]
			i++
		case "-s":
			if i+1 >= len(args) {
				return ui.Die("-s requires an argument")
			}
			size = args[i+1]
			i++
		case "--talos":
			talos = true
		case "--microshift":
			microshift = true
		case "--talos-version":
			if i+1 >= len(args) {
				return ui.Die("--talos-version requires an argument")
			}
			talosVer = args[i+1]
			i++
		case "--talos-disk":
			if i+1 >= len(args) {
				return ui.Die("--talos-disk requires an argument")
			}
			talosDisk = args[i+1]
			i++
		case "--k3s-version":
			if i+1 >= len(args) {
				return ui.Die("--k3s-version requires an argument")
			}
			ver = args[i+1]
			i++
		default:
			if strings.HasPrefix(a, "-") {
				return ui.Die("unknown option: %s", a)
			}
			cl = a
		}
		i++
	}

	if cl == "" {
		return ui.Die("usage: vmgen k8s create NAME [--servers 1|3] [--agents N] [-d ubuntu:24.04] [-c CPUS] [-r RAM] [-s DISK]")
	}

	if err := k8s.ValidateName(cl); err != nil {
		return ui.Die("%v", err)
	}

	if talos {
		if !agentsSet {
			agents = 1 // 1 control plane + 1 worker is what fits an 8 GB computer
		}
		if !serversSet {
			servers = 1
		}
		return cmdK8sCreateTalos(talosOpts{name: cl, cpus: cpus, ram: ram, size: size, version: talosVer, disk: talosDisk, servers: servers, agents: agents})
	}

	if microshift {
		dInput := ""
		if distroSet {
			dInput = distro
		}
		return cmdK8sCreateMicroShift(microshiftOpts{
			name:   cl,
			distro: dInput,
			cpus:   cpus,
			ram:    ram,
			size:   size,
		})
	}

	base := registry.Base()
	d := k8s.Dir(base, cl)
	if _, err := os.Stat(d); err == nil {
		return ui.Die("cluster '%s' already exists (vmgen k8s ls)", cl)
	}

	if !strings.HasPrefix(distro, "ubuntu") {
		ui.Warn("only Ubuntu images (netplan) have been prepared for this; %s may need manual network setup", distro)
	}

	idx, err := k8s.FreeIndex(base)
	if err != nil {
		return ui.Die("%v", err)
	}

	api := k8s.FreeAPIPort(16000 + idx)
	if err := os.MkdirAll(d, 0700); err != nil {
		return ui.Die("could not create cluster dir: %v", err)
	}

	clusterEnv := fmt.Sprintf("idx=%d\nservers=%d\nagents=%d\ndistro=%s\napi=%d\n",
		idx, servers, agents, distro, api)
	if err := os.WriteFile(filepath.Join(d, "cluster.env"), []byte(clusterEnv), 0644); err != nil {
		return ui.Die("could not write cluster.env: %v", err)
	}

	if err := k8s.EnsureSwitch(d); err != nil {
		return ui.Die("%v", err)
	}

	sip := fmt.Sprintf("10.77.%d.11", idx)
	tok := ""
	total := servers + agents
	k := 0

	sram := ram
	if sram == "" {
		sram = "4G"
	}
	aram := ram
	if aram == "" {
		aram = "2G"
	}

	for i := 1; i <= servers; i++ {
		k++
		vm := fmt.Sprintf("%s-s%d", cl, i)
		ip := fmt.Sprintf("10.77.%d.%d", idx, 10+i)
		mac := fmt.Sprintf("52:54:00:77:%02x:%02x", idx, 10+i)
		role := "server"
		if i == 1 {
			role = "server-first"
		}

		scriptContent := k8s.NodeScript(ip, mac, role, sip, tok, ver, servers)
		tmpScript, err := os.CreateTemp("", "vmgen-k3s.*.sh")
		if err != nil {
			return ui.Die("cannot create temp script: %v", err)
		}
		scriptPath := tmpScript.Name()
		tmpScript.WriteString(scriptContent)
		tmpScript.Close()

		ui.Info("node %d/%d: %s (%s, %s)", k, total, vm, role, ip)

		createArgs := []string{
			"-n", vm,
			"-d", distro,
			"-c", cpus,
			"-r", sram,
			"-s", size,
			"-S", scriptPath,
			"--nic", fmt.Sprintf("%s/sw.sock,%s", d, mac),
			"-y",
		}
		if i == 1 {
			createArgs = append(createArgs, "-f", fmt.Sprintf("%d:6443", api))
		}

		if err := cmdCreate(createArgs); err != nil {
			_ = os.Remove(scriptPath)
			return ui.Die("creating %s failed (cluster is partly built: vmgen k8s rm %s -y)", vm, cl)
		}
		_ = os.Remove(scriptPath)

		if i == 1 {
			tokCmd := exec.Command(os.Args[0], "ssh", vm, "--", "sudo", "cat", "/var/lib/rancher/k3s/server/node-token")
			tokOut, err := tokCmd.Output()
			if err != nil {
				return ui.Die("could not read k3s join token from %s: %v", vm, err)
			}
			tok = strings.TrimSpace(string(tokOut))

			cfgCmd := exec.Command(os.Args[0], "ssh", vm, "--", "sudo", "cat", "/etc/rancher/k3s/k3s.yaml")
			cfgOut, err := cfgCmd.Output()
			if err != nil {
				return ui.Die("could not read kubeconfig from %s: %v", vm, err)
			}
			cfgStr := string(cfgOut)
			cfgStr = strings.ReplaceAll(cfgStr, "https://127.0.0.1:6443", fmt.Sprintf("https://127.0.0.1:%d", api))
			cfgStr = strings.ReplaceAll(cfgStr, ": default", ": "+cl)
			cfgStr = strings.ReplaceAll(cfgStr, "name: default", "name: "+cl)

			kubeconfigPath := filepath.Join(d, "kubeconfig")
			if err := os.WriteFile(kubeconfigPath, []byte(cfgStr), 0600); err != nil {
				return ui.Die("could not write kubeconfig: %v", err)
			}
		}
	}

	for i := 1; i <= agents; i++ {
		k++
		vm := fmt.Sprintf("%s-a%d", cl, i)
		ip := fmt.Sprintf("10.77.%d.%d", idx, 20+i)
		mac := fmt.Sprintf("52:54:00:77:%02x:%02x", idx, 20+i)

		scriptContent := k8s.NodeScript(ip, mac, "agent", sip, tok, ver, servers)
		tmpScript, err := os.CreateTemp("", "vmgen-k3s.*.sh")
		if err != nil {
			return ui.Die("cannot create temp script: %v", err)
		}
		scriptPath := tmpScript.Name()
		tmpScript.WriteString(scriptContent)
		tmpScript.Close()

		ui.Info("node %d/%d: %s (agent, %s)", k, total, vm, ip)

		createArgs := []string{
			"-n", vm,
			"-d", distro,
			"-c", cpus,
			"-r", aram,
			"-s", size,
			"-S", scriptPath,
			"--nic", fmt.Sprintf("%s/sw.sock,%s", d, mac),
			"-y",
		}

		if err := cmdCreate(createArgs); err != nil {
			_ = os.Remove(scriptPath)
			return ui.Die("creating %s failed (cluster is partly built: vmgen k8s rm %s -y)", vm, cl)
		}
		_ = os.Remove(scriptPath)
	}

	ui.OK("cluster %s is up: %d nodes. Use it:  export KUBECONFIG=%s/kubeconfig   (or: vmgen k8s kubectl %s get nodes)",
		cl, total, d, cl)
	return nil
}
