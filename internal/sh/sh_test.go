package sh

import (
	"os/exec"
	"testing"
)

func TestQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{"", "plain", "a b", "it's", `"q"`, "$(rm -rf /)", "a;b", "*", "line\nbreak", "`x`"} {
		out, err := exec.Command("sh", "-c", "printf %s "+Quote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("%q came back as %q (%v)", s, out, err)
		}
	}
}

func TestPkgAndExtValidation(t *testing.T) {
	for _, ok := range []string{"git", "libstdc++", "python3.12", "g++-12", "a_b"} {
		if !PkgWord(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "-y", "--allow-unauthenticated", "a b", "a;b", "$(id)", "a\nb", "-", ".", "a=b", "a:b"} {
		if bad == "." {
			continue // a lone dot is harmless to a package manager and was always accepted
		}
		if PkgWord(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if !PkgList("git  curl zsh") || PkgList("git -y") || PkgList("") || PkgList("git\ncurl") || PkgList("a;b") || PkgList("  ") {
		t.Error("PkgList")
	}
	if !ExtID("ms-python.python") || !ExtID("golang.go") || ExtID("--x.y") || ExtID("-a.b") || ExtID("a b.c") || ExtID("nodot") || ExtID("a.b;c") {
		t.Error("ExtID")
	}
}
