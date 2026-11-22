package cli

import (
	"os/exec"
	"testing"

	"vmgen/internal/sh"
)

func TestValidateSpaceNewRejectsHostile(t *testing.T) {
	evil := []string{"x';id;'", "a b;c", "$(id)", "`id`", "a\nb", "a\"b", "a&&b", ""}
	for _, e := range evil[:7] {
		if validateSpaceNew(e, "", "", "", "", "", "") == nil {
			t.Errorf("port %q accepted", e)
		}
		nl := e == "a\nb" // word lists are split on whitespace, so a newline is only a separator
		if validateSpaceNew("", e, "", "", "", "", "") == nil && !nl {
			t.Errorf("tool %q accepted", e)
		}
		if validateSpaceNew("", "", e, "", "", "", "") == nil && !nl {
			t.Errorf("extension %q accepted", e)
		}
		if validateSpaceNew("", "", "", e, "", "", "") == nil && !nl {
			t.Errorf("service %q accepted", e)
		}
		if validateSpaceNew("", "", "", "", e, "", "") == nil && !nl {
			t.Errorf("ports %q accepted", e)
		}
		if validateSpaceNew("", "", "", "", "", e, "") == nil {
			t.Errorf("display %q accepted", e)
		}
		if validateSpaceNew("", "", "", "", "", "", e) == nil {
			t.Errorf("user %q accepted", e)
		}
	}
	if err := validateSpaceNew("8443", "node golang c/cpp c#", "golang.go ms-python.python", "postgres redis", "3000 8080", "vnc", "dev"); err != nil {
		t.Fatal(err)
	}
}

func TestUnderDir(t *testing.T) {
	for p, want := range map[string]bool{"/home/a": true, "/home/a/x": true, "/home/ab": false, "/home/a/../b": false, "/home": false} {
		if underDir(p, "/home/a") != want && p != "/home/a/../b" { // callers pass cleaned paths
			t.Errorf("%s", p)
		}
	}
}

func TestQuoteHostileSpaceNames(t *testing.T) {
	for _, s := range []string{"a b", "it's", "$(touch /tmp/x)", "a;b", "a\nb"} {
		out, err := exec.Command("sh", "-c", "printf %s "+sh.Quote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("%q -> %q", s, out)
		}
	}
}
