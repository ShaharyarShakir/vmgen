// Package machines is the Machines area of the web UI: the list of VMs, one VM's page, and the buttons that act on them.
// Actions run as background jobs (vmgen start NAME ...) so a slow boot never freezes the page.
package machines

import (
	"net/http"
	"sort"
	"strings"

	"vmgen/internal/ide"
	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/settings"
	"vmgen/internal/vminfo"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Machines area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Virtual Machines", Path: "/machines", Icon: "machines", Group: "Compute", Order: 20}}
}

type handler struct{ a *app.App }

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /machines", h.list)
	mux.HandleFunc("GET /machines/rows", h.rows)
	mux.HandleFunc("GET /machines/{name}", h.detail)
	mux.HandleFunc("GET /machines/{name}/panel", h.panel)
	mux.HandleFunc("POST /machines/new", h.create)
	mux.HandleFunc("POST /machines/{name}/ide/{editor}", h.ideLaunch)
	mux.HandleFunc("POST /machines/{name}/{action}", h.act)
}

// Row is one machine in the list.
type Row struct {
	Name, State, Image, Kind, Resources, SSH, SSHCmd, Forwards string
	Hub, Busy, Installer                                       bool
}

// Rows reads every VM (cheap: no qemu-img calls), filtered by q, sorted by name.
func Rows(a *app.App, q string) []Row {
	var out []Row
	q = strings.ToLower(strings.TrimSpace(q))
	for _, n := range registry.Names(a.Base) {
		m, err := registry.Load(a.Base, n)
		if err != nil {
			continue
		}
		r := Row{Name: n, State: registry.State(m), Image: m.Tag, Kind: m.Kind, Hub: m.Hub == "1",
			Resources: m.CPUs + " CPU · " + m.RAM + " · " + m.Size, Forwards: m.FwdStr, Busy: a.Jobs.Busy(n),
			Installer: m.Kind != "cloud" && m.Kind != "disk" && m.Installed != "1"}
		if m.VMUser != "" {
			r.SSH = ":" + m.Port
			r.SSHCmd = "ssh -p " + m.Port + " " + m.VMUser + "@localhost"
		}
		if q != "" && !strings.Contains(strings.ToLower(r.Name+" "+r.Image+" "+r.State+" "+r.Kind), q) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

type listData struct {
	Rows    []Row
	Q       string
	Total   int
	Running int
	Stopped int
	Form    CreateDefaults
}

// CreateDefaults pre-fills the create form from the settings (`vmgen config`).
type CreateDefaults struct {
	CPUs, RAM, Disk, Idle string
	Distros               []string
}

// Distros are the images offered in the create form (any distro:release the create command knows can be typed too).
var Distros = []string{
	"ubuntu:24.04", "ubuntu:22.04", "ubuntu:26.04", "debian:13", "debian:12",
	"fedora", "fedora:workstation", "fedora:kde", "fedora:server",
	"fedora:silverblue", "fedora:security", "fedora:i3", "fedora:xfce",
	"fedora:cinnamon", "fedora:astronomy", "fedora:cosmic", "arch",
}

func defaults() CreateDefaults {
	get := func(k string) string { v, _ := settings.Get(k); return v }
	return CreateDefaults{CPUs: get("default_cpus"), RAM: get("default_ram"), Disk: get("default_disk"), Idle: get("default_idle"), Distros: Distros}
}

func (h *handler) data(r *http.Request) listData {
	q := r.URL.Query().Get("q")
	rows := Rows(h.a, q)
	running := 0
	for _, r := range rows {
		if r.State == "running" {
			running++
		}
	}
	total := len(registry.Names(h.a.Base))
	return listData{
		Rows:    rows,
		Q:       q,
		Total:   total,
		Running: running,
		Stopped: total - running,
		Form:    defaults(),
	}
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	h.a.View.Page(w, "Machines", "/machines", "machines/list.html", h.data(r))
}

func (h *handler) rows(w http.ResponseWriter, r *http.Request) {
	h.a.View.Fragment(w, "machines/list.html", "rows", h.data(r))
}

// Detail is everything the machine page shows.
type Detail struct {
	Info      vminfo.Info
	Running   bool
	Busy      bool
	Installer bool
	ZedURL    string
	CodeURL   string
}

func (h *handler) detailData(name string) (Detail, bool) {
	if !app.NameRE.MatchString(name) || !registry.Exists(h.a.Base, name) {
		return Detail{}, false
	}
	m, err := registry.Load(h.a.Base, name)
	if err != nil {
		return Detail{}, false
	}
	nixenv.Ensure()
	info := vminfo.Build(runner.Real{}, h.a.Base, m)
	zedURL := ""
	codeURL := ""
	if m.VMUser != "" {
		zedURL = ide.ZedProtocolURL(name, m.VMUser, m.Port, "/home/"+m.VMUser)
		codeURL = ide.VSCodeProtocolURL(name, "/home/"+m.VMUser)
	}
	return Detail{
		Info:      info,
		Running:   vmrun.Listening(m),
		Busy:      h.a.Jobs.Busy(name),
		Installer: m.Kind != "cloud" && m.Kind != "disk" && m.Installed != "1",
		ZedURL:    zedURL,
		CodeURL:   codeURL,
	}, true
}

func (h *handler) detail(w http.ResponseWriter, r *http.Request) {
	d, ok := h.detailData(r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.a.View.Page(w, d.Info.Name, "/machines", "machines/detail.html", d)
}

// panel is the part of the machine page that changes (state, buttons, snapshots); the page refreshes it while a job runs.
func (h *handler) panel(w http.ResponseWriter, r *http.Request) {
	d, ok := h.detailData(r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.a.View.Fragment(w, "machines/detail.html", "panel", d)
}
