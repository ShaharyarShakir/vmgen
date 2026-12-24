package cli

import (
	"slices"
	"testing"
)

func TestTryArguments(t *testing.T) {
	o, err := parseTry([]string{"https://github.com/a/b", "--with", "node", "--allow-site", "a.com,*.b.org", "--keep"})
	if err != nil || !o.keep || len(o.sites) != 2 || o.memory != 2048 {
		t.Fatalf("%v %+v", err, o)
	}
	for _, bad := range [][]string{{}, {"a", "b"}, {"x", "--allow-site", "127.0.0.1"}, {"x", "--git"}, {"x", "-m"}} {
		if _, err := parseTry(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	for _, bad := range []string{"http://github.com/a/b", "https://u:p@github.com/a", "ssh://git@github.com/a", "https://127.0.0.1/x",
		"https://github.com:8443/x", "/no/such/folder", "/"} {
		if _, _, _, err := trySource(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	if clone, _, host, err := trySource("https://GitHub.com/a/b"); err != nil || host != "github.com" || clone == "" {
		t.Error(clone, host, err)
	}
}

// A stranger's project cannot name a tool that would run its publisher's scripts here.
func TestTryTools(t *testing.T) {
	with, not := tryWith([]string{"node@22", "rust@nightly", "npm:evil", "cargo:evil@1", "python@3.12", "gui", "tauri", "node@latest;x",
		"ruby", "ruby@3.3", "php", "php@8.4", "elixir@1.18"})
	if !slices.Equal(with, []string{"node@22", "rust@nightly", "python@3.12", "ruby", "ruby@3.3", "php"}) || len(not) != 7 {
		t.Fatal(with, not)
	}
}
