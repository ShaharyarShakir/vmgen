package envs

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These check what the files mean and what script is written. No container is made here.
func TestPresetsAndServices(t *testing.T) {
	for _, n := range SetNames() {
		if Sets[n].About == "" {
			t.Error(n, "has no about line")
		}
		if len(Sets[n].Checks) == 0 {
			t.Error(n, "has no check line")
		}
	}
	all, err := expand([]string{"tauri,speech"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"libwebkit2gtk-4.1-dev", "waypipe", "pulseaudio", "libasound2-dev"} {
		if !slices.Contains(all.Packages, p) {
			t.Error("tauri,speech lacks", p)
		}
	}
	if !slices.Contains(all.Tools, "rust@stable") || !slices.Contains(all.Tools, "node@22") {
		t.Error("tauri brings rust and node:", all.Tools)
	}
	if err := checkServices([]string{"postgres", "redis"}); err != nil {
		t.Error(err)
	}
	if checkServices([]string{"nope"}) == nil {
		t.Error("unknown service accepted")
	}
}

func TestUserFiles(t *testing.T) {
	sets, services := mustBuiltin()
	dir := t.TempDir()
	write := func(name, text string) {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("services/web.service", "image: docker.io/library/nginx:alpine\nport: 8080\nenv: A=it's $(x)\n")
	write("presets/app.preset", "# mine\nabout: my app\ninclude: rust\napt: jq\nservices: web redis\n")
	write("presets/bad.preset", "apt: a;rm\n")
	write("presets/loop.preset", "include: loop\n")
	err := load(os.DirFS(dir), sets, services)
	if err == nil || !strings.Contains(err.Error(), "bad.preset") || !strings.Contains(err.Error(), "loop.preset") {
		t.Fatal("the bad files must be named:", err)
	}
	app := sets["app"]
	if !slices.Contains(app.Tools, "rust@stable") || !slices.Equal(app.Services, []string{"web", "redis"}) {
		t.Error("app:", app)
	}
	if _, ok := sets["bad"]; ok {
		t.Error("a file with a mistake was loaded")
	}
}

func TestMorePorts(t *testing.T) {
	sets, services := mustBuiltin()
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "services"), 0o755)
	for n, ports := range map[string]string{"good": "8001 8002", "word": "80x1", "low": "80", "high": "70000", "same": "8000", "twice": "8001 8001"} {
		text := "image: docker.io/library/nginx:alpine\nport: 8000\nports: " + ports + "\n"
		if err := os.WriteFile(filepath.Join(dir, "services", n+".service"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	err := load(os.DirFS(dir), sets, services)
	for _, n := range []string{"word", "low", "high", "same", "twice"} {
		if _, ok := services[n]; ok || err == nil || !strings.Contains(err.Error(), n+".service") {
			t.Error(n, "must be left out and named:", err)
		}
	}
	if p := services["good"].AllPorts(); !slices.Equal(p, []int{8000, 8001, 8002}) {
		t.Error(p)
	}
	Services["zz-web"] = Service{Image: "x", Port: 8080, Ports: []int{8025}}
	defer delete(Services, "zz-web")
	if err := CheckServices([]string{"mailpit", "zz-web"}); err == nil || !strings.Contains(err.Error(), "8025") {
		t.Error("a clash on a second port was accepted:", err)
	}
	if CheckServices([]string{"mysql", "mariadb"}) == nil {
		t.Error("mysql and mariadb use one port")
	}
	if err := CheckServices([]string{"mysql", "rabbitmq", "nats", "mailpit", "meilisearch", "rustfs", "postgres", "redis", "mongodb"}); err != nil {
		t.Error(err)
	}
	if s := servicesScript([]string{"rabbitmq"}, nil); !strings.Contains(s, "-p 5672:5672 -p 15672:15672") {
		t.Error("the pod lacks the second port")
	}
}

// Machines made before there were more ports must keep their pod, so its mark for these lists may not change.
func TestServicesMarkStays(t *testing.T) {
	for mark, list := range map[string][]string{
		"343d642dd1a3e129": {"mariadb", "mongodb", "postgres", "redis"}, "0273ac4f3a3ab218": {"redis"}} {
		if !strings.Contains(servicesScript(list, nil), "--label vmgen="+mark+" ") {
			t.Error(list, "would make its pod again")
		}
	}
}

func TestServicesScript(t *testing.T) {
	s := servicesScript([]string{"redis", "postgres"}, nil)
	for _, want := range []string{"-p 5432:5432 -p 6379:6379", "--name postgres", "vmgen-redis:/data", "podman pod start vmgen"} {
		if !strings.Contains(s, want) {
			t.Error("script lacks", want)
		}
	}
	if s != servicesScript([]string{"postgres", "redis"}, nil) {
		t.Error("the order asked for must not remake the pod")
	}
	for _, list := range [][]string{nil, {"postgres", "redis"}} {
		c := exec.Command("bash", "-n")
		c.Stdin = strings.NewReader(servicesScript(list, nil))
		if out, err := c.CombinedOutput(); err != nil {
			t.Error(string(out))
		}
	}
	e := &Env{Name: "a", Services: []string{"redis"}}
	e.needs()
	if !slices.Contains(e.Packages, "podman") {
		t.Error("services need podman")
	}
}
