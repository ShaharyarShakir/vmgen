package hub

import (
	"os/exec"
	"strings"
	"testing"
)

func fakeSudo(t *testing.T, failRm bool) (*[]string, func()) {
	t.Helper()
	var calls []string
	old := hubSudoFunc
	hubSudoFunc = func(base, hub string, tty bool, remote ...string) (*exec.Cmd, error) {
		calls = append(calls, strings.Join(remote, " "))
		if failRm && remote[0] == "bash" {
			return exec.Command("false"), nil
		}
		return exec.Command("true"), nil
	}
	return &calls, func() { hubSudoFunc = old }
}

func TestRemoveMachine(t *testing.T) {
	calls, restore := fakeSudo(t, false)
	defer restore()
	if err := RemoveMachine("/b", "hub", "sp-web"); err != nil {
		t.Fatal(err)
	}
	// One script: terminate, wait until the machine is gone, then rm -rf that stays on one file system.
	// The name is passed as an argument ($1), never pasted into the script.
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "rm -rf --one-file-system") ||
		!strings.Contains((*calls)[0], "machinectl terminate") || !strings.HasSuffix((*calls)[0], "rm-machine sp-web") {
		t.Fatalf("%v", *calls)
	}
}

func TestRemoveMachineReportsFailureAndRefusesBadNames(t *testing.T) {
	_, restore := fakeSudo(t, true)
	defer restore()
	if err := RemoveMachine("/b", "hub", "sp-web"); err == nil {
		t.Fatal("a failed rm must be an error, so a space keeps its record")
	}
	calls, restore2 := fakeSudo(t, false)
	defer restore2()
	for _, bad := range []string{"", "../etc", "a b", "x;rm", "SP", "/", "sp-web\n"} {
		if RemoveMachine("/b", "hub", bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a bad name reached the hub: %v", *calls)
	}
}
