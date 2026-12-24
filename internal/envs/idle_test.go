package envs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// What the idle stop counts as someone using the machine, with a stand-in for ss. That a machine then powers
// off is not proven here.
func TestIdleStopLeavesOutTheHelper(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "helper")
	script := strings.ReplaceAll(idleScript, "/tmp/vmgen-helper", marker)
	if script == idleScript {
		t.Fatal("the script does not read the helper's port")
	}
	const local = "0      0          10.0.2.15:22 "
	for what, c := range map[string]struct{ helper, conns, want string }{
		"nobody":                 {"40112", "", "0"},
		"helper, gateway":        {"40112", local + "10.0.2.2:40112 \n", "0"},
		"helper, LAN address":    {"40112", local + "192.168.1.7:40112 \n", "0"},
		"helper, mapped address": {"40112", "0 0 [::ffff:10.0.2.15]:22 [::ffff:192.168.1.7]:40112\n", "0"},
		"someone else":           {"40112", local + "192.168.1.7:40112\n" + local + "192.168.1.7:40113\n", "1"},
		"a longer port":          {"4011", local + "192.168.1.7:40112\n", "1"},
		"its number is ours":     {"40112", "0 0 10.0.2.15:40112 151.101.2.132:443\n", "1"},
		"inside only":            {"40112", "0 0 127.0.0.1:5432 127.0.0.1:50000\n", "0"},
		"no helper":              {"", local + "192.168.1.7:40112\n", "1"},
	} {
		if err := os.WriteFile(marker, []byte(c.helper+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bash, "-c", "ss() { printf %s \"$CONNS\"; }\n"+script, "vmgen-idle", "outside")
		cmd.Env = append(os.Environ(), "CONNS="+c.conns)
		out, err := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %s", what, got, err, c.want)
		}
	}
}
