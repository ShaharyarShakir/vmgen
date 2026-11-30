// Package agent runs coding agents in disposable spaces. A run is one folder, one agent, one task, a
// temporary gateway key and a time budget. Where it executes is a Target: nothing here assumes this
// computer or its hub.
package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
)

// States of a run.
const (
	Preparing = "preparing"
	Running   = "running"
	Done      = "done"
	Failed    = "failed"
	Stopped   = "stopped"
	TimedOut  = "timeout"
)

// MaxRuns is how many runs may be active at once (an 8 GB computer).
const MaxRuns = 3

// MaxBudget bounds a run, so its key never lives long.
const MaxBudget = 12 * time.Hour

// Run is what is kept about one run, in $BASE/agents/ID/run.json.
type Run struct {
	ID        string        `json:"id"`
	Task      string        `json:"task"`
	Agent     string        `json:"agent"`
	Model     string        `json:"model,omitempty"`
	Folder    string        `json:"folder"`
	State     string        `json:"state"`
	Error     string        `json:"error,omitempty"`
	Budget    time.Duration `json:"budget"`
	Created   time.Time     `json:"created"`
	Finished  time.Time     `json:"finished,omitzero"`
	ExitCode  *int          `json:"exit_code,omitempty"`
	KeyID     string        `json:"key_id,omitempty"`
	Hub       string        `json:"hub,omitempty"` // filled in by the target
	Machine   string        `json:"machine"`
	Sandbox   bool          `json:"sandbox,omitempty"` // changes stay in a layer until approved
	Unstarted bool          `json:"unstarted,omitempty"`
	Port      int           `json:"gateway_port,omitempty"`
}

// Active reports whether the run may still be using memory.
func (r *Run) Active() bool { return r.State == Preparing || r.State == Running }

// Job is what the target starts.
type Job struct {
	Command []string
	Env     map[string]string
	Tools   []string // tool store entries the command needs
	Task    string
	Budget  time.Duration
}

// Status is what the target knows about a started job.
type Status struct {
	Running bool
	Exit    *int // nil with Running false: the job vanished (reboot, crash)
}

// Target is a place runs execute. Remove and Stop must be safe to call again and on half-made runs.
type Target interface {
	Check(r *Run, a Adapter) error // refuse before anything is made
	Prepare(r *Run, a Adapter) error
	GatewayURL(r *Run) (string, error) // the AI gateway as seen from inside the run
	Start(r *Run, j Job) error
	Status(r *Run) (Status, error)
	Logs(r *Run) (string, error)
	Stop(r *Run) error // end the job and free memory, keep the disk
	Remove(r *Run) error
	Export(r *Run, w io.Writer) error // the sandbox's upper layer, as ReadLayer expects it
}

// Keys hands out and takes back gateway keys.
type Keys interface {
	New(label string, ttl time.Duration) (key, id string, err error)
	Revoke(id string) error // no error when the key is already gone
}

// Manager keeps the run records and drives a target.
type Manager struct {
	Base   string
	Target Target
	Keys   Keys
	Now    func() time.Time
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

var (
	idRe    = regexp.MustCompile(`^[a-f0-9]{8}$`)
	modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,100}$`)
)

func (m *Manager) root() string         { return filepath.Join(m.Base, "agents") }
func (m *Manager) dir(id string) string { return filepath.Join(m.root(), id) }

// lock holds a file lock that also works across vmgen processes.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func (m *Manager) save(r *Run) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(m.dir(r.ID), "run.json")
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// Load reads one run.
func (m *Manager) Load(id string) (*Run, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("no such run: %q (see: vmgen agent ls)", id)
	}
	b, err := os.ReadFile(filepath.Join(m.dir(id), "run.json"))
	if err != nil {
		return nil, fmt.Errorf("no such run: %s (see: vmgen agent ls)", id)
	}
	r := &Run{}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("run %s: %w", id, err)
	}
	if r.ID != id {
		return nil, fmt.Errorf("run %s: its record names %q", id, r.ID)
	}
	return r, nil
}

// List returns every run, newest first.
func (m *Manager) List() []*Run {
	entries, _ := os.ReadDir(m.root())
	var out []*Run
	for _, e := range entries {
		if r, err := m.Load(e.Name()); err == nil {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// Spec is what the user asked for.
type Spec struct {
	Task, Folder, Agent, Model string
	Sandbox, NoGit             bool
	Budget                     time.Duration
}

// New prepares a run and starts the agent. If any step fails, everything made for it is taken away again
// and the record says why: there is no retry with less isolation.
func (m *Manager) New(s Spec) (*Run, error) {
	a, err := Lookup(s.Agent)
	if err != nil {
		return nil, err
	}
	task := strings.TrimSpace(s.Task)
	if task == "" || len(task) > 20000 || strings.ContainsRune(task, 0) {
		return nil, errors.New("give the task as text (up to 20000 characters)")
	}
	if s.Model != "" && !modelRe.MatchString(s.Model) {
		return nil, fmt.Errorf("bad model name %q", s.Model)
	}
	if s.Budget < time.Minute || s.Budget > MaxBudget {
		return nil, fmt.Errorf("the budget must be between 1m and %s", MaxBudget)
	}
	if s.Sandbox && !s.NoGit && inGit(s.Folder) {
		return nil, errors.New("this folder is in a git repository, and the git worktree sandbox is not built yet: add --no-git to sandbox it with an overlay (changes to .git are then thrown away)")
	}
	r, err := m.reserve(&Run{Task: task, Agent: a.Name, Model: s.Model, Folder: s.Folder, Budget: s.Budget, Sandbox: s.Sandbox}, a)
	if err != nil {
		return nil, err
	}
	if err := m.start(r, a); err != nil {
		cleanup := errors.Join(m.revoke(r), m.Target.Remove(r))
		r.State, r.Error, r.Finished, r.Unstarted = Failed, err.Error(), m.now(), true
		if cleanup != nil {
			r.Error += "; cleanup also failed (run: vmgen agent rm " + r.ID + "): " + cleanup.Error()
		}
		_ = m.save(r)
		return r, errors.New(r.Error)
	}
	return r, nil
}

// reserve checks the limits and writes the record, under one lock so two commands cannot both pass.
func (m *Manager) reserve(r *Run, a Adapter) (*Run, error) {
	if err := os.MkdirAll(m.root(), 0o700); err != nil {
		return nil, err
	}
	unlock, err := lock(filepath.Join(m.root(), ".lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	active := 0
	for _, o := range m.List() {
		if o.Active() {
			active++
			if o.Folder == r.Folder {
				return nil, fmt.Errorf("run %s is already working on %s", o.ID, r.Folder)
			}
		}
	}
	if active >= MaxRuns {
		return nil, fmt.Errorf("%d runs are active, which is the limit for this computer (see: vmgen agent ls)", active)
	}
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	r.ID = hex.EncodeToString(buf)
	r.Machine, r.State, r.Created = "sp-ag-"+r.ID, Preparing, m.now()
	if err := m.Target.Check(r, a); err != nil {
		return nil, err
	}
	if err := os.Mkdir(m.dir(r.ID), 0o700); err != nil {
		return nil, err
	}
	return r, m.save(r)
}

func (m *Manager) start(r *Run, a Adapter) error {
	if r.Sandbox { // before the agent can touch anything
		snap, err := Snapshot(r.Folder)
		if err != nil {
			return fmt.Errorf("record the folder: %w", err)
		}
		b, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(m.dir(r.ID), "manifest.json"), b, 0o600); err != nil {
			return err
		}
	}
	if err := m.Target.Prepare(r, a); err != nil {
		return err
	}
	if err := m.save(r); err != nil {
		return err
	}
	url, err := m.Target.GatewayURL(r)
	if err != nil {
		return err
	}
	// the key outlives the budget a little, and stops by itself if nothing revokes it
	key, id, err := m.Keys.New("agent "+r.ID, r.Budget+10*time.Minute)
	if err != nil {
		return err
	}
	r.KeyID = id
	if err := m.save(r); err != nil {
		return err
	}
	j := a.Job(r, url, key)
	if err := m.Target.Start(r, j); err != nil {
		return err
	}
	r.State = Running
	return m.save(r)
}

func (m *Manager) revoke(r *Run) error {
	if r.KeyID == "" {
		return nil
	}
	if err := m.Keys.Revoke(r.KeyID); err != nil {
		return fmt.Errorf("revoke the key of %s: %w", r.ID, err)
	}
	r.KeyID = ""
	return nil
}

// change loads a run under its lock and hands it to f.
func (m *Manager) change(id string, f func(*Run) error) (*Run, error) {
	if _, err := m.Load(id); err != nil {
		return nil, err
	}
	unlock, err := lock(filepath.Join(m.dir(id), ".lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	r, err := m.Load(id)
	if err != nil {
		return nil, err
	}
	return r, f(r)
}

// finish ends a run: keep its log, take the key back, free the memory.
func (m *Manager) finish(r *Run, state string) error {
	if log, err := m.Target.Logs(r); err == nil {
		_ = os.WriteFile(filepath.Join(m.dir(r.ID), "log"), []byte(log), 0o600)
	}
	err := errors.Join(m.revoke(r), m.Target.Stop(r))
	r.State, r.Finished = state, m.now()
	if err != nil {
		r.Error = err.Error()
	}
	return errors.Join(err, m.save(r))
}

// Refresh asks the target about a running run and ends it when the agent has exited or its time is up.
func (m *Manager) Refresh(id string) (*Run, error) {
	return m.change(id, func(r *Run) error {
		if r.State != Running {
			return nil
		}
		over := m.now().After(r.Created.Add(r.Budget + 5*time.Minute))
		st, err := m.Target.Status(r)
		switch {
		case err != nil && !over:
			return err // unknown: leave it; the key expires on its own
		case err != nil || (st.Running && over):
			return m.finish(r, TimedOut)
		case st.Running:
			return nil
		case st.Exit == nil:
			r.Error = "the agent vanished (restart or crash)"
			return m.finish(r, Failed)
		}
		r.ExitCode = st.Exit
		switch *st.Exit {
		case 0:
			return m.finish(r, Done)
		case 124: // timeout(1)
			return m.finish(r, TimedOut)
		}
		return m.finish(r, Failed)
	})
}

// Stop ends an active run and keeps its record and machine.
func (m *Manager) Stop(id string) (*Run, error) {
	return m.change(id, func(r *Run) error {
		if !r.Active() {
			return nil
		}
		return m.finish(r, Stopped)
	})
}

// Remove takes away everything of a run, also a half-made one. The project folder is not touched.
func (m *Manager) Remove(id string) error {
	_, err := m.change(id, func(r *Run) error {
		if err := errors.Join(m.revoke(r), m.Target.Remove(r)); err != nil {
			_ = m.save(r)
			return err // keep the record, so rm can be tried again
		}
		return os.RemoveAll(m.dir(r.ID))
	})
	return err
}

// inGit reports whether the folder or one above it is a git work tree.
func inGit(folder string) bool {
	for d := filepath.Clean(folder); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		if d == filepath.Dir(d) {
			return false
		}
	}
}

// Pending is what a sandbox run would change in the real folder now.
type Pending struct {
	Run     *Run
	Layer   *Layer
	Changes []Change
}

func (m *Manager) pending(r *Run) (*Pending, error) {
	if !r.Sandbox {
		return nil, fmt.Errorf("run %s was not sandboxed: it changed %s directly", r.ID, r.Folder)
	}
	if r.State == Preparing || r.Unstarted {
		return nil, fmt.Errorf("run %s never started", r.ID)
	}
	b, err := os.ReadFile(filepath.Join(m.dir(r.ID), "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("run %s has no record of the folder: %w", r.ID, err)
	}
	var start Manifest
	if err := json.Unmarshal(b, &start); err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := m.Target.Export(r, pw)
		pw.CloseWithError(err)
		done <- err
	}()
	layer, err := ReadLayer(pr, filepath.Join(m.dir(r.ID), "changes"))
	_, _ = io.Copy(io.Discard, pr) // the tar's padding
	if xerr := <-done; xerr != nil {
		return nil, fmt.Errorf("could not read the sandbox: %w", xerr)
	}
	if err != nil {
		return nil, err
	}
	changes, err := Changes(r.Folder, start, layer)
	return &Pending{r, layer, changes}, err
}

// Diff reads the sandbox. It works while the agent runs, as a view of that moment.
func (m *Manager) Diff(id string) (*Pending, error) {
	var p *Pending
	_, err := m.change(id, func(r *Run) (err error) {
		p, err = m.pending(r)
		return err
	})
	return p, err
}

// Approve applies chosen changes of a finished run to the real folder.
func (m *Manager) Approve(id string, all bool, paths []string) (applied []Change, left *Pending, err error) {
	_, err = m.change(id, func(r *Run) error {
		if r.Active() {
			return fmt.Errorf("run %s is still %s: wait, or stop it first", r.ID, r.State)
		}
		p, err := m.pending(r)
		if err != nil {
			return err
		}
		chosen, err := Select(p.Changes, all, paths)
		if err != nil {
			return err
		}
		if err := Apply(r.Folder, p.Layer, chosen); err != nil {
			return err
		}
		applied, left = chosen, p
		p.Changes = slices.DeleteFunc(p.Changes, func(c Change) bool {
			return slices.ContainsFunc(chosen, func(o Change) bool { return o.Path == c.Path })
		})
		return nil
	})
	return applied, left, err
}

// Logs returns the agent's output: from the target while it runs, from the saved copy afterwards.
func (m *Manager) Logs(id string) (string, error) {
	r, err := m.Load(id)
	if err != nil {
		return "", err
	}
	if r.State == Running {
		return m.Target.Logs(r)
	}
	b, err := os.ReadFile(filepath.Join(m.dir(id), "log"))
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(b), err
}
