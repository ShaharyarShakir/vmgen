// Package jobs runs vmgen commands in the background and keeps their output, so the web UI can start a long operation
// (create, start, snapshot...) and show progress instead of waiting. Each job is one run of this same vmgen binary.
package jobs

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const (
	maxLines = 400 // output kept per job
	maxJobs  = 60  // finished jobs kept
)

// Status of a job.
const (
	Running = "running"
	Done    = "done"
	Failed  = "failed"
	Stopped = "cancelled"
)

// Job is one background run.
type Job struct {
	ID      string
	Label   string
	VM      string // the machine it concerns ("" when none)
	Status  string
	Lines   []string
	Started time.Time
	Ended   time.Time

	cmd       *exec.Cmd
	cancelled bool
}

// Copy is a snapshot safe to hand to a template.
func (j *Job) copy() Job { c := *j; c.Lines = append([]string(nil), j.Lines...); return c }

// Elapsed is how long the job has run (or ran).
func (j Job) Elapsed() time.Duration {
	if j.Ended.IsZero() {
		return time.Since(j.Started).Round(time.Second)
	}
	return j.Ended.Sub(j.Started).Round(time.Second)
}

// Manager owns the jobs.
type Manager struct {
	Bin string   // the program to run (vmgen itself)
	Env []string // extra environment

	mu   sync.Mutex
	list []*Job
}

// NewManager makes a manager that runs bin.
func NewManager(bin string) *Manager {
	return &Manager{Bin: bin, Env: append(os.Environ(), "VMGEN_PLAIN=1", "NO_COLOR=1")}
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start runs `bin args...` in the background.
func (m *Manager) Start(label, vm string, args ...string) Job {
	j := &Job{ID: newID(), Label: label, VM: vm, Status: Running, Started: time.Now()}
	m.mu.Lock()
	m.list = append(m.list, j)
	m.trim()
	m.mu.Unlock()
	go m.run(j, args)
	return j.copy()
}

func (m *Manager) trim() {
	finished := 0
	for _, j := range m.list {
		if j.Status != Running {
			finished++
		}
	}
	for finished > maxJobs {
		for i, j := range m.list {
			if j.Status != Running {
				m.list = append(m.list[:i], m.list[i+1:]...)
				finished--
				break
			}
		}
	}
}

func (m *Manager) add(j *Job, line string) {
	m.mu.Lock()
	j.Lines = append(j.Lines, line)
	if len(j.Lines) > maxLines {
		j.Lines = j.Lines[len(j.Lines)-maxLines:]
	}
	m.mu.Unlock()
}

func (m *Manager) finish(j *Job, ok bool) {
	m.mu.Lock()
	j.Status, j.Ended = Done, time.Now()
	if j.cancelled {
		j.Status = Stopped
	} else if !ok {
		j.Status = Failed
	}
	m.mu.Unlock()
}

func (m *Manager) run(j *Job, args []string) {
	c := exec.Command(m.Bin, args...)
	c.Env = m.Env
	c.Stdin = nil
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // its own process group, so Cancel stops everything it started
	pr, pw, err := os.Pipe()
	if err != nil {
		m.add(j, err.Error())
		m.finish(j, false)
		return
	}
	c.Stdout, c.Stderr = pw, pw
	if err := c.Start(); err != nil {
		pw.Close()
		pr.Close()
		m.add(j, err.Error())
		m.finish(j, false)
		return
	}
	pw.Close()
	m.mu.Lock()
	j.cmd = c
	m.mu.Unlock()
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		m.add(j, sc.Text())
	}
	pr.Close()
	m.finish(j, c.Wait() == nil)
}

// List returns the jobs, newest first.
func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.list))
	for i := len(m.list) - 1; i >= 0; i-- {
		out = append(out, m.list[i].copy())
	}
	return out
}

// Get returns one job.
func (m *Manager) Get(id string) (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.list {
		if j.ID == id {
			return j.copy(), true
		}
	}
	return Job{}, false
}

// Busy says whether a job for the machine is still running.
func (m *Manager) Busy(vm string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.list {
		if j.VM == vm && j.Status == Running {
			return true
		}
	}
	return false
}

// Running counts the running jobs.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.list {
		if j.Status == Running {
			n++
		}
	}
	return n
}

// Cancel stops a running job (SIGTERM to its whole process group). It reports whether there was a running job to stop.
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.list {
		if j.ID == id && j.Status == Running && j.cmd != nil && j.cmd.Process != nil {
			j.cancelled = true
			_ = syscall.Kill(-j.cmd.Process.Pid, syscall.SIGTERM)
			return true
		}
	}
	return false
}

// ClearFinished forgets every job that is no longer running and returns how many it dropped.
func (m *Manager) ClearFinished() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep, n := m.list[:0], 0
	for _, j := range m.list {
		if j.Status == Running {
			keep = append(keep, j)
		} else {
			n++
		}
	}
	m.list = keep
	return n
}
