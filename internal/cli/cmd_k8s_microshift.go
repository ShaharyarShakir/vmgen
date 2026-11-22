package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"vmgen/internal/k8s"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

// microshiftOpts holds options for `vmgen k8s create NAME --microshift`.
type microshiftOpts struct {
	name   string
	distro string
	cpus   string
	ram    string
	size   string
}

func cmdK8sCreateMicroShift(o microshiftOpts) error {
	base := registry.Base()
	d := k8s.Dir(base, o.name)
	if _, err := os.Stat(d); err == nil {
		return ui.Die("cluster '%s' already exists (vmgen k8s ls)", o.name)
	}

	catalogDistro, err := k8s.ResolveMicroShiftDistro(o.distro)
	if err != nil {
		return ui.Die("%v", err)
	}

	if o.cpus == "" {
		o.cpus = "2"
	}
	if o.ram == "" {
		o.ram = "4G"
	}
	if o.size == "" {
		o.size = "25G"
	}

	idx, err := k8s.FreeIndex(base)
	if err != nil {
		return ui.Die("%v", err)
	}
	api := k8s.FreeAPIPort(16000 + idx)

	if err := os.MkdirAll(d, 0o755); err != nil {
		return ui.Die("could not create cluster directory: %v", err)
	}

	fail := func(format string, args ...any) error {
		_ = os.RemoveAll(d)
		return ui.Die(format, args...)
	}

	env := fmt.Sprintf("idx=%d\nservers=1\nagents=0\ndistro=%s\napi=%d\nflavor=microshift\n", idx, catalogDistro, api)
	if err := os.WriteFile(filepath.Join(d, "cluster.env"), []byte(env), 0o644); err != nil {
		return fail("could not write cluster.env: %v", err)
	}

	if err := k8s.EnsureSwitch(d); err != nil {
		return fail("could not start network switch: %v", err)
	}

	vm := fmt.Sprintf("%s-s1", o.name)
	ip := fmt.Sprintf("10.77.%d.11", idx)
	mac := fmt.Sprintf("52:54:00:77:%02x:0b", idx)

	scriptContent := k8s.MicroShiftProvisionScript(ip, mac, idx, "127.0.0.1")
	tmpScript, err := os.CreateTemp("", "vmgen-microshift-*.sh")
	if err != nil {
		return fail("could not create temporary script: %v", err)
	}
	defer os.Remove(tmpScript.Name())

	if _, err := tmpScript.WriteString(scriptContent); err != nil {
		_ = tmpScript.Close()
		return fail("could not write temporary script: %v", err)
	}
	_ = tmpScript.Close()

	ui.Info("creating MicroShift node %s (%s, %s CPU, %s RAM, %s disk)", vm, catalogDistro, o.cpus, o.ram, o.size)

	createArgs := []string{
		"-d", catalogDistro,
		"-n", vm,
		"-c", o.cpus,
		"-r", o.ram,
		"-s", o.size,
		"-f", fmt.Sprintf("%d:6443", api),
		"--nic", fmt.Sprintf("%s/sw.sock,%s", d, mac),
		"-S", tmpScript.Name(),
		"-y",
	}

	if err := cmdCreate(createArgs); err != nil {
		return fail("could not create node VM: %v", err)
	}

	m, err := registry.Load(base, vm)
	if err != nil {
		return fail("could not load node metadata: %v", err)
	}

	ui.Info("waiting for %s to finish boot and provision MicroShift...", vm)

	kcPath := filepath.Join(d, "kubeconfig")
	err = retry("microshift-kubeconfig", 10*time.Minute, func() error {
		if !vmrun.Listening(m) {
			return fmt.Errorf("node %s is not running", vm)
		}

		c := exec.Command("ssh", append(vmrun.SSHArgs(m, "-o", "ConnectTimeout=5", "-o", "BatchMode=yes"),
			"sudo", "cat", "/var/lib/microshift/resources/kubeadmin/kubeconfig")...)
		out, err := c.Output()
		if err != nil {
			return fmt.Errorf("waiting for kubeconfig (microshift initializing)")
		}

		rewritten, err := k8s.RewriteMicroShiftKubeconfig(out, o.name, api)
		if err != nil {
			return fmt.Errorf("rewrite kubeconfig: %w", err)
		}

		return os.WriteFile(kcPath, []byte(rewritten), 0o600)
	})

	if err != nil {
		return fail("timed out waiting for MicroShift kubeconfig: %v\nCheck logs with: vmgen ssh %s -- sudo tail -n 80 /var/log/vmgen-microshift.log", err, vm)
	}

	ui.OK("cluster %s is up (MicroShift single-node on %s). API: https://127.0.0.1:%d", o.name, catalogDistro, api)
	ui.Info("Use it:  vmgen k8s kubectl %s get nodes   (or: export KUBECONFIG=%s)", o.name, kcPath)
	return nil
}
