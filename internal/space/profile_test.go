package space

import (
	"strings"
	"testing"

	"vmgen/internal/toolchain"
)

func TestProfilesAreWellFormed(t *testing.T) {
	if len(Profiles()) < 5 {
		t.Fatal("too few profiles")
	}
	for _, p := range Profiles() {
		if p.Name == "" || p.Desc == "" {
			t.Errorf("%+v", p)
		}
		if len(p.Tools) == 0 && p.Kind == "" {
			t.Errorf("%s does nothing", p.Name)
		}
		if p.Kind != "" && p.Kind != "c" && p.Kind != "kernel" && p.Kind != "mcu" {
			t.Errorf("%s: unknown kind %q", p.Name, p.Kind)
		}
		// every language server a profile asks for must be known to the toolchain package
		if p.LSP == "auto" {
			names, unknown := toolchain.LSPTools("auto", strings.Join(p.Tools, " "))
			if len(unknown) != 0 || len(names) == 0 {
				t.Errorf("%s: auto gives no language server for %v", p.Name, p.Tools)
			}
		}
	}
	if _, err := GetProfile("nope"); err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("%v", err)
	}
}

func TestProfileApplyAddsAndNeverRemoves(t *testing.T) {
	p, _ := GetProfile("web")
	sel := Selection{Tools: "golang node", Packages: "jq", Services: "redis"}
	if err := p.Apply(&sel); err != nil {
		t.Fatal(err)
	}
	if sel.Tools != "node golang" || sel.Packages != "jq" || sel.Services != "redis" || sel.LSP != "auto" || !sel.NoDetect {
		t.Fatalf("%+v", sel)
	}
	sel = Selection{LSP: "gopls", Distro: "arch"}
	p.Apply(&sel)
	if sel.LSP != "gopls" || sel.Distro != "arch" {
		t.Fatalf("explicit values must win: %+v", sel)
	}
}

func TestKernelProfileDefaultsDistroAndRefusesOtherKind(t *testing.T) {
	p, _ := GetProfile("kernel")
	sel := Selection{}
	if err := p.Apply(&sel); err != nil || sel.Kind != "kernel" || sel.Distro != "ubuntu:24.04" || !sel.NoDetect {
		t.Fatalf("%+v %v", sel, err)
	}
	sel = Selection{Distro: "debian"}
	p.Apply(&sel)
	if sel.Distro != "debian" {
		t.Error("an explicit distro must win")
	}
	if err := p.Apply(&Selection{Kind: "c"}); err == nil {
		t.Error("a profile and a different --kind must be an error")
	}
	c, _ := GetProfile("c")
	if err := c.Apply(&Selection{Kind: "cpp"}); err != nil {
		t.Errorf("cpp is c: %v", err)
	}
}
