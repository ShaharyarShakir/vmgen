// Command vmgen creates and manages cloud-init VMs on quickemu.
package main

import (
	"os"

	"vmgen/internal/cli"
	"vmgen/internal/prompt"
	"vmgen/internal/tui"
	"vmgen/internal/ui"
)

func main() {
	// the full-screen-free terminal UI is used when a person is at the keyboard; pipes and VMGEN_PLAIN get plain prompts
	if ui.IsTerminal() && os.Getenv("VMGEN_PLAIN") == "" && os.Getenv("TERM") != "dumb" {
		prompt.Default = tui.New()
	}
	os.Exit(cli.Main(os.Args[1:]))
}
