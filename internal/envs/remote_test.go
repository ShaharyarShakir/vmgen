package envs

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f"

func TestDestAndKeyChecks(t *testing.T) {
	for _, ok := range []string{"box", "dev@box", "Dev_1@box.tail1.ts.net", "100.64.0.1", "my-alias"} {
		if err := CheckDest(ok); err != nil {
			t.Error(err)
		}
	}
	for _, bad := range []string{"", "-oProxyCommand=id", "-box", "a@-box", "-a@box", "a b", "box;id", "box$(id)", "box\nHost *",
		"%h", "box%p", "'box'", "ssh://box", "box:22", "a@b@c", "../box", "box.", "::1"} {
		if CheckDest(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if k, err := PublicKey(testKey + " vmgen\n"); err != nil || k != testKey {
		t.Errorf("%q %v", k, err)
	}
	for _, bad := range []string{"", "ssh-ed25519", "ssh-ed25519 AAAA", "ssh-rsa " + strings.Fields(testKey)[1],
		testKey + "\nssh-ed25519 x", `command="id" ` + testKey, testKey + "x"} {
		if _, err := PublicKey(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The words reach the server's shell as they were, whatever is in them.
func TestRemoteCommandThroughAShell(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "vmgen"), []byte("#!/bin/sh\nprintf '[%s]' \"$@\"\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	words := []string{"run", "web", "--", "echo $(id) `id`; rm -rf /", "it's", "", "a\nb", "*"}
	c := exec.Command("sh", "-c", RemoteCommand(words))
	c.Env = append(os.Environ(), "PATH="+d+":"+os.Getenv("PATH"))
	out, err := c.Output()
	want := ""
	for _, w := range words {
		want += "[" + w + "]"
	}
	if x, ok := err.(*exec.ExitError); !ok || x.ExitCode() != 7 || string(out) != want {
		t.Errorf("%v %q", err, out)
	}
}

func TestSSHArgs(t *testing.T) {
	a, err := SSHArgs("dev@box", []string{"ls"}, false)
	if err != nil || !slices.Equal(a, []string{"-T", "--", "dev@box", RemoteCommand([]string{"ls"})}) {
		t.Errorf("%q %v", a, err)
	}
	if a, _ = SSHArgs("box", []string{"shell", "web"}, true); a[0] != "-t" {
		t.Errorf("%q", a)
	}
	if a, _ = SSHArgs("box", []string{"_proxy", "web"}, true); a[0] != "-T" || !slices.Contains(a, "ForwardAgent=no") {
		t.Errorf("%q", a)
	}
	if _, err := SSHArgs("-oProxyCommand=id", []string{"ls"}, false); err == nil {
		t.Error("an option as HOST")
	}
}

func TestRemoteConfig(t *testing.T) {
	base := t.TempDir()
	r := Remote{Dest: "dev@Box.tail.ts.net", Name: "web", User: "shay"}
	if err := SaveRemote(base, r, testKey+" root@web"); err != nil {
		t.Fatal(err)
	}
	cfg := SSHConfig(base, "/bin/vmgen")
	for _, want := range []string{"\nHost web.box.tail.ts.net.vmgen\n", "  User shay\n", "  ProxyCommand /bin/vmgen --on dev@Box.tail.ts.net _proxy web\n",
		"  StrictHostKeyChecking yes\n", "  ForwardAgent no\n", "  IdentityFile " + keyPath(base) + "\n"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("no %q in:\n%s", want, cfg)
		}
	}
	known, _ := os.ReadFile(filepath.Join(r.dir(base), "known_hosts"))
	if string(known) != "web.box.tail.ts.net.vmgen "+testKey+"\n" {
		t.Errorf("%q", known)
	}
	if len(List(base)) != 0 {
		t.Error("a connected machine is not one of this computer's")
	}
	// what a server could send, or a damaged record, stays out of the ssh config
	for _, bad := range []Remote{
		{Dest: "box", Name: "web", User: "a\n  ProxyCommand id"}, {Dest: "box", Name: "web", User: ""},
		{Dest: "box", Name: "../x", User: "a"}, {Dest: "-x", Name: "web", User: "a"}} {
		if SaveRemote(base, bad, testKey) == nil {
			t.Errorf("%+v saved", bad)
		}
	}
	if SaveRemote(base, Remote{Dest: "box", Name: "web", User: "a"}, testKey+"\n* "+testKey) == nil {
		t.Error("two lines of known_hosts")
	}
	if err := os.WriteFile(filepath.Join(r.dir(base), "remote.json"), []byte(`{"dest":"box\nHost *","name":"web","user":"a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Remotes(base); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	r.Agent = true
	if err := SaveRemote(base, r, testKey); err != nil || !strings.Contains(SSHConfig(base, "v"), "  ForwardAgent yes\n") {
		t.Error("--agent")
	}
	if err := ForgetRemote(base, Remote{Dest: r.Dest, Name: r.Name}); err != nil || len(Remotes(base)) != 0 {
		t.Error("forget", err)
	}
}

// A connected computer's key is in the machine's list, and a clone does not get it.
func TestKeysOfAMachine(t *testing.T) {
	base := t.TempDir()
	e := &Env{Name: "web", Keys: []string{testKey, "no key\nat all"}}
	if err := os.MkdirAll(e.guestDir(base), 0o755); err != nil {
		t.Fatal(err)
	}
	keys, err := e.writeKeys(base)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(keys, "\n"), "\n")
	if len(lines) != 2 || lines[1] != testKey {
		t.Errorf("%q", lines)
	}
	c, _, err := e.settingsFor(CloneOptions{Name: "two", Folder: "/x"})
	if err != nil || len(c.Keys) != 0 {
		t.Error(c.Keys, err)
	}
}
