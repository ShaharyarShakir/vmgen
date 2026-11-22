package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/space"
)

func TestSpaceEnvLines(t *testing.T) {
	sp := &space.Space{Name: "my-app", SvcPorts: "postgres:5433 redis:6379", Display: "vnc", DPort: "6081"}
	got := strings.Join(space.EnvLines(sp), "\n")
	for _, want := range []string{
		"DATABASE_URL=postgresql://dev:dev@127.0.0.1:5433/my_app", "PGPORT=5433", "PGDATABASE=my_app",
		"REDIS_URL=redis://127.0.0.1:6379", "DISPLAY=:2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if l := space.EnvLines(&space.Space{Name: "x"}); len(l) != 0 {
		t.Errorf("no services must give no variables, got %v", l)
	}
}

func TestSvcPairsRoundTrip(t *testing.T) {
	sp := &space.Space{}
	space.SetSvcPairs(sp, [][2]string{{"postgres", "5432"}, {"redis", "6380"}})
	if sp.Services != "postgres redis" || sp.SvcPorts != "postgres:5432 redis:6380" {
		t.Fatalf("got %q / %q", sp.Services, sp.SvcPorts)
	}
	if p := space.SvcPairs(sp); len(p) != 2 || p[1] != [2]string{"redis", "6380"} {
		t.Fatalf("pairs: %v", p)
	}
}

func TestEverySvcIsDefined(t *testing.T) {
	for _, n := range space.SvcList {
		d, ok := space.SvcLookup(n)
		if !ok || d.Image == "" || d.CPort == 0 || d.Vol == "" || d.Exp == nil {
			t.Errorf("service %s is incomplete: %+v", n, d)
		}
	}
	if _, ok := space.SvcLookup("nope"); ok {
		t.Error("unknown service accepted")
	}
}

func TestDisplayScriptIsValidBash(t *testing.T) {
	f := filepath.Join(t.TempDir(), "d.sh")
	if err := os.WriteFile(f, []byte(displayScript("dev", 6081)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", f).CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v\n%s", err, out)
	}
	s := displayScript("dev", 6081)
	for _, want := range []string{"Xvfb :2 ", "-rfbport 5902", "127.0.0.1:6081 127.0.0.1:5902", "User=dev"} {
		if !strings.Contains(s, want) {
			t.Errorf("display script lacks %q", want)
		}
	}
}

func TestKubeServerRewrite(t *testing.T) {
	in := "clusters:\n- cluster:\n    server: https://127.0.0.1:6443\n"
	out := kubeServerRE.ReplaceAllString(in, "${1}server: https://10.0.2.2:${3}\n${1}tls-server-name: localhost")
	if !strings.Contains(out, "server: https://10.0.2.2:6443\n    tls-server-name: localhost") {
		t.Fatalf("got %q", out)
	}
}

func TestCleanMachineOut(t *testing.T) {
	got := cleanMachineOut("Connected to machine sp-x. Press ^] three times within 1s to exit session.\nhello\nConnection to machine sp-x terminated.\n")
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}
