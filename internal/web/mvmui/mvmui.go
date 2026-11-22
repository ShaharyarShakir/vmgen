// Package mvmui is the MicroVMs area of the web UI: small, fast Firecracker machines made by vmgen mvm.
package mvmui

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"vmgen/internal/mvm"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the MicroVMs area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "MicroVMs", Path: "/mvm", Icon: "cpu", Group: "Compute", Order: 35}}
}

// Row is one microVM on the page.
type Row struct {
	Name, State, Image, IP, RAM, Size string
	CPUs                              int
	Busy                              bool
}

// Data is the page.
type Data struct {
	Rows      []Row
	Running   int
	NetworkUp bool
	Images    []string
}

type handler struct{ a *app.App }

func key(n string) string { return "mvm:" + n }

func (h *handler) data() Data {
	d := Data{NetworkUp: mvm.IsBridgeUp(), Images: []string{"alpine", "ubuntu:24.04", "debian:12"}}
	for _, n := range mvm.Names() {
		m, err := mvm.Load(n)
		if err != nil {
			continue
		}
		if m.State == "running" {
			d.Running++
		}
		d.Rows = append(d.Rows, Row{Name: n, State: m.State, Image: m.Image, IP: m.IPv4, RAM: m.RAM, Size: m.Size, CPUs: m.VCPUs, Busy: h.a.Jobs.Busy(key(n))})
	}
	return d
}

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "mvmui/list.html", "rows", h.data())
}

func (h *handler) done(w http.ResponseWriter, label, k string, args ...string) {
	j, msg, bad := h.a.Start(label, k, args...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

// Mount registers the routes.
func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /mvm", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "MicroVMs", "/mvm", "mvmui/list.html", h.data())
	})
	mux.HandleFunc("GET /mvm/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /mvm/new", h.create)
	mux.HandleFunc("GET /mvm/{name}/log", h.log)
	mux.HandleFunc("POST /mvm/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		name, action := r.PathValue("name"), r.PathValue("action")
		if !app.Valid(name) || !mvm.Exists(name) {
			http.NotFound(w, r)
			return
		}
		switch action {
		case "start", "stop":
			h.done(w, action+" microVM "+name, key(name), "mvm", action, name)
		case "rm":
			h.done(w, "delete microVM "+name, key(name), "mvm", "rm", "-y", name)
		default:
			http.NotFound(w, r)
		}
	})
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	name, img, cpus, ram, size := f("name"), f("image"), f("cpus"), f("ram"), f("size")
	switch {
	case mvm.ValidateName(name) != nil || !app.Valid(name):
		h.a.Fail(w, "Name: letters, digits and hyphens (up to 31).")
		return
	case mvm.Exists(name):
		h.a.Fail(w, "A microVM called "+name+" already exists.")
		return
	case img != "" && !app.DistroRE.MatchString(img):
		h.a.Fail(w, "Image: something like alpine or ubuntu:24.04.")
		return
	case cpus != "" && !app.CPURE.MatchString(cpus):
		h.a.Fail(w, "CPUs: a number from 1 to 99.")
		return
	case ram != "" && !app.SizeRE.MatchString(ram):
		h.a.Fail(w, "Memory: something like 512M or 1G.")
		return
	case size != "" && !app.SizeRE.MatchString(size):
		h.a.Fail(w, "Disk: something like 2G.")
		return
	}
	args := []string{"mvm", "create", name, "--start"}
	for _, kv := range [][2]string{{"-i", img}, {"-c", cpus}, {"-r", ram}, {"-s", size}} {
		if kv[1] != "" {
			args = append(args, kv[0], kv[1])
		}
	}
	h.done(w, "create microVM "+name, key(name), args...)
}

// log shows the end of the machine's console output.
func (h *handler) log(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !app.Valid(name) || !mvm.Exists(name) {
		http.NotFound(w, r)
		return
	}
	b, _ := os.ReadFile(filepath.Join(mvm.VMDir(name), "console.log"))
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	h.a.View.Fragment(w, "mvmui/list.html", "log", map[string]any{"Name": name, "Text": strings.Join(lines, "\n")})
}
