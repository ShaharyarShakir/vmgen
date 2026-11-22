package sshconf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vmgen/internal/registry"
)

// ssh -G prints how ssh itself reads the file, which is what VS Code Remote-SSH and "ssh space-NAME" use.
// It does not prove that a login to a real space works.
func TestSpaceHostBlockIsReadBySSH(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
	base := t.TempDir()
	key := filepath.Join(base, "hub", "id_ed25519")
	m := &registry.Meta{Name: "hub", Port: "2610", VMUser: "dev", Key: key + ".pub", Hub: "1"}
	if err := m.Write(base); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(base, ".spaces"), 0o755)
	os.WriteFile(filepath.Join(base, ".spaces", "web.env"), []byte("folder=/home/u/web\nhub=hub\nmachine=sp-web\nsshport=2901\n"), 0o644)
	os.WriteFile(filepath.Join(base, ".spaces", "nossh.env"), []byte("folder=/x\nhub=hub\nmachine=sp-nossh\n"), 0o644)

	text, _ := Render(base, "")
	conf := filepath.Join(t.TempDir(), "vmgen.conf")
	os.WriteFile(conf, []byte(text), 0o600)
	out, err := exec.Command("ssh", "-G", "-F", conf, "space-web").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := string(out)
	for _, w := range []string{"hostname localhost\n", "port 2901\n", "identitiesonly yes\n", "stricthostkeychecking false\n", "identityfile " + key} {
		if !strings.Contains(got, w) {
			t.Errorf("ssh reads the block without %q:\n%s", w, got)
		}
	}
	if !strings.HasPrefix(strings.Split(got, "user ")[1], os.Getenv("USER")) && os.Getenv("USER") != "" {
		t.Errorf("user: %s", got)
	}
	if strings.Contains(text, "Host space-nossh") {
		t.Error("a space without an ssh server must not get a block")
	}
	// the file must parse cleanly as a whole
	if out, err := exec.Command("ssh", "-G", "-F", conf, "hub").CombinedOutput(); err != nil || !strings.Contains(string(out), "port 2610") {
		t.Fatalf("%v\n%s", err, out)
	}
}
