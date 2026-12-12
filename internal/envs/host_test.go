package envs

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

// Uses fakes: it does not prove that a real virtiofsd or /dev/kvm behaves like them.
func TestCheckHostSaysWhatToDo(t *testing.T) {
	all := func(p string) (string, error) { return "/bin/" + p, nil }
	noVirtiofsd := func(p string) (string, error) {
		if p == "virtiofsd" {
			return "", errors.New("not found")
		}
		return all(p)
	}
	newer := func() string { return "  --readonly  " }
	older := func() string { return "  --sandbox  " }
	kvm := func(err error) func() error { return func() error { return err } }

	for _, c := range []struct {
		err  error
		want string
	}{
		{checkHost(noVirtiofsd, newer, kvm(nil), "ubuntu debian"), "sudo apt install"},
		{checkHost(noVirtiofsd, newer, kvm(nil), "nobara fedora"), "sudo dnf install"},
		{checkHost(noVirtiofsd, newer, kvm(nil), "gentoo"), "nix profile install"},
		{checkHost(all, older, kvm(nil), "ubuntu"), "too old"},
		{checkHost(all, newer, kvm(fs.ErrPermission), ""), "usermod -aG kvm"},
		{checkHost(all, newer, kvm(fs.ErrNotExist), ""), "virtualization"},
	} {
		if c.err == nil || !strings.Contains(c.err.Error(), c.want) {
			t.Errorf("want %q in %v", c.want, c.err)
		}
	}
	if err := checkHost(all, newer, kvm(nil), ""); err != nil {
		t.Errorf("a complete host: %v", err)
	}
}
