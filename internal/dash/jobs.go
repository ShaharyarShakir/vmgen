package dash

// A job is one vmgen command started from the dashboard; its output is shown under the screen it came from.

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type job struct {
	machine, title string
	lines          []string
	done, seen     bool
	err            error
	ch             chan tea.Msg
}

type (
	lineMsg struct {
		j    *job
		text string
	}
	endMsg struct {
		j   *job
		err error
	}
)

func (j *job) add(line string) {
	j.lines = append(j.lines, line)
	if len(j.lines) > 2000 {
		j.lines = j.lines[len(j.lines)-2000:]
	}
}

var ansiRE = regexp.MustCompile("\x1b(\\[[0-9;?!]*[a-zA-Z]|\\][^\x07\x1b]*(\x07|\x1b\\\\)?|[()][A-Z0-9]|[=>])")

// clean makes command output safe to draw: no escape sequences, and only the last frame of a progress line.
func clean(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	if i := strings.LastIndex(strings.TrimRight(s, "\r"), "\r"); i >= 0 {
		s = s[i+1:]
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
}

// busy reports whether a job for this machine is still running.
func (m *model) busy(machine string) bool {
	for _, j := range m.jobs {
		if !j.done && j.machine == machine {
			return true
		}
	}
	return false
}

// shownJob is the job whose output is under the screen: the newest one still running, or failed and not
// yet dismissed.
func (m *model) shownJob() *job {
	for i := len(m.jobs) - 1; i >= 0; i-- {
		if j := m.jobs[i]; !j.done || (j.err != nil && !j.seen) {
			return j
		}
	}
	return nil
}

func (m *model) dismissJobs() {
	for _, j := range m.jobs {
		if j.done {
			j.seen = true
		}
	}
}

// start runs "vmgen args..." and collects its output. One command at a time for each machine.
func (m *model) start(machine string, args ...string) tea.Cmd {
	if m.busy(machine) {
		m.status = machine + " is busy; wait for it to finish (e shows its output)"
		return nil
	}
	m.status = ""
	j := &job{machine: machine, title: "vmgen " + strings.Join(args, " "), ch: make(chan tea.Msg, 64)}
	m.jobs = append(m.jobs, j)
	cmd := exec.Command(m.exe, args...)
	cmd.Env = append(os.Environ(), "VMGEN_PLAIN=1")
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		j.done, j.err = true, err
		return nil
	}
	read := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			j.ch <- lineMsg{j, clean(sc.Text())}
		}
		_, _ = io.Copy(io.Discard, r) // a line too long for the scanner must not block the command
		close(read)
	}()
	go func() {
		err := cmd.Wait()
		w.Close()
		<-read
		j.ch <- endMsg{j, err}
	}()
	return wait(j)
}

func wait(j *job) tea.Cmd { return func() tea.Msg { return <-j.ch } }
