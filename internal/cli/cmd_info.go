package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() {
	register(cmdInfo, "info")
	register(cmdStats, "stats")
}

const (
	infoUsage = `usage: vmgen info [NAME] [--json]

  Everything about one environment (NAME: this folder's when left out). It does not start it. Of the project's
  variables only the names are shown, and its setup and start commands are not.`
	statsUsage = `usage: vmgen stats [NAME] [--json]

  What the running environments use on this computer now, or one of them, also when it is stopped. It is read
  here, not inside, so nothing is started and the idle time goes on.

  CPU      over about one second; 100% is one processor
  MEMORY   what QEMU and its helpers (folder servers, network, port and window forwarding) hold here
  DISK     its own disk with its snapshots, without the shared base disk
  CACHE    what it downloaded for itself, on top of the shared downloads`
)

// listed is one environment in "vmgen ls --json". Scripts read these names (site: reference/scripts): add fields,
// do not rename or remove them. Lists are never null, unless a comment says so.
type listed struct {
	Name   string      `json:"name"`
	State  string      `json:"state"`  // stopped, running or paused
	Reason string      `json:"reason"` // QEMU's word for why it is paused, else ""
	Folder string      `json:"folder"`
	Try    bool        `json:"try"` // vmgen try: folder is only inside
	With   []string    `json:"with"`
	Git    bool        `json:"git"`
	Ports  []envs.Port `json:"ports"`
	SSH    string      `json:"ssh"` // host name for ssh, once vmgen ssh-config is installed
}

// detailed is "vmgen info --json": the same and more.
type detailed struct {
	listed
	Tools       []envs.Tool        `json:"tools"`
	Packages    []string           `json:"packages"`
	Services    []envs.ServiceInfo `json:"services"`
	Allow       []int              `json:"allow"`
	Sites       []string           `json:"sites"`
	Repo        string             `json:"repo"`      // the .git folder shared with it, of a Git worktree; "" when none
	Variables   []string           `json:"variables"` // names only: the values can be secrets
	Extensions  []string           `json:"extensions"`
	MemoryMiB   int                `json:"memory_mib"`
	CPUs        int                `json:"cpus"`
	IdleMinutes int                `json:"idle_minutes"` // 0: never stops by itself
	Snapshots   []snapInfo         `json:"snapshots"`    // null when they could not be read
	DiskBytes   int64              `json:"disk_bytes"`
	CacheBytes  int64              `json:"cache_bytes"`
	FileChanged bool               `json:"file_changed"` // vmgen.yaml or its lock is not what it was made from
	Base        string             `json:"base"`
	Created     time.Time          `json:"created"`
}

type snapInfo struct {
	Name  string    `json:"name"`
	Taken time.Time `json:"taken"`
}

func some[T any](l []T) []T { return append([]T{}, l...) }

func listedOf(base string, e *envs.Env) listed {
	l := listed{Name: e.Name, Folder: e.Folder, Try: e.Try, With: some(e.Sets), Git: e.Git,
		Ports: e.PortMap(base), SSH: e.Name + ".vmgen"}
	l.State, l.Reason = e.State(base)
	return l
}

func detailedOf(base string, e *envs.Env) (detailed, error) {
	d := detailed{listed: listedOf(base, e), Tools: e.ToolList(), Packages: some(e.Packages), Services: e.ServiceList(),
		Allow: some(e.Allow), Sites: some(e.Sites), Repo: e.Repo, Variables: []string{}, Extensions: some(e.Extensions),
		MemoryMiB: e.Memory, CPUs: e.CPUs, IdleMinutes: e.Idle, FileChanged: e.FileChanged(), Base: e.Base, Created: e.Created}
	for k := range e.Vars {
		d.Variables = append(d.Variables, k)
	}
	slices.Sort(d.Variables)
	d.DiskBytes, d.CacheBytes = e.DiskUse(base)
	snaps, err := envs.Snapshots(base, e)
	if err != nil {
		return d, err
	}
	d.Snapshots = []snapInfo{}
	for _, s := range snaps {
		d.Snapshots = append(d.Snapshots, snapInfo{s.Name, s.Date.UTC()})
	}
	return d, nil
}

func printJSON(w io.Writer, v any) error {
	j := json.NewEncoder(w)
	j.SetIndent("", "  ")
	j.SetEscapeHTML(false)
	return j.Encode(v)
}

func lsJSON(base string) error {
	list := []listed{}
	for _, e := range envs.List(base) {
		list = append(list, listedOf(base, e))
	}
	return printJSON(os.Stdout, list)
}

func cmdInfo(args []string) error {
	e, flags, err := projectArgs(args, infoUsage, "--json")
	if err != nil {
		return err
	}
	d, err := detailedOf(registry.Base(), e)
	if err != nil {
		ui.Warn("its snapshots could not be read: %v", err)
	}
	if len(flags) > 0 {
		return printJSON(os.Stdout, d)
	}
	return printInfo(os.Stdout, d)
}

func printInfo(out io.Writer, d detailed) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	// a folder's name can come from a stranger's repository
	line := func(what, value string) { fmt.Fprintf(w, "%s\t%s\n", what, clean(dashIfEmpty(value))) }
	words := func(what string, l []string) { line(what, strings.Join(l, " ")) }

	line("name", d.Name)
	state := d.State
	if d.Reason != "" {
		state = strings.ReplaceAll(envs.Explain(d.Reason), "NAME", d.Name)
	}
	line("state", state)
	folder := d.Folder
	if d.Try {
		folder += " (try: only inside)"
	}
	line("folder", folder)
	if d.FileChanged {
		line("", "its vmgen.yaml or vmgen.lock changed since (vmgen apply "+d.Name+")")
	}
	words("with", d.With)
	var tools, services, ports, snaps []string
	for _, t := range d.Tools {
		if t.Version == "" {
			tools = append(tools, t.Spec+" (no exact version)")
		} else {
			tools = append(tools, t.Name+"@"+t.Version)
		}
	}
	line("tools", strings.Join(tools, ", "))
	words("packages", d.Packages)
	for _, s := range d.Services {
		services = append(services, fmt.Sprintf("%s (port %d, %s)", s.Name, s.Port, s.Image))
	}
	line("services", strings.Join(services, ", "))
	for _, p := range d.Ports {
		t := fmt.Sprint(p.Inside)
		if p.Here != p.Inside {
			t += fmt.Sprintf(">%d", p.Here)
		}
		if p.Always {
			t += " (always)"
		}
		ports = append(ports, t)
	}
	line("ports", strings.Join(ports, ", "))
	line("allowed ports", portText(d.Allow))
	if d.Try {
		words("allowed sites", d.Sites)
	}
	if len(d.Variables) > 0 {
		line("variables", strings.Join(d.Variables, " ")+" (names only)")
	}
	if len(d.Extensions) > 0 {
		words("extensions", d.Extensions)
	}
	git := "off"
	if d.Git {
		git = "on"
	}
	line("git", git)
	if d.Repo != "" {
		line("repository", d.Repo)
	}
	line("limits", fmt.Sprintf("%d MiB memory, %d cpus", d.MemoryMiB, d.CPUs))
	idle := fmt.Sprintf("stops after %d minutes", d.IdleMinutes)
	if d.IdleMinutes == 0 {
		idle = "never stops by itself"
	}
	line("idle", idle)
	line("ssh", d.SSH)
	for _, s := range d.Snapshots {
		snaps = append(snaps, s.Name)
	}
	if d.Snapshots == nil {
		snaps = []string{"?"}
	}
	line("snapshots", strings.Join(snaps, ", "))
	line("disk", fmt.Sprintf("%s, and %s of its own downloads", size(d.DiskBytes), size(d.CacheBytes)))
	line("created", d.Created.Local().Format("2006-01-02 15:04"))
	return w.Flush()
}

func cmdStats(args []string) error {
	var name []string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "-") || len(name) > 0:
			return ui.Die("%s", statsUsage)
		default:
			name = append(name, a)
		}
	}
	base := registry.Base()
	var list []*envs.Env
	if len(name) > 0 {
		e, _, err := load(name, statsUsage)
		if err != nil {
			return err
		}
		list = append(list, e)
	} else {
		for _, e := range envs.List(base) {
			if e.PID(base) != 0 {
				list = append(list, e)
			}
		}
	}
	if len(list) == 0 && !asJSON {
		ui.Info("no environment runs (vmgen ls)")
		return nil
	}
	use := envs.Stats(base, list, time.Second)
	if asJSON {
		return printJSON(os.Stdout, use)
	}
	return printStats(os.Stdout, use)
}

func printStats(out io.Writer, use []envs.Usage) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tUPTIME\tCPU\tMEMORY\tDISK\tCACHE")
	for _, u := range use {
		up, cpu, mem := "-", "-", "-"
		if u.State != "stopped" {
			up = (time.Duration(u.UptimeSeconds) * time.Second).String()
			cpu = fmt.Sprintf("%.1f%%", u.Total.CPUPercent)
			mem = fmt.Sprintf("%s (helpers %s)", size(u.Total.MemoryBytes), size(u.Helpers.MemoryBytes))
		}
		state := u.State
		if u.Reason != "" {
			state += " (" + u.Reason + ")"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", u.Name, state, up, cpu, mem, size(u.DiskBytes), size(u.CacheBytes))
	}
	return w.Flush()
}

func size(b int64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.1f GiB", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%d MiB", (b+(1<<19))>>20)
}
