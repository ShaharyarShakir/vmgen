package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/lab"
)

// fakeEngine is a "podman" that records what it is asked and reports every container as running.
func fakeEngine(t *testing.T) (log string) {
	dir := t.TempDir()
	log = filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\ncase \"$1\" in ps) for n in $FAKE_RUNNING; do echo \"$n|running\"; done;; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("VMGEN_CONTAINER_ENGINE", "podman")
	return log
}

func TestLabCreateBuildsAttackerAndTargets(t *testing.T) {
	base := t.TempDir()
	t.Setenv("VMGEN_HOME", base)
	log := fakeEngine(t)
	var created [][]string
	oc := labCreateVM
	labCreateVM = func(a []string) error { created = append(created, a); return nil }
	defer func() { labCreateVM = oc }()

	if err := cmdLab([]string{"create", "cyber", "sec", "--attacker", "fedora-security", "--targets", "juice-shop,dvwa", "--network", "simple"}); err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 || strings.Join(created[0], " ")[:30] == "" {
		t.Fatalf("created %v", created)
	}
	c := strings.Join(created[0], " ")
	for _, w := range []string{"-n sec-attacker", "-d fedora:latest", "-r 3G", "-S " + filepath.Join(base, ".labs", "sec", "attacker-setup.sh"), "-y"} {
		if !strings.Contains(c, w) {
			t.Errorf("attacker args lack %q: %s", w, c)
		}
	}
	calls, _ := os.ReadFile(log)
	for _, w := range []string{"run -d --name vmgen-lab-sec-juice-shop", "127.0.0.1:18000:3000", "vmgen-lab-sec-dvwa"} {
		if !strings.Contains(string(calls), w) {
			t.Errorf("engine calls lack %q:\n%s", w, calls)
		}
	}
	l, err := lab.Load(base, "sec")
	if err != nil || len(l.Targets) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := os.Stat(filepath.Join(base, ".labs", "sec", "attacker-setup.sh")); err != nil {
		t.Error("setup script missing")
	}

	// bad input is refused before anything is built
	created = nil
	for _, bad := range [][]string{
		{"create", "cyber", "Bad Name"},
		{"create", "cyber", "sec"}, // exists
		{"create", "cyber", "x1", "--attacker", "windows"},
		{"create", "cyber", "x2", "--targets", "nope"},
		{"create", "ansible", "x3"},
		{"create", "cyber"},
	} {
		if err := cmdLab(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if len(created) != 0 {
		t.Errorf("built machines for refused input: %v", created)
	}
}

func TestLabInstallerAttackerAndLifecycle(t *testing.T) {
	base := t.TempDir()
	t.Setenv("VMGEN_HOME", base)
	log := fakeEngine(t)
	var vmCalls []string
	oc, os_, ost, orm := labCreateVM, labStartVM, labStopVM, labRmVM
	labCreateVM = func(a []string) error { vmCalls = append(vmCalls, "create "+strings.Join(a, " ")); return nil }
	labStartVM = func(a []string) error { vmCalls = append(vmCalls, "start "+strings.Join(a, " ")); return nil }
	labStopVM = func(a []string) error { vmCalls = append(vmCalls, "stop "+strings.Join(a, " ")); return nil }
	labRmVM = func(a []string) error { vmCalls = append(vmCalls, "rm "+strings.Join(a, " ")); return nil }
	defer func() { labCreateVM, labStartVM, labStopVM, labRmVM = oc, os_, ost, orm }()

	if err := cmdLab([]string{"create", "cyber", "k", "--attacker", "kali", "--targets", "dvwa", "--network", "simple"}); err != nil {
		t.Fatal(err)
	}
	if c := vmCalls[0]; !strings.Contains(c, "-d kali") || !strings.Contains(c, "-r 4G") || !strings.Contains(c, "-s 40G") || strings.Contains(c, "-S ") {
		t.Fatalf("kali is an installer image with no setup script: %s", c)
	}
	vmCalls = nil
	if err := cmdLab([]string{"start", "k"}); err != nil {
		t.Fatal(err)
	}
	if len(vmCalls) != 1 || vmCalls[0] != "start k-attacker" {
		t.Fatalf("%v", vmCalls)
	}
	if err := cmdLab([]string{"stop", "k"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdLab([]string{"rm", "-y", "k"}); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(log)
	for _, w := range []string{"start vmgen-lab-k-dvwa", "stop -t 5 vmgen-lab-k-dvwa", "rm -f vmgen-lab-k-dvwa"} {
		if !strings.Contains(string(calls), w) {
			t.Errorf("engine calls lack %q:\n%s", w, calls)
		}
	}
	if lab.Exists(base, "k") {
		t.Error("lab record not removed")
	}
}

func TestPrivateLabBuildsOneTargetsMachineOnASwitch(t *testing.T) {
	base := t.TempDir()
	t.Setenv("VMGEN_HOME", base)
	log := fakeEngine(t)
	var vmCalls, sw []string
	oc, os_, ost, orm, osw, osd := labCreateVM, labStartVM, labStopVM, labRmVM, labSwitch, labSwitchDown
	labCreateVM = func(a []string) error { vmCalls = append(vmCalls, "create "+strings.Join(a, " ")); return nil }
	labStartVM = func(a []string) error { vmCalls = append(vmCalls, "start "+strings.Join(a, " ")); return nil }
	labStopVM = func(a []string) error { vmCalls = append(vmCalls, "stop "+strings.Join(a, " ")); return nil }
	labRmVM = func(a []string) error { return nil }
	labSwitch = func(d string) error { sw = append(sw, "up"); return nil }
	labSwitchDown = func(d string) { sw = append(sw, "down") }
	defer func() {
		labCreateVM, labStartVM, labStopVM, labRmVM, labSwitch, labSwitchDown = oc, os_, ost, orm, osw, osd
	}()

	if err := cmdLab([]string{"create", "cyber", "p", "--attacker", "fedora-security", "--targets", "juice-shop,dvwa"}); err != nil {
		t.Fatal(err)
	}
	if len(vmCalls) != 2 {
		t.Fatalf("an attacker and ONE targets machine, got %v", vmCalls)
	}
	att, tg := vmCalls[0], vmCalls[1]
	for _, w := range []string{"-n p-attacker", "--nic " + filepath.Join(base, ".labs", "p", "sw.sock") + ",52:54:00:88:01:0a"} {
		if !strings.Contains(att, w) {
			t.Errorf("attacker lacks %q: %s", w, att)
		}
	}
	for _, w := range []string{"-n p-targets", "-d ubuntu:24.04", "-r 3G", ",52:54:00:88:01:14", "-f 18000:18000", "-f 18001:18001", "targets-setup.sh"} {
		if !strings.Contains(tg, w) {
			t.Errorf("targets machine lacks %q: %s", w, tg)
		}
	}
	setup, _ := os.ReadFile(filepath.Join(base, ".labs", "p", "targets-setup.sh"))
	if !strings.Contains(string(setup), "-p 10.88.1.21:3000:3000") {
		t.Errorf("targets script:\n%s", setup)
	}
	fed, _ := os.ReadFile(filepath.Join(base, ".labs", "p", "attacker-setup.sh"))
	if !strings.Contains(string(fed), "10.88.1.10/24") {
		t.Errorf("attacker script lacks its lab address:\n%s", fed)
	}
	if calls, _ := os.ReadFile(log); strings.Contains(string(calls), "run -d") {
		t.Errorf("a private lab runs nothing on the host's engine:\n%s", calls)
	}
	vmCalls = nil
	if err := cmdLab([]string{"start", "p"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(vmCalls, "|") != "start p-targets|start p-attacker" {
		t.Errorf("targets must start before the attacker: %v", vmCalls)
	}
	vmCalls = nil
	_ = cmdLab([]string{"stop", "p"})
	if sw[len(sw)-1] != "down" {
		t.Errorf("the switch must stop with the lab: %v", sw)
	}
}
