// Package spacesui is the Workspaces area of the web UI: project workspaces (a hub machine with an editor in the browser).
package spacesui

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"vmgen/internal/hub"
	"vmgen/internal/space"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Workspaces area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Workspaces", Path: "/spaces", Icon: "folder-open", Group: "Compute", Order: 10}}
}

// SpaceRow is one workspace in the list.
type SpaceRow struct {
	Name      string
	Status    string
	Busy      bool
	Folder    string
	Distro    string
	Hub       string
	Port      string
	Tools     []string
	Autostart bool
	EditorURL string // set only while it is running
}

// SpacesData holds the rows and the numbers above them.
type SpacesData struct {
	Total   int
	Running int
	Rows    []SpaceRow
	Hubs    []string
	Tools   []string
	Distros []string
	Home    string
}

var tools = []string{"node", "python", "go", "rust", "zig", "c", "java"}

func key(name string) string { return "space:" + name }

// GetSpacesData returns all workspace rows and aggregate metrics. It never starts anything: a workspace whose hub is stopped is
// simply shown as stopped.
func GetSpacesData(base string) SpacesData {
	d := SpacesData{Hubs: hub.HubNames(base), Tools: tools, Distros: []string{"fedora", "arch", "ubuntu:24.04", "ubuntu:26.04", "debian:13", "debian:12"}}
	d.Home, _ = os.UserHomeDir()
	for _, n := range space.Names(base) {
		sp, err := space.Load(base, n)
		if err != nil {
			continue
		}
		st := space.MachineState(base, sp.Hub, sp.Machine)
		r := SpaceRow{Name: n, Status: st, Folder: sp.Folder, Distro: sp.Distro, Hub: sp.Hub, Port: sp.Port,
			Tools: strings.Fields(sp.Tools), Autostart: sp.Autostart == "1"}
		if st == "running" {
			d.Running++
			if sp.HasEditor() {
				r.EditorURL = fmt.Sprintf("http://127.0.0.1:%s/?folder=/workspace", sp.Port)
			}
		}
		d.Rows = append(d.Rows, r)
	}
	d.Total = len(d.Rows)
	return d
}

type handler struct{ a *app.App }

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /spaces", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Workspaces", "/spaces", "spacesui/list.html", h.data())
	})
	mux.HandleFunc("GET /spaces/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /spaces/new", h.create)
	mux.HandleFunc("POST /spaces/{name}/{action}", h.act)
	mux.HandleFunc("GET /spaces/{name}", h.page)
	mux.HandleFunc("GET /spaces/{name}/panel", h.panel)
	mux.HandleFunc("GET /spaces/{name}/live", h.live)
	mux.HandleFunc("GET /spaces/{name}/open", h.open)
	mux.HandleFunc("POST /spaces/{name}/do/{action}", h.do)
}

func (h *handler) data() SpacesData {
	d := GetSpacesData(h.a.Base)
	for i := range d.Rows {
		d.Rows[i].Busy = h.a.Jobs.Busy(key(d.Rows[i].Name))
	}
	return d
}

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "spacesui/list.html", "rows", h.data())
}

var spaceActions = map[string]struct {
	label string
	args  func(n string) []string
}{
	"start":     {"start workspace", func(n string) []string { return []string{"space", "start", n} }},
	"stop":      {"stop workspace", func(n string) []string { return []string{"space", "stop", n} }},
	"rm":        {"remove workspace", func(n string) []string { return []string{"space", "rm", "-y", n} }},
	"backup":    {"back up workspace", func(n string) []string { return []string{"space", "backup", n} }},
	"autostart": {"autostart workspace", nil},
}

func (h *handler) act(w http.ResponseWriter, r *http.Request) {
	name, action := r.PathValue("name"), r.PathValue("action")
	act, ok := spaceActions[action]
	if !ok || !app.Valid(name) || !space.Exists(h.a.Base, name) {
		http.NotFound(w, r)
		return
	}
	if action == "autostart" { // a switch, not a job
		f, _ := app.Form(r)
		v := ""
		if f != nil && f("on") == "1" {
			v = "1"
		}
		if err := space.SetKey(h.a.Base, name, "autostart", v); err != nil {
			h.rows(w)
			h.a.Notify(w, err.Error(), true)
			return
		}
		h.rows(w)
		h.a.Notify(w, "autostart for "+name+": "+map[bool]string{true: "on", false: "off"}[v == "1"], false)
		return
	}
	label := act.label + " " + name
	j, msg, bad := h.a.Start(label, key(name), act.args(name)...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

// create starts `vmgen space create FOLDER ...`. The folder must be a real folder under the home folder, because that is all a
// hub can see.
func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	folder, name, distro, hubName := f("folder"), f("name"), f("distro"), f("hub")
	if folder == "" || !filepath.IsAbs(folder) {
		h.a.Fail(w, "Folder: the full path of a project folder, for example /home/you/code/api.")
		return
	}
	folder = filepath.Clean(folder)
	home, _ := os.UserHomeDir()
	if st, e := os.Stat(folder); e != nil || !st.IsDir() {
		h.a.Fail(w, "Folder: "+folder+" is not a folder on this computer.")
		return
	}
	if folder != home && !strings.HasPrefix(folder, home+"/") {
		h.a.Fail(w, "Folder: it must be inside your home folder ("+home+"); that is all a hub can see.")
		return
	}
	if name != "" && !app.Valid(name) {
		h.a.Fail(w, "Name: letters, digits and hyphens.")
		return
	}
	if name != "" && space.Exists(h.a.Base, name) {
		h.a.Fail(w, "A workspace called "+name+" already exists.")
		return
	}
	args := []string{"space", "create", folder}
	if name != "" {
		args = append(args, "-n", name)
	}
	if distro != "" {
		if !app.DistroRE.MatchString(distro) {
			h.a.Fail(w, "Image: something like fedora, arch or ubuntu:24.04.")
			return
		}
		args = append(args, "-d", distro)
	}
	if hubName != "" {
		if !app.Valid(hubName) {
			h.a.Fail(w, "Hub: pick one from the list.")
			return
		}
		args = append(args, "--hub", hubName)
	}
	var picked []string
	for _, t := range r.PostForm["tools"] {
		if !app.ToolRE.MatchString(t) {
			h.a.Fail(w, "Tools: unknown tool "+t+".")
			return
		}
		picked = append(picked, t)
	}
	if len(picked) > 0 {
		args = append(args, "-t", strings.Join(picked, ","))
	}
	if v := f("packages"); v != "" {
		if !app.PackageRE.MatchString(v) {
			h.a.Fail(w, "Packages: names separated by spaces.")
			return
		}
		args = append(args, "-p", v)
	}
	label := "create workspace " + filepath.Base(folder)
	k := key(name)
	if name == "" {
		k = key(filepath.Base(folder))
	}
	j, msg, bad := h.a.Start(label, k, args...)
	if bad {
		h.a.Fail(w, msg)
		return
	}
	h.rows(w)
	h.a.Started(w, j, msg, false)
}
