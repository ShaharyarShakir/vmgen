package tmux

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Session struct {
	Name       string    `json:"name"`
	Windows    int       `json:"windows"`
	Panes      int       `json:"panes"`
	Attached   bool      `json:"attached"`
	Created    time.Time `json:"created"`
	WorkingDir string    `json:"working_dir"`
	PanesList  []Pane    `json:"panes_list,omitempty"`
}

type Pane struct {
	ID          string `json:"id"`
	Index       int    `json:"index"`
	Size        string `json:"size"`
	CurrentPath string `json:"current_path"`
	Active      bool   `json:"active"`
}

// IsInstalled checks if the tmux binary is available on the system.
func IsInstalled() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

// ListSessions queries all active tmux sessions.
func ListSessions() ([]Session, error) {
	if !IsInstalled() {
		return nil, fmt.Errorf("tmux is not installed")
	}

	format := "#{session_name}:#{session_windows}:#{session_attached}:#{session_created}:#{pane_current_path}"
	out, err := exec.Command("tmux", "list-sessions", "-F", format).Output()
	if err != nil {
		// If tmux returns exit status 1 with "no server running", return empty slice
		return nil, nil
	}

	var sessions []Session
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		parts := strings.SplitN(l, ":", 5)
		if len(parts) < 4 {
			continue
		}

		sName := parts[0]
		wins, _ := strconv.Atoi(parts[1])
		attachedCount, _ := strconv.Atoi(parts[2])
		createdSec, _ := strconv.ParseInt(parts[3], 10, 64)
		workDir := ""
		if len(parts) >= 5 {
			workDir = parts[4]
		}

		panes, _ := ListPanes(sName)

		sessions = append(sessions, Session{
			Name:       sName,
			Windows:    wins,
			Panes:      len(panes),
			Attached:   attachedCount > 0,
			Created:    time.Unix(createdSec, 0),
			WorkingDir: workDir,
			PanesList:  panes,
		})
	}

	return sessions, nil
}

// HasSession checks if a session exists by name.
func HasSession(name string) bool {
	err := exec.Command("tmux", "has-session", "-t", name).Run()
	return err == nil
}

// CreateSession creates a new background detached tmux session.
func CreateSession(name, workingDir, command string) error {
	if !IsInstalled() {
		return fmt.Errorf("tmux is not installed")
	}
	if HasSession(name) {
		return nil
	}

	args := []string{"new-session", "-d", "-s", name}
	if workingDir != "" {
		args = append(args, "-c", workingDir)
	}
	if command != "" {
		args = append(args, command)
	}

	out, err := exec.Command("tmux", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to create tmux session: %s (%w)", string(out), err)
	}
	return nil
}

// KillSession terminates the target session.
func KillSession(name string) error {
	out, err := exec.Command("tmux", "kill-session", "-t", name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to kill session %s: %s (%w)", name, string(out), err)
	}
	return nil
}

// ListPanes lists all panes in the active window of the session.
func ListPanes(sessionName string) ([]Pane, error) {
	format := "#{pane_id}:#{pane_index}:#{pane_width}x#{pane_height}:#{pane_current_path}:#{pane_active}"
	out, err := exec.Command("tmux", "list-panes", "-t", sessionName, "-F", format).Output()
	if err != nil {
		return nil, err
	}

	var panes []Pane
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		parts := strings.SplitN(l, ":", 5)
		if len(parts) < 5 {
			continue
		}
		idx, _ := strconv.Atoi(parts[1])
		panes = append(panes, Pane{
			ID:          parts[0],
			Index:       idx,
			Size:        parts[2],
			CurrentPath: parts[3],
			Active:      parts[4] == "1",
		})
	}
	return panes, nil
}

// SplitHorizontal splits the current pane vertically top/bottom (horizontal line).
func SplitHorizontal(sessionName string) error {
	out, err := exec.Command("tmux", "split-window", "-v", "-t", sessionName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("split horizontal failed: %s (%w)", string(out), err)
	}
	return nil
}

// SplitVertical splits the current pane side-by-side left/right (vertical line).
func SplitVertical(sessionName string) error {
	out, err := exec.Command("tmux", "split-window", "-h", "-t", sessionName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("split vertical failed: %s (%w)", string(out), err)
	}
	return nil
}

// NewWindow creates a new window tab in the session.
func NewWindow(sessionName, winName string) error {
	args := []string{"new-window", "-t", sessionName}
	if winName != "" {
		args = append(args, "-n", winName)
	}
	out, err := exec.Command("tmux", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("new window failed: %s (%w)", string(out), err)
	}
	return nil
}

// NextWindow selects the next window tab.
func NextWindow(sessionName string) error {
	return exec.Command("tmux", "next-window", "-t", sessionName).Run()
}

// PreviousWindow selects the previous window tab.
func PreviousWindow(sessionName string) error {
	return exec.Command("tmux", "previous-window", "-t", sessionName).Run()
}

// ToggleZoom toggles full-screen zoom of the current pane.
func ToggleZoom(sessionName string) error {
	return exec.Command("tmux", "resize-pane", "-Z", "-t", sessionName).Run()
}

// KillActivePane closes the currently focused pane.
func KillActivePane(sessionName string) error {
	return exec.Command("tmux", "kill-pane", "-t", sessionName).Run()
}

// SendKeys inputs keystrokes into the active pane.
func SendKeys(sessionName, keys string) error {
	return exec.Command("tmux", "send-keys", "-t", sessionName, keys, "C-m").Run()
}

// AttachArgs returns the command-line arguments for ttyd to connect to a persistent session.
func AttachArgs(sessionName, startDir string) []string {
	args := []string{"tmux", "new-session", "-A", "-s", sessionName}
	if startDir != "" {
		args = append(args, "-c", startDir)
	}
	return args
}
