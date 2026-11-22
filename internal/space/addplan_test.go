package space

import (
	"strings"
	"testing"
)

func kinds(steps []AddStep) string {
	var k []string
	for _, s := range steps {
		k = append(k, s.Kind+":"+s.What)
	}
	return strings.Join(k, " | ")
}

func TestPlanAddSkipsWhatIsThere(t *testing.T) {
	sp := &Space{Name: "web", Tools: "node", Packages: "jq", Services: "redis", Ports: "3000", Editor: "code-server", Extensions: "golang.go"}
	steps, err := PlanAdd(sp, AddRequest{Tools: "node golang", Packages: "jq curl", Services: "redis postgres16", Ports: "3000 8080", Editor: true, Exts: "golang.go ms-python.python"})
	if err != nil {
		t.Fatal(err)
	}
	got := kinds(steps)
	for _, want := range []string{"tools:golang", "packages:curl", "service:postgres16", "port:8080", "extensions:ms-python.python"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, not := range []string{"tools:node", "jq", "service:redis", "port:3000", "editor:", "golang.go"} {
		if strings.Contains(got, not) {
			t.Errorf("%q was planned although it is already there: %s", not, got)
		}
	}
	if steps2, _ := PlanAdd(sp, AddRequest{}); len(steps2) != 0 {
		t.Errorf("an empty request must plan nothing: %v", steps2)
	}
}

func TestPlanAddRefusesBadInput(t *testing.T) {
	sp := &Space{Name: "web", Services: "postgres"}
	for name, r := range map[string]AddRequest{
		"tool":            {Tools: "node;id"},
		"package option":  {Packages: "--allow-unauthenticated"},
		"package shell":   {Packages: "$(id)"},
		"extension":       {Exts: "--x.y", Editor: true},
		"service":         {Services: "nope"},
		"second postgres": {Services: "pgvector16"},
		"low port":        {Ports: "80"},
		"port text":       {Ports: "80;id"},
		"unknown profile": {Profile: "nope"},
		"unknown lsp":     {LSP: "notaserver"},
		"extension no ed": {Exts: "golang.go"},
	} {
		if _, err := PlanAdd(sp, r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// "node@20" style tool specs stay valid
	if _, err := PlanAdd(&Space{Name: "x"}, AddRequest{Tools: "node@20 golang"}); err != nil {
		t.Errorf("%v", err)
	}
}

func TestPlanAddProfileLSPAndExtras(t *testing.T) {
	sp := &Space{Name: "g"}
	steps, err := PlanAdd(sp, AddRequest{Profile: "go", Extras: true, SSH: true})
	if err != nil {
		t.Fatal(err)
	}
	got := kinds(steps)
	if !strings.Contains(got, "tools:golang gopls") && !strings.Contains(got, "golang") {
		t.Fatalf("%s", got)
	}
	if !strings.Contains(got, "extras:ripgrep fzf neovim gcc make unzip") || !strings.Contains(got, "ssh:") {
		t.Fatalf("%s", got)
	}
	sp2 := &Space{Name: "g", Packages: "ripgrep fzf neovim gcc make unzip"}
	steps, _ = PlanAdd(sp2, AddRequest{Extras: true})
	if len(steps) != 0 {
		t.Errorf("extras already there: %v", steps)
	}
	k, _ := PlanAdd(&Space{Name: "k"}, AddRequest{Profile: "kernel"})
	if !strings.Contains(kinds(k), "profile-kind:kernel") {
		t.Errorf("%s", kinds(k))
	}
}
