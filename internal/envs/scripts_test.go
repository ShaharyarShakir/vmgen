package envs

import (
	"os/exec"
	"strings"
	"testing"
)

// Every shell text vmgen writes must at least parse. A mistake in one of these shows otherwise only when a
// machine boots. This proves the syntax, not what the scripts do: vmgen doctor runs them.
func TestShellTextParses(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	all := make([]string, 0, len(Services))
	for n := range Services {
		all = append(all, n)
	}
	for name, text := range map[string]string{
		"setup":              setupScript,
		"vmgen-boot":         bootScript,
		"vmgen-packages":     packagesScript,
		"vmgen-idle":         idleScript,
		"helper":             helperScript,
		"profile":            profileHead + waitShares + homeLinks + rustupLinks + shortPrompt,
		"newest kernel":      newestKernel,
		"apt proxy":          aptProxy,
		"no lookups":         noLookups,
		"name server":        setNameServer("192.0.2.1"),
		"services, none":     servicesScript(nil, nil),
		"services, all":      servicesScript(all, nil),
		"start commands":     startScript([]string{"echo 'a b'; $HOME", "x && y"}, "/p/it's here", "me"),
		"no start commands":  startScript(nil, "/p", "me"),
		"editor extensions":  extensionsScript([]string{"golang.go", "rust-lang.rust-analyzer@1.0"}),
		"zed server's links": zedLinkScript("stable", "1.3.6"),
	} {
		t.Run(name, func(t *testing.T) {
			if strings.TrimSpace(text) == "" {
				t.Fatal("empty")
			}
			c := exec.Command(bash, "-n")
			c.Stdin = strings.NewReader(text)
			// bash -n only warns about an unfinished here-document, so any output counts
			if out, err := c.CombinedOutput(); err != nil || len(out) > 0 {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
}
