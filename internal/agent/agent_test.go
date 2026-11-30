package agent

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fake is a second target that is neither this computer nor a hub. These tests prove the bookkeeping
// only: not that a real machine is isolated, limited or reachable.
type fake struct {
	calls   []string
	failAt  string
	status  Status
	statErr error
	job     Job
	export  []byte
}

func (f *fake) step(s string) error {
	f.calls = append(f.calls, s)
	if f.failAt == s {
		return errors.New("boom at " + s)
	}
	return nil
}
func (f *fake) Check(*Run, Adapter) error       { return f.step("check") }
func (f *fake) Prepare(*Run, Adapter) error     { return f.step("prepare") }
func (f *fake) GatewayURL(*Run) (string, error) { return "http://gw.elsewhere:9/ai", f.step("gateway") }
func (f *fake) Start(_ *Run, j Job) error       { f.job = j; return f.step("start") }
func (f *fake) Status(*Run) (Status, error)     { return f.status, f.statErr }
func (f *fake) Logs(*Run) (string, error)       { return "output\n", nil }
func (f *fake) Stop(*Run) error                 { return f.step("stop") }
func (f *fake) Remove(*Run) error               { return f.step("remove") }
func (f *fake) Export(_ *Run, w io.Writer) error {
	_, err := w.Write(f.export)
	return err
}

type fakeKeys struct{ live map[string]bool }

func (k *fakeKeys) New(label string, ttl time.Duration) (string, string, error) {
	id := strings.TrimPrefix(label, "agent ")
	k.live[id] = true
	return "vmgw-secret-" + id, id, nil
}
func (k *fakeKeys) Revoke(id string) error { delete(k.live, id); return nil }

func setup(t *testing.T) (*Manager, *fake, *fakeKeys) {
	f, k := &fake{status: Status{Running: true}}, &fakeKeys{live: map[string]bool{}}
	return &Manager{Base: t.TempDir(), Target: f, Keys: k}, f, k
}

func spec(folder string) Spec {
	return Spec{Task: "--help; rm -rf / $(x)", Folder: folder, Agent: "claude", Budget: time.Hour}
}

func TestRunLifecycle(t *testing.T) {
	m, f, k := setup(t)
	r, err := m.New(spec("/p"))
	if err != nil || r.State != Running || len(k.live) != 1 {
		t.Fatal(r, err, k.live)
	}
	// the hostile task stays one argument after "--"; the key is only in the environment
	if n := len(f.job.Command); f.job.Command[n-2] != "--" || f.job.Command[n-1] != TaskArg || f.job.Task != "--help; rm -rf / $(x)" {
		t.Fatalf("command %q", f.job.Command)
	}
	if strings.Contains(strings.Join(f.job.Command, " "), "vmgw-") || f.job.Env["ANTHROPIC_BASE_URL"] != "http://gw.elsewhere:9/ai" {
		t.Fatalf("job %+v", f.job)
	}
	rec, _ := os.ReadFile(filepath.Join(m.dir(r.ID), "run.json"))
	if strings.Contains(string(rec), "vmgw-") {
		t.Fatal("the key is in the record")
	}
	if got, _ := m.Refresh(r.ID); got.State != Running {
		t.Fatal(got.State)
	}
	zero := 0
	f.status = Status{Exit: &zero}
	got, err := m.Refresh(r.ID)
	if err != nil || got.State != Done || len(k.live) != 0 || !slices.Contains(f.calls, "stop") {
		t.Fatal(got, err, k.live, f.calls)
	}
	if log, _ := m.Logs(r.ID); log != "output\n" {
		t.Fatalf("saved log %q", log)
	}
	if err := m.Remove(r.ID); err != nil || len(m.List()) != 0 {
		t.Fatal(err, m.List())
	}
}

func TestFailClosedAndCleanup(t *testing.T) {
	for _, step := range []string{"prepare", "gateway", "start"} {
		m, f, k := setup(t)
		f.failAt = step
		r, err := m.New(spec("/p"))
		if err == nil || r.State != Failed || len(k.live) != 0 || f.calls[len(f.calls)-1] != "remove" {
			t.Errorf("%s: %v %+v live=%v calls=%v", step, err, r, k.live, f.calls)
		}
		if step != "start" && slices.Contains(f.calls, "start") {
			t.Errorf("%s: the agent was started anyway", step)
		}
	}
	m, f, _ := setup(t)
	f.failAt = "check"
	if _, err := m.New(spec("/p")); err == nil || len(m.List()) != 0 {
		t.Error("a refused run left a record")
	}
}

func TestEndings(t *testing.T) {
	code := func(n int) *int { return &n }
	for _, c := range []struct {
		st    Status
		after time.Duration
		want  string
	}{
		{Status{Exit: code(1)}, 0, Failed},
		{Status{Exit: code(124)}, 0, TimedOut},
		{Status{}, 0, Failed},
		{Status{Running: true}, 2 * time.Hour, TimedOut},
	} {
		m, f, k := setup(t)
		r, err := m.New(spec("/p"))
		if err != nil {
			t.Fatal(err)
		}
		f.status = c.st
		m.Now = func() time.Time { return time.Now().Add(c.after) }
		got, err := m.Refresh(r.ID)
		if err != nil || got.State != c.want || len(k.live) != 0 {
			t.Errorf("%+v: %s %v", c, got.State, err)
		}
	}
	m, f, k := setup(t)
	r, _ := m.New(spec("/p"))
	f.statErr = errors.New("unreachable")
	if got, err := m.Refresh(r.ID); err == nil || got.State != Running {
		t.Error("an unreachable target must not end the run early")
	}
	if got, _ := m.Stop(r.ID); got.State != Stopped || len(k.live) != 0 {
		t.Error("stop", got)
	}
	f.failAt = "remove"
	if m.Remove(r.ID) == nil || len(m.List()) != 1 {
		t.Error("a failed removal must keep the record")
	}
}

func TestLimitsAndInput(t *testing.T) {
	m, _, _ := setup(t)
	for i := range MaxRuns {
		if _, err := m.New(spec("/p" + string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.New(spec("/other")); err == nil {
		t.Error("over the limit")
	}
	if err := m.Remove(m.List()[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.New(spec(m.List()[0].Folder)); err == nil {
		t.Error("two runs on one folder")
	}
	for _, s := range []Spec{
		{Task: "", Agent: "claude", Budget: time.Hour},
		{Task: "x\x00", Agent: "claude", Budget: time.Hour},
		{Task: "x", Agent: "codex", Budget: time.Hour},
		{Task: "x", Agent: "../claude", Budget: time.Hour},
		{Task: "x", Agent: "claude", Model: "-p", Budget: time.Hour},
		{Task: "x", Agent: "claude", Model: "a b", Budget: time.Hour},
		{Task: "x", Agent: "claude", Budget: time.Second},
		{Task: "x", Agent: "claude", Budget: 100 * time.Hour},
	} {
		if _, err := m.New(s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	for _, id := range []string{"", "..", "../../etc", "ABCDEF12", "0000000g"} {
		if _, err := m.Load(id); err == nil {
			t.Errorf("loaded %q", id)
		}
		if m.Remove(id) == nil {
			t.Errorf("removed %q", id)
		}
	}
}
