package cli

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vmgen/internal/envs"
)

type exit int

func (e exit) Error() string { return "exit" }
func (e exit) ExitCode() int { return int(e) }

func fakeSSH(t *testing.T, f func(args []string, out io.Writer) error) {
	old := sshRun
	t.Cleanup(func() { sshRun = old })
	sshRun = func(args []string, _ io.Reader, out, _ io.Writer) error { return f(args, out) }
}

func TestOnPassesExitCodeAndRefusesOptions(t *testing.T) {
	var got []string
	fakeSSH(t, func(args []string, _ io.Writer) error { got = args; return exit(3) })
	if code := Main([]string{"--on", "box", "run", "web", "--", "false"}); code != 3 {
		t.Error(code)
	}
	if !slices.Contains(got, "box") || got[len(got)-1] != envs.RemoteCommand([]string{"run", "web", "--", "false"}) {
		t.Errorf("%q", got)
	}
	got = nil
	for _, args := range [][]string{{"--on", "-oProxyCommand=id", "ls"}, {"--on", "box"}, {"--on"}} {
		if code := Main(args); code == 0 || got != nil {
			t.Error(args, code, got)
		}
	}
}

// connect writes only what checks out into ~/.ssh.
func TestConnect(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f"
	home, vms := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("VMGEN_HOME", vms)
	config := filepath.Join(home, ".ssh", "vmgen.config")
	answer := `{"user":"a\n  ProxyCommand id","host_key":"` + key + `"}`
	fakeSSH(t, func(args []string, out io.Writer) error {
		if args[0] != "-T" {
			t.Errorf("a terminal would mix messages into the answer: %q", args)
		}
		_, _ = io.WriteString(out, "motd\n"+answer+"\n")
		return nil
	})
	if code := Main([]string{"connect", "box", "web"}); code == 0 {
		t.Error("a hostile user name was taken")
	}
	if _, err := os.Stat(config); err == nil {
		t.Error("written")
	}
	answer = `{"user":"dev","host_key":"` + key + `","folder":"/home/dev/app"}`
	if code := Main([]string{"connect", "box", "web"}); code != 0 {
		t.Fatal(code)
	}
	b, _ := os.ReadFile(config)
	if !strings.Contains(string(b), "Host web.box.vmgen\n") {
		t.Errorf("%s", b)
	}
	for _, args := range [][]string{{"connect", "-oX", "web"}, {"connect", "box", "../web"}, {"connect", "box"}} {
		if Main(args) == 0 {
			t.Error(args)
		}
	}
	answer = ""
	if code := Main([]string{"connect", "--remove", "box", "web"}); code != 0 {
		t.Fatal(code)
	}
	if b, _ = os.ReadFile(config); strings.Contains(string(b), "web.box") {
		t.Errorf("%s", b)
	}
}
