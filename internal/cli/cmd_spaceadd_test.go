package cli

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWizardAnswersBecomeAnArgumentList(t *testing.T) {
	a := WizardAnswers{Folder: "/home/u/web", Name: "web", Distro: "ubuntu:24.04", Profile: "web", Tools: []string{"golang"},
		LSP: "gopls pyright", Services: []string{"postgres16", "redis"}, Packages: []string{"jq", "curl"}, Editor: true, SSH: true}
	got := strings.Join(a.Args(), " ")
	want := "/home/u/web -y -n web -d ubuntu:24.04 --profile web -t golang --lsp gopls,pyright --svc postgres16,redis -p jq curl --editor --ssh"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	// nothing optional is on by default
	min := strings.Join(WizardAnswers{Folder: "/x"}.Args(), " ")
	for _, not := range []string{"--editor", "--extras", "--ssh", "--svc", "-t", "--profile"} {
		if strings.Contains(min, not) {
			t.Errorf("an unanswered question turned on %s: %s", not, min)
		}
	}
}

// What the wizard prints must be something a shell reads back as the same arguments.
func TestWizardCommandLineRoundTrips(t *testing.T) {
	args := WizardAnswers{Folder: "/home/u/my docs/it's", Name: "x", Packages: []string{"jq"}}.Args()
	line := strings.Join(quoteForDisplay(args), " ")
	out, err := exec.Command("bash", "-c", `for a in `+line+`; do printf '%s\n' "$a"; done`).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); strings.Join(got, "\x00") != strings.Join(args, "\x00") {
		t.Fatalf("%q != %q", got, args)
	}
}

func TestDefaultSpaceName(t *testing.T) {
	for in, want := range map[string]string{"/home/u/My Project": "my-project", "/x/200-projects": "200-projects", "/x/linux_kernel__driver_dev": "linux-kernel-driver-dev", "/x/a.b": "a-b"} {
		if got := DefaultSpaceName(in); got != want {
			t.Errorf("%s -> %q, want %q", in, got, want)
		}
		if got := DefaultSpaceName(in); !spaceNameOK(got) {
			t.Errorf("%q is not a valid space name", got)
		}
	}
	if n := DefaultSpaceName("/x/" + strings.Repeat("a", 60)); len(n) > 25 {
		t.Error(n)
	}
}

func TestAddCommandNeedsOptionsOffATerminal(t *testing.T) {
	if err := cmdSpaceAdd([]string{"--bogus"}); err == nil || !strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("%v", err)
	}
	if err := cmdSpaceAdd([]string{"--tools"}); err == nil {
		t.Fatal("a flag without a value was accepted")
	}
}
