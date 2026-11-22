package space

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These run the real scripts in bash against a temporary folder, with a fake "podman". They prove the
// logic (order of stop/copy/start, what survives a failure, nothing is overwritten); they do not prove
// that a real PostgreSQL container starts from a copied folder.
type svcRig struct {
	t                *testing.T
	root, state, bin string
}

func newSvcRig(t *testing.T) *svcRig {
	t.Helper()
	d := t.TempDir()
	r := &svcRig{t: t, root: filepath.Join(d, "vmgen"), state: filepath.Join(d, "state"), bin: filepath.Join(d, "bin")}
	os.MkdirAll(r.state, 0o755)
	os.MkdirAll(r.bin, 0o755)
	fake := `#!/usr/bin/env bash
echo "$@" >> "$STATE/log"
case "$1" in
  inspect) if [ "$2" = -f ]; then cat "$STATE/running" 2>/dev/null || echo false; fi ;;
  stop) echo false > "$STATE/running" ;;
  start) echo true > "$STATE/running" ;;
  run) for a in "$@"; do case "$a" in *:Z) d=${a%%:*}; echo 17 > "$d/PG_VERSION" ;; esac; done ;;
esac
exit 0
`
	os.WriteFile(filepath.Join(r.bin, "podman"), []byte(fake), 0o755)
	return r
}

func (r *svcRig) run(script string) (string, error) {
	c := exec.Command("bash", "-c", script)
	c.Env = []string{"PATH=" + r.bin + ":/usr/bin:/bin:/run/current-system/sw/bin", "STATE=" + r.state, "VMGEN_SVC_ROOT=" + r.root}
	out, err := c.CombinedOutput()
	return string(out), err
}

func (r *svcRig) log() string { b, _ := os.ReadFile(filepath.Join(r.state, "log")); return string(b) }
func (r *svcRig) running(v string) {
	os.WriteFile(filepath.Join(r.state, "running"), []byte(v+"\n"), 0o644)
}
func (r *svcRig) state1() string {
	b, _ := os.ReadFile(filepath.Join(r.state, "running"))
	return strings.TrimSpace(string(b))
}
func (r *svcRig) data(content string) {
	d := filepath.Join(r.root, "svc", "web", "postgres")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "f"), []byte(content), 0o644)
}
func (r *svcRig) read(p ...string) string {
	b, _ := os.ReadFile(filepath.Join(append([]string{r.root}, p...)...))
	return string(b)
}

func TestSnapshotAndRestore(t *testing.T) {
	r := newSvcRig(t)
	r.data("v1")
	r.running("true")
	snap, err := SnapshotScript("podman", "vmgen-web-postgres", "web", "postgres", "before-migration")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := r.run(snap); err != nil || !strings.Contains(out, "VMGEN:SNAP=OK") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.read("svc-snaps", "web", "postgres", "before-migration", "f") != "v1" {
		t.Fatal("snapshot lacks the data")
	}
	if r.state1() != "true" || !strings.Contains(r.log(), "stop -t 30") || !strings.Contains(r.log(), "start") {
		t.Fatalf("the container must be stopped for the copy and started again: state=%s log=%s", r.state1(), r.log())
	}
	// the same tag again is refused, and nothing changes
	if _, err := r.run(snap); err == nil {
		t.Fatal("overwrote an existing snapshot")
	}
	if r.read("svc-snaps", "web", "postgres", "before-migration", "f") != "v1" {
		t.Fatal("the existing snapshot changed")
	}

	r.data("v2-broken")
	rest, _ := RestoreScript("podman", "vmgen-web-postgres", "web", "postgres", "before-migration")
	if out, err := r.run(rest); err != nil || !strings.Contains(out, "VMGEN:RESTORED=OK") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.read("svc", "web", "postgres", "f") != "v1" {
		t.Fatal("the live data was not put back")
	}
	if r.state1() != "true" {
		t.Fatal("the container was not started again after the restore")
	}
	left, _ := filepath.Glob(filepath.Join(r.root, "svc", "web", "postgres*"))
	if len(left) != 1 {
		t.Fatalf("temporary folders left behind: %v", left)
	}
	// the snapshot stays usable after a restore
	if r.read("svc-snaps", "web", "postgres", "before-migration", "f") != "v1" {
		t.Fatal("restore consumed the snapshot")
	}
}

func TestRestoreOfMissingSnapshotChangesNothing(t *testing.T) {
	r := newSvcRig(t)
	r.data("keep me")
	r.running("true")
	rest, _ := RestoreScript("podman", "vmgen-web-postgres", "web", "postgres", "nope")
	if _, err := r.run(rest); err == nil {
		t.Fatal("restoring a snapshot that is not there must fail")
	}
	if r.read("svc", "web", "postgres", "f") != "keep me" {
		t.Fatal("the live data changed")
	}
}

func TestFailedCopyKeepsLiveDataAndRestartsTheContainer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	r := newSvcRig(t)
	r.data("live")
	r.running("true")
	snap, _ := SnapshotScript("podman", "vmgen-web-postgres", "web", "postgres", "s1")
	if out, err := r.run(snap); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sd := filepath.Join(r.root, "svc-snaps", "web", "postgres", "s1")
	os.Chmod(filepath.Join(sd, "f"), 0) // makes the copy back fail
	defer os.Chmod(filepath.Join(sd, "f"), 0o644)
	rest, _ := RestoreScript("podman", "vmgen-web-postgres", "web", "postgres", "s1")
	if _, err := r.run(rest); err == nil {
		t.Fatal("a failing copy must fail the script")
	}
	if r.read("svc", "web", "postgres", "f") != "live" {
		t.Fatal("live data lost after a failed restore")
	}
	if r.state1() != "true" {
		t.Fatal("the service was left stopped")
	}
	left, _ := filepath.Glob(filepath.Join(r.root, "svc", "web", "postgres.*"))
	if len(left) != 0 {
		t.Fatalf("temp folders: %v", left)
	}
}

func TestStoppedServiceIsNotStarted(t *testing.T) {
	r := newSvcRig(t)
	r.data("x")
	r.running("false")
	snap, _ := SnapshotScript("podman", "vmgen-web-postgres", "web", "postgres", "s")
	if out, err := r.run(snap); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if r.state1() != "false" {
		t.Fatal("a service that was stopped must stay stopped")
	}
}

func TestScriptsRefuseHostileNames(t *testing.T) {
	for _, bad := range []string{"", "a b", "../x", "x;rm -rf /", "$(id)", "a\nb", "-x", ".hidden/.."} {
		if _, err := SnapshotScript("podman", "c", "web", "postgres", bad); err == nil {
			t.Errorf("tag %q accepted", bad)
		}
		if _, err := RestoreScript("podman", "c", bad, "postgres", "t"); err == nil && bad != "" {
			t.Errorf("space %q accepted", bad)
		}
		if _, err := ListSnapshotsScript("web", bad); err == nil && bad != "" {
			t.Errorf("service %q accepted", bad)
		}
	}
	if _, err := SnapshotScript("podman", "bad name", "web", "postgres", "t"); err == nil {
		t.Error("container name with a space accepted")
	}
	if _, err := RemoveSnapshotScript("web", "postgres", "../../etc"); err == nil {
		t.Error("path in tag accepted")
	}
	if !ValidTag("v1.2-final") || ValidTag("") {
		t.Error("ValidTag")
	}
}

func TestTemplateIsBuiltOnceAndSeedsWithoutOverwriting(t *testing.T) {
	r := newSvcRig(t)
	tpl, err := TemplateScript("podman", "postgres17", "docker.io/library/postgres:17", "/var/lib/postgresql/data",
		[]string{"-e", "POSTGRES_USER=dev", "-e", "POSTGRES_PASSWORD=dev", "-e", "POSTGRES_DB=postgres"}, []string{"pg_isready", "-U", "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := r.run(tpl); err != nil || !strings.Contains(out, "TEMPLATE=BUILT") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.read("svc-templates", "postgres17", "data", "PG_VERSION") != "17\n" || r.read("svc-templates", "postgres17", ".ok") != "" {
		t.Fatal("template folder missing")
	}
	if _, err := os.Stat(filepath.Join(r.root, "svc-templates", "postgres17", ".ok")); err != nil {
		t.Fatal("no ready marker")
	}
	if out, _ := r.run(tpl); !strings.Contains(out, "TEMPLATE=REUSED") {
		t.Fatalf("second run must reuse: %s", out)
	}
	if strings.Count(r.log(), "run -d") != 1 {
		t.Fatalf("the container ran more than once: %s", r.log())
	}
	if left, _ := filepath.Glob(filepath.Join(r.root, "svc-templates", "*.tmp.*")); len(left) != 0 {
		t.Fatalf("leftovers: %v", left)
	}

	seed, _ := TemplateSeedScript("web", "postgres", "postgres17")
	if out, err := r.run(seed); err != nil || !strings.Contains(out, "SEED=USED") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.read("svc", "web", "postgres", "PG_VERSION") != "17\n" {
		t.Fatal("not seeded")
	}
	// data that is already there is never overwritten
	os.WriteFile(filepath.Join(r.root, "svc", "web", "postgres", "mine"), []byte("real data"), 0o644)
	if out, _ := r.run(seed); !strings.Contains(out, "SEED=NONE") || r.read("svc", "web", "postgres", "mine") != "real data" {
		t.Fatalf("seed overwrote existing data: %s", out)
	}
	// no template: just an empty folder
	other, _ := TemplateSeedScript("api", "postgres", "postgres99")
	if out, _ := r.run(other); !strings.Contains(out, "SEED=NONE") {
		t.Fatal(out)
	}
}

func TestPostgresVariants(t *testing.T) {
	for name, want := range map[string]struct{ image, vol string }{
		"postgres":   {"docker.io/library/postgres:17", "/var/lib/postgresql/data"},
		"postgres16": {"docker.io/library/postgres:16", "/var/lib/postgresql/data"},
		"postgres18": {"docker.io/library/postgres:18", "/var/lib/postgresql"},
		"pgvector":   {"docker.io/pgvector/pgvector:pg17", "/var/lib/postgresql/data"},
		"pgvector16": {"docker.io/pgvector/pgvector:pg16", "/var/lib/postgresql/data"},
		"pgvector18": {"docker.io/pgvector/pgvector:pg18", "/var/lib/postgresql"},
	} {
		d, ok := SvcLookup(name)
		if !ok || d.Image != want.image || d.Vol != want.vol || d.CPort != 5432 || len(d.Ready) == 0 || d.Template == "" {
			t.Errorf("%s: %+v", name, d)
		}
		if got := strings.Join(d.Exp("web", 5432), " "); !strings.Contains(got, "DATABASE_URL=postgresql://dev:dev@127.0.0.1:5432/web") {
			t.Errorf("%s env: %s", name, got)
		}
		if SvcFamily(name) != "postgres" {
			t.Errorf("%s family", name)
		}
	}
	v, _ := SvcLookup("pgvector")
	if !strings.Contains(strings.Join(v.Post[len(v.Post)-1], " "), "CREATE EXTENSION IF NOT EXISTS vector") {
		t.Error("pgvector must enable the extension")
	}
	p, _ := SvcLookup("postgres")
	if len(p.Post) != 1 {
		t.Error("plain postgres only creates the database")
	}
	if SvcFamily("redis") != "redis" {
		t.Error("redis family")
	}
	for _, n := range SvcList {
		if _, ok := SvcLookup(n); !ok {
			t.Errorf("%s is listed but unknown", n)
		}
	}
}
