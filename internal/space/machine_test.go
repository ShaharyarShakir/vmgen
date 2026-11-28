package space

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// Runs the encoded command line with the local bash. It does not prove what systemd-run does with it.
func TestMachineExecKeepsStatusStdinAndDollars(t *testing.T) {
	a := MachineExec("sp-a", "root", "read x; echo \"got $x $((1+1)) %n\"; exit 7", false)
	last := a[len(a)-1]
	if strings.ContainsAny(last, "$%") {
		t.Fatalf("systemd would expand this: %s", last)
	}
	c := exec.Command("bash", "-c", last)
	c.Stdin = strings.NewReader("in\n")
	out, err := c.Output()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 7 || string(out) != "got in 2 %n\n" {
		t.Fatalf("%v %q", err, out)
	}
	if s := strings.Join(MachineExec("sp-a", "dev", "true", true), " "); !strings.Contains(s, "--uid=dev") || !strings.Contains(s, "/bin/bash -lc") {
		t.Fatal(s)
	}
}
