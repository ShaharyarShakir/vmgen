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
		if failRm && remote[0] == "rm" {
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
	if len(*calls) != 2 || !strings.HasPrefix((*calls)[0], "machinectl terminate sp-web") ||
		!strings.Contains((*calls)[1], "rm -rf /var/lib/machines/sp-web /var/lib/machines/.vmgen/sp-web.env /etc/systemd/nspawn/sp-web.nspawn") {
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
