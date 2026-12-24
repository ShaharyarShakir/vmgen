package dash

// One tab per subject of a machine. A new one is a function here and a line in "tabs".

import (
	"fmt"
	"os"
	"strings"

	"vmgen/internal/envs"
)

type tab struct {
	name  string
	lines func(m *model, r row) []string
	tail  bool // long text: show its end
}

var tabs = []tab{
	{name: "Info", lines: infoTab},
	{name: "Tools", lines: toolsTab},
	{name: "Services", lines: servicesTab},
	{name: "Ports", lines: portsTab},
	{name: "Log", lines: logTab, tail: true},
}

func labelled(name, value string) string { return cMuted.Render(fit(name, 10)) + value }

func state(r row) string {
	switch {
	case r.state == "running":
		return cGood.Render("running")
	case r.running:
		return cBad.Render(r.state)
	}
	return cMuted.Render("stopped")
}

func infoTab(m *model, r row) []string {
	e := r.env
	idle := fmt.Sprintf("stops after %d quiet minutes", e.Idle)
	if e.Idle == 0 {
		idle = "never stops by itself"
	}
	allow := cMuted.Render("none (vmgen allow " + e.Name + " PORT)")
	if len(e.Allow) > 0 {
		allow = strings.Trim(fmt.Sprint(e.Allow), "[]")
	}
	project := cMuted.Render("no vmgen.yaml, or as it says")
	if r.changed {
		project = "vmgen.yaml changed (u updates the machine)"
	}
	return []string{
		labelled("State", state(r)),
		labelled("Folder", folderLine(e)),
		labelled("Memory", fmt.Sprintf("%s in use, %d MiB at most", r.memory, e.Memory)),
		labelled("CPUs", fmt.Sprint(e.CPUs)),
		labelled("Idle", idle),
		labelled("Added", dashed(e.Sets)),
		labelled("Services", dashed(e.Services)),
		labelled("Ports", dashed(r.ports)),
		labelled("Allowed", allow),
		labelled("Project", project),
		"",
		labelled("Shell", "vmgen shell "+e.Name),
		labelled("ssh", "ssh "+e.Name+".vmgen"),
	}
}

// wrapped lays words out in indented lines of at most w cells.
func wrapped(words []string, w int) []string {
	var out []string
	line := ""
	for _, word := range words {
		if line != "" && len(line)+1+len(word) > w {
			out, line = append(out, "  "+line), ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, "  "+line)
	}
	return out
}

func toolsTab(m *model, r row) []string {
	w := m.w - sideW - 8
	var out []string
	section := func(name string, words []string) {
		out = append(out, cTitle.Render(name))
		if len(words) == 0 {
			out = append(out, cMuted.Render("  none"))
		}
		out = append(append(out, wrapped(words, w)...), "")
	}
	section("Added", r.env.Sets)
	section("Tools from the shared store", r.env.Tools)
	section("Debian packages", r.env.Packages)
	return append(out, cMuted.Render("a adds, x removes"))
}

func servicesTab(m *model, r row) []string {
	if len(r.env.Services) == 0 {
		return []string{cMuted.Render("No services. Press a and type a name such as postgres, redis or rabbitmq.")}
	}
	var out []string
	for _, n := range r.env.Services {
		s := envs.Services[n]
		dot := cMuted.Render("○ ")
		if r.state == "running" {
			dot = cGood.Render("● ")
		}
		out = append(out, dot+fit(n, 14)+fit("localhost:"+strings.Trim(strings.ReplaceAll(fmt.Sprint(s.AllPorts()), " ", ","), "[]"), 22)+cMuted.Render(s.Image))
		if s.About != "" {
			out = append(out, "  "+cMuted.Render(s.About))
		}
	}
	return append(out, "", cMuted.Render("A green dot means the machine runs, not that the service answers."))
}

func portsTab(m *model, r row) []string {
	if len(r.ports) == 0 {
		return []string{cMuted.Render("Nothing is forwarded. A port a program inside listens on appears here.")}
	}
	out := []string{cMuted.Render("Open on this computer:"), ""}
	for _, p := range r.ports {
		inside, here, moved := strings.Cut(p, ">")
		if !moved {
			here = inside
		}
		line := "  " + fit("localhost:"+here, 20)
		if moved {
			line += cMuted.Render("(" + inside + " inside; that was taken here)")
		}
		out = append(out, line)
	}
	return out
}

func logTab(m *model, r row) []string {
	b, err := os.ReadFile(r.env.ConsoleLog(m.base))
	if err != nil {
		return []string{cMuted.Render("No console log yet; the machine writes one when it starts.")}
	}
	if len(b) > 64<<10 {
		b = b[len(b)-64<<10:]
	}
	var out []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		out = append(out, clean(l))
	}
	return out
}

func folderLine(e envs.Env) string {
	if e.Try {
		return e.Folder + " (try: only inside)"
	}
	return tilde(e.Folder)
}
