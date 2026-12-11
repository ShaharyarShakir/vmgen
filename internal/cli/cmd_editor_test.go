package cli

import (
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
