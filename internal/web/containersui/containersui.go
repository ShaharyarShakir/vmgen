// Package containersui is the Containers and Distroboxes area of the web UI.
package containersui

import (
	"net/http"
	"strings"

	"vmgen/internal/box"
	"vmgen/internal/hub"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Containers area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Containers & Boxes", Path: "/containers", Icon: "docker", Group: "Compute", Order: 40}}
}

// ContainerData holds all container classifications and metrics.
type ContainerData struct {
	TotalBoxes   int
	RunningBoxes int
	TotalHost    int
	RunningHost  int
	TotalHub     int
	RunningHub   int
	TotalAll     int
	Boxes        []box.ContainerRow
	Containers   []box.ContainerRow
	HubMachines  []hub.Machine
	EngineErr    string // set when there is no podman/docker, so the page can say why it is empty
	BoxImages    []string
	Hubs         []string
}

func getContainerData(base string) ContainerData {
	engineErr := ""
	if _, err := box.Engine(); err != nil {
		engineErr = err.Error()
	}
	boxes, _ := box.ListRows("distrobox")
	runningBoxes := 0
	for _, b := range boxes {
		if b.State == "running" {
			runningBoxes++
		}
	}

	conts, _ := box.ListRows("container")
	runningHost := 0
	for _, c := range conts {
		if c.State == "running" {
			runningHost++
		}
	}

	hubMachines, _ := hub.MachineList(base, "")
	runningHub := 0
	for _, m := range hubMachines {
		if m.State == "running" {
			runningHub++
		}
	}

	return ContainerData{
		TotalBoxes:   len(boxes),
		RunningBoxes: runningBoxes,
		TotalHost:    len(conts),
		RunningHost:  runningHost,
		TotalHub:     len(hubMachines),
		RunningHub:   runningHub,
		TotalAll:     len(boxes) + len(conts) + len(hubMachines),
		Boxes:        boxes,
		Containers:   conts,
		HubMachines:  hubMachines,
		EngineErr:    engineErr,
		BoxImages:    []string{"ubuntu:24.04", "ubuntu:22.04", "debian:12", "fedora:latest", "archlinux:latest"},
		Hubs:         hub.HubNames(base),
	}
}

type handler struct{ a *app.App }

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "containersui/list.html", "rows", getContainerData(h.a.Base))
}

func (h *handler) done(w http.ResponseWriter, label, key string, args ...string) {
	j, msg, bad := h.a.Start(label, key, args...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /containers", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Containers & Boxes", "/containers", "containersui/list.html", getContainerData(a.Base))
	})
	mux.HandleFunc("GET /containers/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /containers/box/new", h.newBox)
	mux.HandleFunc("POST /containers/host/new", h.newContainer)
	mux.HandleFunc("POST /containers/box/{name}/{action}", h.boxAction)
	mux.HandleFunc("POST /containers/host/{name}/{action}", h.hostAction)
	mux.HandleFunc("POST /containers/hub/{hub}/{name}/{action}", h.hubAction)
}

var verbs = map[string]string{"start": "start", "stop": "stop", "rm": "delete"}

// act runs `vmgen KIND ACTION NAME` for a box or container (rm gets -y: a browser button has no terminal to confirm on).
func (h *handler) act(w http.ResponseWriter, r *http.Request, kind, prefix string) {
	name, action := r.PathValue("name"), r.PathValue("action")
	verb, ok := verbs[action]
	if !ok || box.ValidateName(name) != nil {
		http.NotFound(w, r)
		return
	}
	args := []string{kind, action, name}
	if action == "rm" {
		args = []string{kind, "rm", "-y", name}
	}
	h.done(w, verb+" "+kind+" "+name, prefix+name, args...)
}

func (h *handler) boxAction(w http.ResponseWriter, r *http.Request) { h.act(w, r, "box", "box:") }
func (h *handler) hostAction(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, "container", "ctr:")
}

func (h *handler) hubAction(w http.ResponseWriter, r *http.Request) {
	hb, name, action := r.PathValue("hub"), r.PathValue("name"), r.PathValue("action")
	verb, ok := verbs[action]
	if !ok || !app.Valid(hb) || !app.Valid(name) {
		http.NotFound(w, r)
		return
	}
	args := []string{"machine", action, name, "--hub", hb}
	if action == "rm" {
		args = append(args, "-y")
	}
	h.done(w, verb+" machine "+name, "machine:"+hb+"/"+name, args...)
}

func (h *handler) newBox(w http.ResponseWriter, r *http.Request) {
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	name, image := f("name"), f("image")
	if err := box.ValidateName(name); err != nil {
		h.a.Fail(w, "Name: letters, digits, - _ . (up to 63).")
		return
	}
	if image == "" || !app.ImageRE.MatchString(image) {
		h.a.Fail(w, "Image: something like ubuntu:24.04 or fedora:latest.")
		return
	}
	args := []string{"box", "create", name, "-i", image}
	if p := f("packages"); p != "" {
		if !app.PackageRE.MatchString(p) {
			h.a.Fail(w, "Packages: names separated by spaces.")
			return
		}
		args = append(args, "--pkg", p)
	}
	if f("init") != "" {
		args = append(args, "--init")
	}
	if f("isolated") != "" {
		args = append(args, "--isolated")
	}
	h.done(w, "create box "+name, "box:"+name, args...)
}

func (h *handler) newContainer(w http.ResponseWriter, r *http.Request) {
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	name, image := f("name"), f("image")
	if err := box.ValidateName(name); err != nil {
		h.a.Fail(w, "Name: letters, digits, - _ . (up to 63).")
		return
	}
	if image == "" || !app.ImageRE.MatchString(image) {
		h.a.Fail(w, "Image: something like nginx, postgres:16 or docker.io/library/redis.")
		return
	}
	args := []string{"container", "run", name, image}
	for _, p := range strings.FieldsFunc(f("ports"), func(r rune) bool { return r == ',' || r == ' ' }) {
		if !app.ForwardRE.MatchString(p) {
			h.a.Fail(w, "Ports: HOST:CONTAINER pairs such as 8080:80, separated by spaces or commas.")
			return
		}
		args = append(args, "-p", p)
	}
	if f("restart") != "" {
		args = append(args, "--restart")
	}
	h.done(w, "run container "+name, "ctr:"+name, args...)
}
