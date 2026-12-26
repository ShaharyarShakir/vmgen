package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Text only: this does not prove ssh, VS Code or Zed accept the result.

func TestIncludeGoesFirstOnceAndComesOut(t *testing.T) {
	old := "Include ~/.ssh/vmgen.conf\n\nHost x\n  User y\n"
	got := addInclude(old)
	if !strings.HasPrefix(got, "# vmgen") || !strings.Contains(got, includeLine+"\n\nInclude ~/.ssh/vmgen.conf") {
		t.Fatalf("got\n%s", got)
	}
	if addInclude(got) != got {
		t.Fatal("added twice")
	}
	if removeInclude(got) != old {
		t.Fatalf("remove gave\n%q", removeInclude(got))
	}
}

// ssh keeps the first value it finds, so vmgen's file has to come before settings for every host.
func TestIncludeMovesAboveSettingsForEveryHost(t *testing.T) {
	old := "# mine\nAddKeysToAgent yes\n\n" + includeLine + "\nInclude ~/other\n\nHost a\n  User b\n"
	got := addInclude(old)
	if strings.Index(got, includeLine) > strings.Index(got, "AddKeysToAgent") || strings.Count(got, includeLine) != 1 {
		t.Fatalf("not moved up once:\n%s", got)
	}
	for _, keep := range []string{"# mine\n", "AddKeysToAgent yes\n", "Include ~/other\n", "Host a\n  User b\n"} {
		if !strings.Contains(got, keep) {
			t.Errorf("lost %q", keep)
		}
	}
	if addInclude(got) != got {
		t.Error("changed again the second time")
	}
	if fine := "# mine\n\n" + includeLine + "\nAddKeysToAgent yes\n"; addInclude(fine) != fine {
		t.Error("moved a line that was already first")
	}
}

// An empty "User" line in the included file would stop ssh for every host.
func TestNoSSHConfigWithoutAUser(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USER", "")
	if _, err := writeSSHConfig(); err == nil {
		t.Error("written without a user name")
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh", "vmgen.config")); err == nil {
		t.Error("the file is there")
	}
}
