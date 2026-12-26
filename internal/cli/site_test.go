package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vmgen/internal/envs"
)

// Two pages of the site are made from the program itself. After changing a help text, a preset or a service:
//
//	go test ./internal/cli -run TestSitePages -update
var update = flag.Bool("update", false, "write the site's generated pages")

var commandGroups = []struct {
	title string
	names []string
}{
	{"Everyday", []string{"up", "try", "new", "shell", "run", "ls", "start", "stop", "rm"}},
	{"Change a machine", []string{"set", "allow", "apply", "save", "upgrade"}},
	{"Your own server", []string{"connect"}},
	{"Copy and go back", []string{"cp", "clone", "snap", "snaps", "restore", "snap-rm"}},
	{"Editors and desktop", []string{"code", "zed", "ssh-config", "tray"}},
	{"Look inside", []string{"info", "stats", "log", "search", "sets"}},
	{"vmgen itself", []string{"doctor", "tools", "cache", "base", "reset", "completion"}},
}

func commandsPage() string {
	var b strings.Builder
	b.WriteString(`---
title: Commands
description: Every vmgen command and its options, as vmgen prints them.
editUrl: false
# made by: go test ./internal/cli -run TestSitePages -update
# the help is up to 120 characters wide, so the page takes the room of the table of contents
tableOfContents: false
head:
  - tag: style
    content: ":root { --sl-content-width: 60rem; } .expressive-code { --ec-codeFontSize: 0.78rem; }"
---

This is the text that ` + "`vmgen COMMAND --help`" + ` prints. ` + "`vmgen`" + ` alone opens [the dashboard](/vmgen/guides/dashboard/).

Where a command takes ` + "`NAME`" + `, a path works too: ` + "`vmgen shell .`" + ` is the machine of the folder you are in. ` +
		"`vmgen rm`" + ` is the exception, and takes only names.
`)
	b.WriteString("\n| | |\n| --- | --- |\n")
	for _, g := range commandGroups {
		var links []string
		for _, n := range g.names {
			links = append(links, fmt.Sprintf("[%s](#%s)", n, n))
		}
		fmt.Fprintf(&b, "| %s | %s |\n", g.title, strings.Join(links, " · "))
	}
	for _, g := range commandGroups {
		fmt.Fprintf(&b, "\n## %s\n", g.title)
		for _, n := range g.names {
			fmt.Fprintf(&b, "\n### %s\n\n```text\n%s\n```\n", n, commandHelp(n))
		}
	}
	return b.String()
}

func presetsPage() string {
	var b strings.Builder
	b.WriteString(`---
title: Presets and services
description: The ready-made sets of tools for --with, and the databases and other services for --service.
editUrl: false
# made by: go test ./internal/cli -run TestSitePages -update
---

` + "`vmgen sets`" + ` prints this list for the version you have.

## Presets

For ` + "`--with`" + `, or ` + "`with:`" + ` in ` + "`vmgen.yaml`" + `. Any other name is looked up as a [mise](https://mise.jdx.dev/) tool, such as ` +
		"`zig@0.13`" + ` or ` + "`terraform`" + `.

| Preset | What it adds |
| --- | --- |
`)
	cell := strings.NewReplacer("|", `\|`, "<", "&lt;")
	for _, n := range envs.SetNames() {
		fmt.Fprintf(&b, "| `%s` | %s |\n", n, cell.Replace(envs.Sets[n].About))
	}
	b.WriteString(`
## Services

For ` + "`--service`" + `, or ` + "`services:`" + ` in ` + "`vmgen.yaml`" + `. See [Add a database](/vmgen/guides/databases/).

| Service | What it is | Ports on localhost |
| --- | --- | --- |
`)
	for _, n := range envs.ServiceNames() {
		var ports []string
		for _, p := range envs.Services[n].AllPorts() {
			ports = append(ports, fmt.Sprint(p))
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", n, cell.Replace(envs.Services[n].About), strings.Join(ports, ", "))
	}
	b.WriteString(`
## Make your own

A preset is a small file, ` + "`~/.vms/presets/NAME.preset`" + `:

` + "```text title=\"~/.vms/presets/shop.preset\"" + `
about: what our shop needs
include: node
tools: terraform
apt: libpq-dev graphicsmagick
services: postgres
` + "```" + `

` + "`include`" + ` takes in other presets, ` + "`tools`" + ` are mise tools, and ` + "`apt`" + ` are Debian packages. An optional ` + "`check`" + ` is a command that
` + "`vmgen doctor --presets shop`" + ` runs in a throwaway machine to see that the preset works.

A service is ` + "`~/.vms/services/NAME.service`" + `:

` + "```text title=\"~/.vms/services/memcached.service\"" + `
about: Memcached
image: docker.io/library/memcached:1-alpine
port: 11211
` + "```" + `

It can also have ` + "`env`" + ` (one ` + "`KEY=VALUE`" + ` a line), ` + "`volume`" + ` (the folder in the container whose content is kept) and ` + "`ports`" + ` (more
ports). Others do not have your files: ` + "`vmgen save`" + ` writes the tools of your own presets out in ` + "`vmgen.yaml`" + `.
`)
	return b.String()
}

func TestSitePages(t *testing.T) {
	dir := filepath.Join("..", "..", "site", "src", "content", "docs", "reference")
	for name, want := range map[string]string{"commands.md": commandsPage(), "presets.md": presetsPage()} {
		path := filepath.Join(dir, name)
		if *update {
			if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s is not what vmgen says now (%v); run: go test ./internal/cli -run TestSitePages -update", path, err)
		}
	}
}

// Every command has help, and is on the site's page.
func TestCommandHelp(t *testing.T) {
	var onPage []string
	for _, g := range commandGroups {
		onPage = append(onPage, g.names...)
	}
	for n := range native {
		if _, alias := aliases[n]; alias || strings.HasPrefix(n, "_") || n == "ui" || n == "help" || n == "env" {
			continue
		}
		if !strings.HasPrefix(commandHelp(n), "usage: vmgen ") {
			t.Errorf("%s has no help: %q", n, commandHelp(n))
		}
		if !slices.Contains(onPage, n) {
			t.Errorf("%s is not in commandGroups", n)
		}
	}
	for cmd, want := range map[string]string{
		"stop":    "usage: vmgen start | stop NAME ",
		"zed":     "usage: vmgen code|zed ",
		"restore": "usage: vmgen restore [-y] NAME LABEL ",
	} {
		if got := commandHelp(cmd); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q", cmd, got)
		}
	}
	if h := commandHelp("doctor"); strings.Count(h, "vmgen doctor") != 2 || strings.Contains(h, "How it works") {
		t.Errorf("doctor: %q", h)
	}
	if h := commandHelp("nosuch"); h != "" {
		t.Errorf("nosuch: %q", h)
	}
	t.Setenv("VMGEN_HOME", t.TempDir())
	// it must not run the command: this one would build a base disk
	if code := Main([]string{"base", "--help"}); code != 0 {
		t.Errorf("base --help: %d", code)
	}
}
