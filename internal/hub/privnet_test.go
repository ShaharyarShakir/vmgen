package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These run the real scripts with fake system tools. They do not prove what nftables, systemd or SELinux do.

func fakeTools(t *testing.T, log string, names ...string) string {
	bin := t.TempDir()
	for _, n := range names {
		body := "#!/bin/sh\necho \"" + n + " $*\" >> " + log + "\n"
		switch n {
		case "nft":
			body += "cat >> " + log + "\n"
		case "machinectl":
			body += "[ \"$1\" = show ] && exit 1\nexit 0\n"
		case "systemctl":
			body += "[ \"$1\" = is-active ] && exit 1\nexit 0\n"
		}
		os.WriteFile(filepath.Join(bin, n), []byte(body), 0o755)
	}
	return bin
}

func run(t *testing.T, script, bin string, env ...string) string {
	t.Helper()
	c := exec.Command("bash", "-c", script)
	c.Env = append(append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH")), env...)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return string(out)
}

func TestPrepareSpace(t *testing.T) {
	root, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	bin := fakeTools(t, log, "systemctl", "machinectl", "semodule")
	conf := filepath.Join(root, "etc/systemd/nspawn/sp-a.nspawn")
	os.MkdirAll(filepath.Dir(conf), 0o755)
	os.WriteFile(conf, []byte("[Network]\nNamespacePath=/proc/1/ns/net\n[Files]\nBind=/mnt/host\nBind=/mnt/host/p:/workspace\n"), 0o644)
	out := run(t, prepareSpaceScript("sp-a"), bin, "VMGEN_ROOT="+root)
	if !strings.Contains(out, "VMGEN:NET=PRIVATE") || !strings.Contains(out, "VMGEN:HOMEBIND=REMOVED") {
		t.Fatalf("%q", out)
	}
	b, _ := os.ReadFile(conf)
	if string(b) != "[Network]\nNamespacePath=/run/netns/vmg-sp-a\n[Files]\nBind=/mnt/host/p:/workspace\n" {
		t.Fatalf("conf %q", b)
	}
	if out := run(t, prepareSpaceScript("sp-a"), bin, "VMGEN_ROOT="+root); out != "" {
		t.Fatalf("second run changed something: %q", out)
	}
	// a config with no namespace line at all must fail, not start with whatever it has
	os.WriteFile(conf, []byte("[Exec]\nBoot=yes\n"), 0o644)
	c := exec.Command("bash", "-c", prepareSpaceScript("sp-a"))
	c.Env = append(os.Environ(), "VMGEN_ROOT="+root, "PATH="+bin+":"+os.Getenv("PATH"))
	if c.Run() == nil {
		t.Error("a config without a private network was accepted")
	}
}

func TestNetScriptRulesAndNumbers(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	bin := fakeTools(t, log, "ip", "nft", "sysctl", "nmcli", "nsenter")
	state := t.TempDir()
	up := func(m string) {
		c := exec.Command("bash", "privnet.sh", "up", m)
		c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "VMGEN_NET_STATE="+state)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	up("sp-a")
	up("sp-b")
	up("sp-a")
	a, _ := os.ReadFile(filepath.Join(state, "sp-a"))
	b, _ := os.ReadFile(filepath.Join(state, "sp-b"))
	if string(a) != "1\n" || string(b) != "2\n" {
		t.Fatalf("numbers %q %q", a, b)
	}
	l, _ := os.ReadFile(log)
	s := string(l)
	for _, want := range []string{"10.0.0.0/8", "192.168.0.0/16", "100.64.0.0/10", `iifname "vg-*" drop`, `oifname "vg-*" drop`, "masquerade"} {
		if !strings.Contains(s, want) {
			t.Errorf("rules lack %q", want)
		}
	}
	if strings.Index(s, "nft -f") > strings.Index(s, "ip link add") {
		t.Error("the firewall must be loaded before the link exists")
	}
	if exec.Command("bash", "privnet.sh", "up", "../x").Run() == nil {
		t.Error("bad name accepted")
	}
}

func TestBridgeScript(t *testing.T) {
	units, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	bin := fakeTools(t, log, "systemctl")
	os.WriteFile(filepath.Join(bin, "machinectl"), []byte("#!/bin/sh\n[ \"$2\" != sp-off ]\n"), 0o755)
	off, _ := BridgeScript("sp-off", []Bridge{{Port: 1234}})
	run(t, off, bin, "VMGEN_UNITS="+units)
	if left, _ := os.ReadDir(units); len(left) != 0 {
		t.Fatalf("a stopped machine got bridges: %v", left)
	}
	s, err := BridgeScript("sp-a", []Bridge{{Port: 3000}, {Port: 5432, Out: true}, {Port: 6443, Out: true, Target: "10.0.2.2:6443"}})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, bin, "VMGEN_UNITS="+units)
	read := func(f string) string { b, _ := os.ReadFile(filepath.Join(units, f)); return string(b) }
	if in := read("vmgen-in-3000.socket"); strings.Contains(in, "NetworkNamespacePath") {
		t.Errorf("an in bridge listens in the hub: %s", in)
	}
	if in := read("vmgen-in-3000.socket"); !strings.Contains(in, "BindsTo=systemd-nspawn@sp-a.service") || !strings.Contains(in, "DefaultDependencies=no") {
		t.Errorf("a bridge closes with its machine and has no ordering cycle: %s", in)
	}
	if v := read("vmgen-in-3000.service"); !strings.Contains(v, "NetworkNamespacePath=/run/netns/vmg-sp-a") {
		t.Errorf("an in bridge connects inside the space: %s", v)
	}
	if o := read("vmgen-out-sp-a-5432.socket"); !strings.Contains(o, "NetworkNamespacePath=/run/netns/vmg-sp-a") {
		t.Errorf("an out bridge listens in the space: %s", o)
	}
	if v := read("vmgen-out-sp-a-6443.service"); !strings.Contains(v, "proxyd 10.0.2.2:6443") || strings.Contains(v, "NetworkNamespacePath") {
		t.Errorf("out service: %s", v)
	}
	for _, bad := range []Bridge{{Port: 0}, {Port: 1, Out: true, Target: "192.168.1.1:22"}, {Port: 1, Out: true, Target: "127.0.0.1:1;rm"}} {
		if _, err := BridgeScript("sp-a", []Bridge{bad}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := BridgeScript("a b", nil); err == nil {
		t.Error("bad machine accepted")
	}
}

func TestStopBridge(t *testing.T) {
	units, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	bin := fakeTools(t, log, "systemctl")
	for f, head := range map[string]string{"vmgen-in-80": "# sp-other", "vmgen-out-sp-a-80": "# sp-a", "vmgen-in-81": "# sp-a"} {
		os.WriteFile(filepath.Join(units, f+".socket"), []byte(head+"\n"), 0o644)
		os.WriteFile(filepath.Join(units, f+".service"), nil, 0o644)
	}
	s, err := StopBridgeScript("sp-a", 80)
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, bin, "VMGEN_UNITS="+units)
	left, _ := filepath.Glob(filepath.Join(units, "*.socket"))
	if len(left) != 2 { // another space's port 80 and our port 81 stay
		t.Fatalf("%v", left)
	}
	l, _ := os.ReadFile(log)
	if !strings.Contains(string(l), "stop vmgen-out-sp-a-80.socket vmgen-out-sp-a-80.service") {
		t.Fatalf("the proxy process must be stopped too: %s", l)
	}
}
