package lab

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCatalogIsConsistent(t *testing.T) {
	if len(Attackers) != 3 {
		t.Fatalf("want 3 attackers, got %d", len(Attackers))
	}
	ids := map[string]bool{}
	for _, tg := range Targets {
		if ids[tg.ID] {
			t.Errorf("duplicate target %s", tg.ID)
		}
		ids[tg.ID] = true
		if !tg.VM && len(tg.Ports) == 0 {
			t.Errorf("%s publishes nothing", tg.ID)
		}
		if tg.Note == "" || tg.Start == "" {
			t.Errorf("%s needs a beginner note and a first step", tg.ID)
		}
	}
	if !Kinds[0].Ready || Kinds[0].ID != "cyber" {
		t.Error("cyber should be the first, ready kind")
	}
}

func TestNamesAndTargets(t *testing.T) {
	for _, ok := range []string{"sec", "my-lab1"} {
		if !ValidName(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "Sec", "a b", "-x", "a_b", strings.Repeat("a", 40)} {
		if ValidName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	got, err := ParseTargets("dvwa, juice-shop,dvwa")
	if err != nil || len(got) != 2 || got[0] != "dvwa" {
		t.Fatal(got, err)
	}
	if _, err := ParseTargets("dvwa,nope"); err == nil {
		t.Fatal("accepted unknown target")
	}
}

func TestSaveLoadAndPorts(t *testing.T) {
	base := t.TempDir()
	ports, err := AllocPorts(base, []string{"juice-shop", "webgoat", "windows"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ports) != 3 { // juice 1 + webgoat 2, windows is a VM
		t.Fatalf("ports %v", ports)
	}
	l := &Lab{Name: "sec", Kind: "cyber", Attacker: "kali", Targets: []string{"juice-shop", "webgoat"}, Ports: ports}
	if err := l.Save(base); err != nil {
		t.Fatal(err)
	}
	got, err := Load(base, "sec")
	if err != nil || got.Attacker != "kali" || len(got.Targets) != 2 || got.HostPort("juice-shop", 3000) != 18000 {
		t.Fatalf("%+v %v", got, err)
	}
	// a second lab never reuses the first one's ports
	p2, _ := AllocPorts(base, []string{"dvwa"}, false)
	if p2["dvwa/80"] == "18000" || p2["dvwa/80"] == "18001" || p2["dvwa/80"] == "18002" {
		t.Fatalf("port reused: %v", p2)
	}
	if n := Names(base); len(n) != 1 || n[0] != "sec" {
		t.Fatal(n)
	}
}

func TestRunArgsBindLoopbackOnly(t *testing.T) {
	l := &Lab{Name: "sec", Ports: map[string]string{"juice-shop/3000": "18000"}}
	tg, _ := TargetByID("juice-shop")
	a := strings.Join(l.RunArgs(tg), " ")
	for _, w := range []string{"--name vmgen-lab-sec-juice-shop", "-p 127.0.0.1:18000:3000", "--label vmgen.lab=sec", "--memory 768m", "docker.io/bkimminich/juice-shop"} {
		if !strings.Contains(a, w) {
			t.Errorf("missing %q in %s", w, a)
		}
	}
}

func TestMemoryEstimateAndStates(t *testing.T) {
	if n := RAMNeededMB("kali", []string{"juice-shop", "dvwa"}, false); n != 4096+768+512 {
		t.Fatal(n)
	}
	m := ParseContainerStates("vmgen-lab-sec-dvwa|Running\nvmgen-lab-sec-x|exited\n")
	if m["vmgen-lab-sec-dvwa"] != "running" || m["vmgen-lab-sec-x"] != "exited" {
		t.Fatal(m)
	}
	if FromAttacker(18000) != "10.0.2.2:18000" {
		t.Fatal("attacker address")
	}
}

func privateLab(t *testing.T) *Lab {
	ports, err := AllocPorts(t.TempDir(), []string{"juice-shop", "dvwa", "metasploitable2", "windows"}, true)
	if err != nil {
		t.Fatal(err)
	}
	return &Lab{Name: "sec", Kind: "cyber", Attacker: "kali", Targets: []string{"juice-shop", "dvwa", "metasploitable2", "windows"}, Ports: ports, Net: "private", Idx: 3}
}

func TestPrivateAddresses(t *testing.T) {
	l := privateLab(t)
	want := map[string]string{"juice-shop": "10.88.3.21", "dvwa": "10.88.3.22", "metasploitable2": "10.88.3.23", "windows": "10.88.3.41"}
	for id, ip := range want {
		if got := l.TargetIP(id); got != ip {
			t.Errorf("%s: %s, want %s", id, got, ip)
		}
	}
	if l.AttackerIP() != "10.88.3.10" || l.AttackerMAC() != "52:54:00:88:03:0a" || l.TargetsMAC() != "52:54:00:88:03:14" || l.VMTargetMAC("windows") != "52:54:00:88:03:29" {
		t.Errorf("%s %s %s %s", l.AttackerIP(), l.AttackerMAC(), l.TargetsMAC(), l.VMTargetMAC("windows"))
	}
	if len(l.Ports) != 3 { // only web ports reach this computer: juice, dvwa, metasploitable web
		t.Errorf("web ports only: %v", l.Ports)
	}
	if !l.Private() || !l.HasContainers() {
		t.Error("private lab with containers")
	}
}

func TestTargetsScript(t *testing.T) {
	l := privateLab(t)
	s := l.TargetsScript()
	for _, w := range []string{
		`macaddress: "52:54:00:88:03:14"`, "- 10.88.3.20/24", "- 10.88.3.21/24", "- 10.88.3.23/24", "docker.io",
		"-p 10.88.3.21:3000:3000", "-p 10.88.3.23:21:21", "-p 10.88.3.23:445:445", "--restart unless-stopped", "--name vmgen-lab-sec-dvwa",
	} {
		if !strings.Contains(s, w) {
			t.Errorf("script lacks %q", w)
		}
	}
	if strings.Contains(s, "10.88.3.41/24") {
		t.Error("the Windows VM has its own machine, not an address on the targets machine")
	}
	if !strings.Contains(s, "-p $USERIP:") {
		t.Error("web targets must also be published for this computer")
	}
	if f := l.Forwards(); len(f) != 3 || !strings.Contains(f[0], ":") {
		t.Errorf("forwards %v", f)
	}
	if err := exec.Command("bash", "-n", "/dev/stdin").Run(); err != nil { // bash exists
		t.Skip("no bash")
	}
	c := exec.Command("bash", "-n")
	c.Stdin = strings.NewReader(s)
	if out, err := c.CombinedOutput(); err != nil {
		t.Errorf("script does not parse: %s", out)
	}
	if !strings.Contains(l.AttackerNetCmd(), "10.88.3.10/24") || !strings.Contains(l.FedoraScriptPrivate(), "nmcli") {
		t.Error("attacker address command")
	}
}

func TestPrivateRAM(t *testing.T) {
	// containers 768+512 MB + 1 GB system -> 3 GB machine, plus Kali 4 GB
	if n := RAMNeededMB("kali", []string{"juice-shop", "dvwa"}, true); n != 4096+3072 {
		t.Fatal(n)
	}
}
