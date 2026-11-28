package cli

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vmgen/internal/agent"
)

func TestParseAgentNew(t *testing.T) {
	s, err := parseAgentNew([]string{"--agent", "shell", "--budget", "2h", "--", "-x; y", "/p"})
	if err != nil || s.Task != "-x; y" || s.Folder != "/p" || s.Agent != "shell" || s.Budget != 2*time.Hour {
		t.Fatal(s, err)
	}
	for _, bad := range [][]string{{}, {"a", "b", "c"}, {"--budget", "soon", "x"}, {"--sandbox", "x"}, {"x", "--model"}} {
		if _, err := parseAgentNew(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Fake systemd-run, getent and chown: this shows the scripts parse and that a hostile task reaches the
// command as one argument. It does not show that a real machine runs them.
func TestStartScript(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	home, bin := t.TempDir(), t.TempDir()
	fake := func(name, body string) {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	fake("getent", `echo "u:x:1:1::`+home+`:/bin/sh"`)
	fake("chown", "exit 0")
	fake("install", `for last; do :; done; mkdir -p "$last"`)
	fake("systemd-run", `for last; do :; done; HOME=`+home+` sh -c "true" && HOME=`+home+` bash "$last"`)
	task := `'; touch /tmp/pwned; echo "$(id)" '`
	script, err := startScript(me.Username, agent.Job{
		Command: []string{"printf", "%s|", "--", agent.TaskArg}, Task: task, Budget: time.Minute,
		Env: map[string]string{"K": "v'; exit 3; '"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// the run script does "cd /workspace", which the test computer may lack: point it at a temp folder
	c := exec.Command("bash", "-s")
	c.Stdin = strings.NewReader(strings.Replace(script, "systemd-run --quiet", `sed -i 's|cd /workspace|cd /|' "$d/run.sh"
systemd-run --quiet`, 1))
	c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(home, ".vmgen-agent", n)); return string(b) }
	if read("log") != "--|"+task+"|" || strings.TrimSpace(read("exit")) != "0" {
		t.Fatalf("log %q exit %q", read("log"), read("exit"))
	}
	if _, err := os.Stat(filepath.Join(home, ".vmgen-agent", "env")); !os.IsNotExist(err) {
		t.Error("the file with the key was left behind")
	}
	if _, err := startScript("u", agent.Job{Env: map[string]string{"a;b": "x"}}, nil); err == nil {
		t.Error("bad variable name accepted")
	}
}

func TestParseStatus(t *testing.T) {
	if st := parseStatus("unit=active\nexit=\n"); !st.Running || st.Exit != nil {
		t.Error(st)
	}
	if st := parseStatus("unit=inactive\nexit=124\n"); st.Running || st.Exit == nil || *st.Exit != 124 {
		t.Error(st)
	}
	if st := parseStatus("unit=failed\nexit=\n"); st.Running || st.Exit != nil {
		t.Error(st)
	}
}
