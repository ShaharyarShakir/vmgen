package cli

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/k8s"
	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// talosOpts is what `vmgen k8s create NAME --talos` collects.
type talosOpts struct {
	name, cpus, ram, size, version, disk string
	servers, agents                      int
}

// findTalosctl locates talosctl: on PATH, else fetched with nix-shell (the way vmgen gets its other tools on NixOS).
func findTalosctl() (string, error) {
	nixenv.Ensure()
	if p, err := exec.LookPath("talosctl"); err == nil {
		return p, nil
	}
	if os.Getenv("VMGEN_NO_NIX") == "" {
		if _, err := exec.LookPath("nix-shell"); err == nil {
			ui.Info("fetching talosctl with nix-shell (cached afterwards)...")
			out, err := exec.Command("nix-shell", "-p", "talosctl", "--run", "command -v talosctl").Output()
			if p := strings.TrimSpace(string(out)); err == nil && p != "" {
				return p, nil
			}
		}
	}
	return "", ui.Die("talosctl is not installed (NixOS: nix-shell -p talosctl; elsewhere: https://www.talos.dev/latest/talos-guides/install/talosctl/)")
}

func talosLatest() (string, error) {
	c := &http.Client{Timeout: 15 * time.Second}
	resp, err := c.Get("https://api.github.com/repos/siderolabs/talos/releases/latest")
	if err != nil {
		return "", fmt.Errorf("could not look up the latest Talos release (%v): pass --talos-version vX.Y.Z", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	v, err := k8s.LatestTalos(b)
	if err != nil {
		return "", fmt.Errorf("%v: pass --talos-version vX.Y.Z", err)
	}
	return v, nil
}

// talosImage makes sure the raw Talos disk for a release is in the shared image folder and returns its path.
func talosImage(base, version string) (string, error) {
	imgDir := filepath.Join(base, ".images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		return "", err
	}
	raw := filepath.Join(imgDir, "talos-"+version+"-amd64.raw")
	if _, err := os.Stat(raw); err == nil {
		return raw, nil
	}
	if _, err := exec.LookPath("xz"); err != nil {
		return "", fmt.Errorf("xz is needed to unpack the Talos image (install the xz package)")
	}
	xz := raw + ".xz"
	url := k8s.TalosImageURL(version)
	ui.Info("downloading Talos %s", version)
	c := exec.Command("wget", "-q", "--show-progress", "-O", xz+".part", url)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		os.Remove(xz + ".part")
		return "", fmt.Errorf("download failed: %s", url)
	}
	if err := os.Rename(xz+".part", xz); err != nil {
		return "", err
	}
	ui.Info("unpacking")
	if out, err := exec.Command("xz", "-d", "-f", xz).CombinedOutput(); err != nil { // leaves RAW next to it
		os.Remove(xz)
		os.Remove(raw)
		return "", fmt.Errorf("xz: %s", strings.TrimSpace(string(out)))
	}
	return raw, nil
}

// talosRun runs talosctl with the cluster's client config and returns its output.
func talosRun(tc, d string, endpoint, node string, args ...string) (string, error) {
	if node == "" {
		node = "127.0.0.1"
	}
	full := append([]string{"--talosconfig", filepath.Join(d, "talos", "talosconfig"), "-e", endpoint, "-n", node}, args...)
	out, err := exec.Command(tc, full...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// retry runs f every few seconds until it works or the time is up; the last error is returned.
func retry(what string, total time.Duration, f func() error) error {
	deadline := time.Now().Add(total)
	var err error
	for {
		if err = f(); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: %v", what, err)
		}
		time.Sleep(5 * time.Second)
	}
}

func cmdK8sCreateTalos(o talosOpts) error {
	base := registry.Base()
	d := k8s.Dir(base, o.name)
	if _, err := os.Stat(d); err == nil {
		return ui.Die("cluster '%s' already exists (vmgen k8s ls)", o.name)
	}
	tc, err := findTalosctl()
	if err != nil {
		return err
	}
	if o.version == "" {
		if o.version, err = talosLatest(); err != nil {
			return ui.Die("%v", err)
		}
	}
	nixenv.Ensure()
	raw, err := talosImage(base, o.version)
	if err != nil {
		return ui.Die("%v", err)
	}
	idx, err := k8s.FreeIndex(base)
	if err != nil {
		return ui.Die("%v", err)
	}
	api := k8s.FreeAPIPort(16000 + idx)
	if err := os.MkdirAll(filepath.Join(d, "talos"), 0o700); err != nil {
		return ui.Die("could not create cluster dir: %v", err)
	}
	fail := func(f string, a ...any) error {
		return ui.Die(f+" (the cluster is partly built: vmgen k8s rm %s -y)", append(a, o.name)...)
	}
	env := fmt.Sprintf("idx=%d\nservers=%d\nagents=%d\ndistro=talos:%s\napi=%d\nflavor=talos\n", idx, o.servers, o.agents, o.version, api)
	if err := os.WriteFile(filepath.Join(d, "cluster.env"), []byte(env), 0o644); err != nil {
		return ui.Die("could not write cluster.env: %v", err)
	}
	if err := k8s.EnsureSwitch(d); err != nil {
		return fail("%v", err)
	}

	sip := fmt.Sprintf("10.77.%d.11", idx)
	tdir := filepath.Join(d, "talos")
	common := filepath.Join(tdir, "common.yaml")
	if err := os.WriteFile(common, []byte(k8s.TalosCommonPatch(idx)), 0o600); err != nil {
		return fail("%v", err)
	}
	cpPatch := filepath.Join(tdir, "controlplane-patch.yaml")
	if err := os.WriteFile(cpPatch, []byte(k8s.TalosControlPlanePatch(idx, o.agents == 0)), 0o600); err != nil {
		return fail("%v", err)
	}
	ui.Info("generating the cluster's secrets and machine configs")
	if out, err := exec.Command(tc, "gen", "config", o.name, "https://"+sip+":6443", "--output-dir", tdir, "--install-disk", o.disk,
		"--additional-sans", "127.0.0.1", "--config-patch", "@"+common, "--config-patch-control-plane", "@"+cpPatch, "--with-docs=false", "--with-examples=false", "--force").CombinedOutput(); err != nil {
		return fail("talosctl gen config: %s", strings.TrimSpace(string(out)))
	}

	type node struct {
		vm, ip, mac, file string
		port              int
		cp                bool
	}
	var nodes []node
	for i := 1; i <= o.servers; i++ {
		nodes = append(nodes, node{vm: fmt.Sprintf("%s-s%d", o.name, i), ip: fmt.Sprintf("10.77.%d.%d", idx, 10+i), mac: fmt.Sprintf("52:54:00:77:%02x:%02x", idx, 10+i), file: "controlplane.yaml", cp: true})
	}
	for i := 1; i <= o.agents; i++ {
		nodes = append(nodes, node{vm: fmt.Sprintf("%s-a%d", o.name, i), ip: fmt.Sprintf("10.77.%d.%d", idx, 20+i), mac: fmt.Sprintf("52:54:00:77:%02x:%02x", idx, 20+i), file: "worker.yaml"})
	}

	for k := range nodes {
		n := &nodes[k]
		ui.Info("node %d/%d: %s (%s, %s)", k+1, len(nodes), n.vm, map[bool]string{true: "control plane", false: "worker"}[n.cp], n.ip)
		if err := talosCreateVM(base, d, n.vm, raw, n.mac, o, o.ram, k == 0, api, &n.port); err != nil {
			return fail("%v", err)
		}
	}

	for _, n := range nodes {
		ep := "127.0.0.1:" + strconv.Itoa(n.port)
		patch := filepath.Join(tdir, n.vm+".patch.yaml")
		_ = os.WriteFile(patch, []byte(k8s.TalosNodePatch(n.ip, n.mac)), 0o600)
		ui.Info("configuring %s (Talos needs a minute or two to boot first)", n.vm)
		err := retry("apply-config", 6*time.Minute, func() error {
			out, err := exec.Command(tc, "apply-config", "--insecure", "-n", ep, "-e", ep, "-f", filepath.Join(tdir, n.file), "--config-patch", "@"+patch).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%s", strings.TrimSpace(string(out)))
			}
			return nil
		})
		if err != nil {
			return fail("%v", err)
		}
	}

	ep1 := "127.0.0.1:" + strconv.Itoa(nodes[0].port)
	node1 := nodes[0].ip
	ui.Info("bootstrapping etcd and Kubernetes")
	if err := retry("bootstrap", 8*time.Minute, func() error {
		out, err := talosRun(tc, d, ep1, node1, "bootstrap")
		if err != nil && strings.Contains(out, "AlreadyExists") {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s", out)
		}
		return nil
	}); err != nil {
		return fail("%v", err)
	}

	kc := filepath.Join(d, "kubeconfig")
	if err := retry("kubeconfig", 10*time.Minute, func() error {
		out, err := talosRun(tc, d, ep1, node1, "kubeconfig", kc, "--force")
		if err != nil {
			return fmt.Errorf("%s", out)
		}
		return nil
	}); err != nil {
		return fail("%v", err)
	}
	cfg, err := os.ReadFile(kc)
	if err != nil {
		return fail("could not read the kubeconfig: %v", err)
	}
	if err := os.WriteFile(kc, []byte(k8s.RewriteTalosKubeconfig(string(cfg), sip, api)), 0o600); err != nil {
		return fail("%v", err)
	}
	ui.Info("waiting for the Kubernetes API on 127.0.0.1:%d (the control plane needs a few minutes after bootstrap)", api)
	if err := waitAPI(fmt.Sprintf("127.0.0.1:%d", api), 10*time.Minute, 5*time.Second); err != nil {
		ui.Warn("the nodes are configured and etcd is bootstrapped, but the API is not answering yet: %v", err)
		ui.Warn("check progress with: vmgen k8s talosctl %s health   (or: ... service)", o.name)
		return nil
	}
	ui.OK("cluster %s is up: %d Talos nodes (%s). Use it:  vmgen k8s kubectl %s get nodes   (talosctl: vmgen k8s talosctl %s version)", o.name, len(nodes), o.version, o.name, o.name)
	return nil
}

// talosCreateVM makes one Talos VM from the shared raw image and boots it (no cloud-init, no ssh).
func talosCreateVM(base, clusterDir, name, raw, mac string, o talosOpts, ram string, first bool, api int, port *int) error {
	if ram == "" {
		ram = "2G"
	}
	if msg := registry.NameError(base, name); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	vmDir := filepath.Join(base, name)
	if err := os.Mkdir(vmDir, 0o700); err != nil {
		return err
	}
	disk := filepath.Join(vmDir, "disk.qcow2")
	if out, err := exec.Command("qemu-img", "convert", "-O", "qcow2", raw, disk).CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img convert: %s", strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("qemu-img", "resize", disk, o.size).CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img resize: %s", strings.TrimSpace(string(out)))
	}
	p := registry.PickPort(base, name)
	*port = p
	fwd := ""
	var fw []string
	if first {
		fwd = fmt.Sprintf("%d:6443", api)
		fw = []string{fwd}
	}
	m := &registry.Meta{
		Name: name, Distro: "talos", Tag: "talos-" + o.version, Port: strconv.Itoa(p), CPUs: o.cpus, RAM: ram, Size: o.size,
		FwdStr: fwd, Created: time.Now().Format("2006-01-02T15:04:05-07:00"), Kind: "talos", Installed: "1",
		NIC: fmt.Sprintf("%s/sw.sock,%s", clusterDir, mac),
	}
	if err := registry.WriteConf(base, m, fw); err != nil {
		return err
	}
	if err := m.Write(base); err != nil {
		return err
	}
	if err := vmrun.Start(base, m); err != nil {
		if b, e := os.ReadFile(filepath.Join(vmDir, "vmgen.log")); e == nil {
			fmt.Fprintln(os.Stderr, strings.TrimSpace(string(b)))
		}
		return fmt.Errorf("quickemu failed to start %s", name)
	}
	return nil
}

// cmdK8sTalosctl runs talosctl against a Talos cluster: vmgen k8s talosctl NAME ARGS...
func cmdK8sTalosctl(args []string) error {
	base := registry.Base()
	want := ""
	var rest []string
	if len(args) > 0 {
		want, rest = args[0], args[1:]
	}
	name, err := k8s.PickCluster(base, want, "talosctl")
	if err != nil {
		return err
	}
	c, err := k8s.Load(base, name)
	if err != nil {
		return ui.Die("%v", err)
	}
	if c.Flavor != "talos" {
		return ui.Die("%s is not a Talos cluster", name)
	}
	m, err := registry.Load(base, name+"-s1")
	if err != nil {
		return ui.Die("%v", err)
	}
	tc, err := findTalosctl()
	if err != nil {
		return err
	}
	ep := "127.0.0.1:" + m.Port
	cmd := exec.Command(tc, append([]string{"--talosconfig", filepath.Join(c.Dir, "talos", "talosconfig"), "-e", ep, "-n", "127.0.0.1"}, rest...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// waitAPI waits until the Kubernetes API server answers HTTPS on addr. Any HTTP reply counts (an
// anonymous request may be refused); a reset or EOF means the guest is not listening yet.
func waitAPI(addr string, total, every time.Duration) error {
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, // liveness only; no credentials are sent
	}
	deadline := time.Now().Add(total)
	for {
		resp, err := client.Get("https://" + addr + "/readyz")
		if err == nil {
			resp.Body.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no answer from %s after %s (last error: %v)", addr, total, err)
		}
		time.Sleep(every)
	}
}
