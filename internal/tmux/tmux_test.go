package tmux

import (
	"testing"
)

func TestTmuxLifecycle(t *testing.T) {
	if !IsInstalled() {
		t.Skip("tmux not installed, skipping live session test")
	}

	testSession := "vmgen-unit-test"
	_ = KillSession(testSession)

	// Create
	if err := CreateSession(testSession, "", ""); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	defer func() { _ = KillSession(testSession) }()

	// HasSession
	if !HasSession(testSession) {
		t.Errorf("expected session %s to exist", testSession)
	}

	// ListSessions
	sessions, err := ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	found := false
	for _, s := range sessions {
		if s.Name == testSession {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("session %s not found in ListSessions output", testSession)
	}

	// Split Horizontal
	if err := SplitHorizontal(testSession); err != nil {
		t.Errorf("SplitHorizontal failed: %v", err)
	}

	// Split Vertical
	if err := SplitVertical(testSession); err != nil {
		t.Errorf("SplitVertical failed: %v", err)
	}

	// ListPanes
	panes, err := ListPanes(testSession)
	if err != nil {
		t.Fatalf("ListPanes failed: %v", err)
	}
	if len(panes) < 2 {
		t.Errorf("expected at least 2 panes after splits, got %d", len(panes))
	}

	// Kill
	if err := KillSession(testSession); err != nil {
		t.Errorf("KillSession failed: %v", err)
	}
	if HasSession(testSession) {
		t.Errorf("session %s should no longer exist after kill", testSession)
	}
}

func TestAttachArgs(t *testing.T) {
	args := AttachArgs("vmgen-my-app", "/home/dev/project")
	if len(args) != 7 {
		t.Fatalf("expected 7 args, got %d", len(args))
	}
	if args[0] != "tmux" || args[1] != "new-session" || args[2] != "-A" || args[3] != "-s" || args[4] != "vmgen-my-app" || args[5] != "-c" || args[6] != "/home/dev/project" {
		t.Errorf("unexpected AttachArgs: %+v", args)
	}
}
