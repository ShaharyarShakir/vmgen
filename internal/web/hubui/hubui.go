// Package hubui is the Hub area of the web UI.
package hubui

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/hub"
	"vmgen/internal/registry"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Hub area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Hubs & Nodes", Path: "/hub", Icon: "cpu", Group: "Compute", Order: 30}}
}

// HubCard holds details for a single hub VM and its child machines.
type HubCard struct {
	Name        string
	State       string
	Busy        bool
	Image       string
	CPUs        string
	RAM         string
	Port        string
	DataDisk    string
	HostMounted bool
	Machines    []hub.Machine
}

// HubsOverview holds overall hub metrics and list.
type HubsOverview struct {
	TotalHubs     int
	RunningHubs   int
	TotalMachines int
	Hubs          []HubCard
	Distros       []string // for the machine form
	HubDistros    []string // for the hub form
}

func getHubsOverview(base string) HubsOverview {
	var hubs []HubCard
	totalMachines := 0
	runningHubs := 0
	names := hub.HubNames(base)
	for _, h := range names {
		m, err := registry.Load(base, h)
		if err != nil {
			continue
		}
		st := "stopped"
		if vmrun.Listening(m) {
			st = "running"
			runningHubs++
		}
		hasHost := false
		if len(hub.HostShares(registry.Shares(base, h))) > 0 {
			hasHost = true
		}
		machs, _ := hub.MachineList(base, h)
		totalMachines += len(machs)
		hubs = append(hubs, HubCard{
			Name:        h,
			State:       st,
			Image:       m.Tag,
			CPUs:        m.CPUs,
			RAM:         m.RAM,
			Port:        m.Port,
			DataDisk:    m.DataDisk,
			HostMounted: hasHost,
			Machines:    machs,
		})
	}
	return HubsOverview{
		Distros:       []string{"debian:12", "debian:13", "ubuntu:24.04", "ubuntu:26.04", "ubuntu:22.04", "fedora:43", "fedora:44", "arch"},
		HubDistros:    []string{"fedora", "arch", "ubuntu:24.04", "ubuntu:26.04", "debian:13", "debian:12"},
		TotalHubs:     len(hubs),
		RunningHubs:   runningHubs,
		TotalMachines: totalMachines,
		Hubs:          hubs,
	}
}

type handler struct{ a *app.App }

func hubKey(h string) string        { return h } // a hub is a VM: its jobs share the VM's name, so two pages cannot act on it at once
func machKey(h, name string) string { return "machine:" + h + "/" + name }

func (h *handler) data() HubsOverview {
	d := getHubsOverview(h.a.Base)
	for i := range d.Hubs {
		d.Hubs[i].Busy = h.a.Jobs.Busy(hubKey(d.Hubs[i].Name))
	}
	return d
}

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "hubui/list.html", "rows", h.data())
}

func (h *handler) done(w http.ResponseWriter, label, key string, args ...string) {
	j, msg, bad := h.a.Start(label, key, args...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /hub", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Hubs & Nodes", "/hub", "hubui/list.html", h.data())
	})
	mux.HandleFunc("GET /hub/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /hub/new", h.createHub)
	mux.HandleFunc("POST /hub/{hub}/machines/new", h.createMachine)
	mux.HandleFunc("POST /hub/{name}/{action}", h.hubAction)
	mux.HandleFunc("POST /hub/{hub}/machine/{name}/{action}", h.machineAction)
}

func (h *handler) hubAction(w http.ResponseWriter, r *http.Request) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if !app.Valid(name) || !isHub(h.a.Base, name) || (action != "start" && action != "stop") {
		http.NotFound(w, r)
		return
	}
	h.done(w, action+" hub "+name, hubKey(name), action, name)
}

func isHub(base, name string) bool {
	m, err := registry.Load(base, name)
	return err == nil && m.Hub == "1"
}

func (h *handler) machineAction(w http.ResponseWriter, r *http.Request) {
	hub, name, action := r.PathValue("hub"), r.PathValue("name"), r.PathValue("action")
	if !app.Valid(hub) || !app.Valid(name) || !isHub(h.a.Base, hub) {
		http.NotFound(w, r)
		return
	}
	var args []string
	switch action {
	case "start", "stop":
		args = []string{"machine", action, name, "--hub", hub}
	case "rm":
		args = []string{"machine", "rm", name, "--hub", hub, "-y"}
	default:
		http.NotFound(w, r)
		return
	}
	label := map[string]string{"start": "start machine", "stop": "stop machine", "rm": "delete machine"}[action] + " " + name
	h.done(w, label, machKey(hub, name), args...)
}

func (h *handler) createHub(w http.ResponseWriter, r *http.Request) {
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	name, distro, ram, cpus, size, data := f("name"), f("distro"), f("ram"), f("cpus"), f("size"), f("data")
	switch {
	case !app.Valid(name):
		h.a.Fail(w, "Name: letters, digits and hyphens.")
		return
	case registry.Exists(h.a.Base, name):
		h.a.Fail(w, "A machine called "+name+" already exists.")
		return
	case distro == "" || !app.DistroRE.MatchString(distro):
		h.a.Fail(w, "Image: fedora, arch, ubuntu:24.04 or debian:12.")
		return
	case ram != "" && !app.RAMRE.MatchString(ram):
		h.a.Fail(w, "Memory: a number with M or G, for example 8G.")
		return
	case cpus != "" && !app.CPURE.MatchString(cpus):
		h.a.Fail(w, "CPUs: a whole number.")
		return
	case size != "" && !app.SizeRE.MatchString(size):
		h.a.Fail(w, "Disk: a number with G, for example 20G.")
		return
	case data != "" && !app.SizeRE.MatchString(data):
		h.a.Fail(w, "Machine storage: a number with G, for example 60G.")
		return
	}
	args := []string{"hub", "create", name, "-d", distro}
	for _, kv := range [][2]string{{"-r", ram}, {"-c", cpus}, {"-s", size}, {"--data", data}} {
		if kv[1] != "" {
			args = append(args, kv[0], kv[1])
		}
	}
	if dir := strings.TrimSpace(f("projects")); dir != "" {
		if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\x00\n\r") {
			h.a.Fail(w, "Project folder: a full path such as /home/you/code.")
			return
		}
		args = append(args, "--projects", dir)
	}
	h.done(w, "create hub "+name, name, args...)
}

func (h *handler) createMachine(w http.ResponseWriter, r *http.Request) {
	hub := r.PathValue("hub")
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	if hub == "_" { // the shared "new machine" dialog picks the hub from a list
		hub = f("hub")
	}
	if !app.Valid(hub) || !isHub(h.a.Base, hub) {
		h.a.Fail(w, "Pick a hub for the new machine.")
		return
	}
	name, distro := f("name"), f("distro")
	switch {
	case !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`).MatchString(name):
		h.a.Fail(w, "Name: lowercase letters, digits and hyphens (up to 31).")
		return
	case distro == "" || !app.DistroRE.MatchString(distro):
		h.a.Fail(w, "Image: something like debian:12, ubuntu:24.04, fedora:43 or arch.")
		return
	}
	m, _ := registry.Load(h.a.Base, hub)
	if m == nil || !vmrun.Listening(m) {
		h.a.Fail(w, "Start the hub "+hub+" first; machines are built inside it.")
		return
	}
	args := []string{"machine", "create", name, "--hub", hub, "-d", distro}
	if u := f("packages"); u != "" {
		if !app.PackageRE.MatchString(u) {
			h.a.Fail(w, "Packages: names separated by spaces.")
			return
		}
		args = append(args, "-e", strings.TrimSpace(u))
	}
	h.done(w, "create machine "+name, machKey(hub, name), args...)
}
