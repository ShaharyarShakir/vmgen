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
	passt := func() string { return "  --map-host-loopback ADDR  --dns-host ADDR" }
	passt2408 := func() string { return "  --map-host-loopback ADDR" }
	kvm := func(err error) func() error { return func() error { return err } }

	for _, c := range []struct {
		err  error
		want string
	}{
		{checkHost(noVirtiofsd, newer, passt, kvm(nil), "debian"), "sudo apt install"},
		{checkHost(noVirtiofsd, newer, passt, kvm(nil), "debian ubuntu"), "Ubuntu's own packages do not work"},
		{checkHost(noVirtiofsd, newer, passt, kvm(nil), "nobara fedora"), "sudo dnf install"},
		{checkHost(noVirtiofsd, newer, passt, kvm(nil), "gentoo"), "nix profile install"},
		{checkHost(all, older, passt, kvm(nil), "ubuntu"), "virtiofsd is too old"},
		{checkHost(all, newer, older, kvm(nil), "ubuntu"), "passt is too old"},
		{checkHost(all, newer, passt2408, kvm(nil), "ubuntu"), "passt is too old"},
		{checkHost(all, newer, passt, kvm(fs.ErrPermission), ""), "usermod -aG kvm"},
		{checkHost(all, newer, passt, kvm(fs.ErrNotExist), ""), "virtualization"},
	} {
		if c.err == nil || !strings.Contains(c.err.Error(), c.want) {
			t.Errorf("want %q in %v", c.want, c.err)
		}
	}
	if err := checkHost(all, newer, passt, kvm(nil), ""); err != nil {
		t.Errorf("a complete host: %v", err)
	}
}
