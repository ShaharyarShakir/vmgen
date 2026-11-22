// Package k8sui is the Kubernetes area of the web UI.
package k8sui

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"vmgen/internal/k8s"
	"vmgen/internal/registry"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Kubernetes area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Kubernetes", Path: "/k8s", Icon: "cube", Group: "Compute", Order: 50}}
}

// NodeItem represents an individual server or agent node.
type NodeItem struct {
	Name    string
	Running bool
	Role    string
}

// ClusterCard represents a Kubernetes cluster in the web UI.
type ClusterCard struct {
	Name    string
	Status  string
	Distro  string
	Flavor  string
	Servers int
	Agents  int
	Total   int
	UpCount int
	API     int
	APIURL  string
	Nodes   []NodeItem
	Busy    bool
}

// K8sData holds cluster aggregate metrics and list.
type K8sData struct {
	TotalClusters     int
	RunningClusters   int
	TotalNodes        int
	Clusters          []ClusterCard
	Distros           []string
	MicroShiftDistros []string
}

func getK8sData(base string) K8sData {
	var cards []ClusterCard
	runningClusters := 0
	totalNodes := 0

	for _, n := range k8s.Names(base) {
		c, err := k8s.Load(base, n)
		if err != nil {
			continue
		}

		var nodes []NodeItem
		upCount := 0

		for i := 1; i <= c.Servers; i++ {
			nodeName := fmt.Sprintf("%s-s%d", c.Name, i)
			up := false
			if m, err := registry.Load(base, nodeName); err == nil && vmrun.Listening(m) {
				up = true
				upCount++
			}
			nodes = append(nodes, NodeItem{Name: nodeName, Running: up, Role: "server"})
		}
		for i := 1; i <= c.Agents; i++ {
			nodeName := fmt.Sprintf("%s-a%d", c.Name, i)
			up := false
			if m, err := registry.Load(base, nodeName); err == nil && vmrun.Listening(m) {
				up = true
				upCount++
			}
			nodes = append(nodes, NodeItem{Name: nodeName, Running: up, Role: "agent"})
		}

		status := "stopped"
		if upCount == len(nodes) && len(nodes) > 0 {
			status = "running"
			runningClusters++
		} else if upCount > 0 {
			status = "warn"
		}

		totalNodes += len(nodes)
		cards = append(cards, ClusterCard{
			Name:    n,
			Status:  status,
			Distro:  c.Distro,
			Flavor:  c.Flavor,
			Servers: c.Servers,
			Agents:  c.Agents,
			Total:   len(nodes),
			UpCount: upCount,
			API:     c.API,
			APIURL:  fmt.Sprintf("https://127.0.0.1:%d", c.API),
			Nodes:   nodes,
		})
	}

	return K8sData{
		Distros:           []string{"ubuntu:24.04", "ubuntu:22.04", "debian:12", "debian:13"},
		MicroShiftDistros: []string{"centos:9", "rocky:9", "alma:9", "rhel:9"},
		TotalClusters:     len(cards),
		RunningClusters:   runningClusters,
		TotalNodes:        totalNodes,
		Clusters:          cards,
	}
}

type handler struct{ a *app.App }

func key(n string) string { return "k8s:" + n }

func (h *handler) data() K8sData {
	d := getK8sData(h.a.Base)
	for i := range d.Clusters {
		d.Clusters[i].Busy = h.a.Jobs.Busy(key(d.Clusters[i].Name))
	}
	return d
}

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "k8sui/list.html", "rows", h.data())
}

func (h *handler) done(w http.ResponseWriter, label, k string, args ...string) {
	j, msg, bad := h.a.Start(label, k, args...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /k8s", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Kubernetes", "/k8s", "k8sui/list.html", h.data())
	})
	mux.HandleFunc("GET /k8s/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /k8s/new", h.create)
	mux.HandleFunc("POST /k8s/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		name, action := r.PathValue("name"), r.PathValue("action")
		if !app.Valid(name) || !k8s.Exists(a.Base, name) {
			http.NotFound(w, r)
			return
		}
		switch action {
		case "start", "stop":
			h.done(w, action+" cluster "+name, key(name), "k8s", action, name)
		case "kubeconfig":
			c, err := k8s.Load(a.Base, name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			b, err := os.ReadFile(filepath.Join(c.Dir, "kubeconfig"))
			if err != nil {
				http.Error(w, "No kubeconfig yet: the cluster is still being created.", 404)
				return
			}
			w.Header().Set("Content-Type", "application/x-yaml")
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`-kubeconfig.yaml"`)
			w.Header().Set("Cache-Control", "no-store")
			w.Write(b)
		case "rm":
			h.done(w, "delete cluster "+name, key(name), "k8s", "rm", "-y", name)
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
	name, servers, agents := f("name"), f("servers"), f("agents")
	flavor := f("flavor")
	distro := f("distro")
	if flavor == "microshift" {
		distro = f("msdistro")
	}
	switch {
	case !app.Valid(name) || len(name) > 20:
		h.a.Fail(w, "Name: letters, digits and hyphens (up to 20; the nodes are named after it).")
		return
	case k8s.Exists(h.a.Base, name):
		h.a.Fail(w, "A cluster called "+name+" already exists.")
		return
	case flavor != "" && flavor != "k3s" && flavor != "talos" && flavor != "microshift":
		h.a.Fail(w, "Kind: k3s, Talos or MicroShift.")
		return
	case flavor != "microshift" && servers != "1" && servers != "3":
		h.a.Fail(w, "Servers: 1 or 3.")
		return
	case distro != "" && !app.DistroRE.MatchString(distro):
		h.a.Fail(w, "Image: something like ubuntu:24.04.")
		return
	}
	if n, e := strconv.Atoi(agents); flavor != "microshift" && agents != "" && (e != nil || n < 0 || n > 9) {
		h.a.Fail(w, "Agents: a number from 0 to 9.")
		return
	}
	args := []string{"k8s", "create", name}
	switch flavor {
	case "talos":
		args = append(args, "--talos", "--servers", servers)
		if agents != "" {
			args = append(args, "--agents", agents)
		}
	case "microshift":
		args = append(args, "--microshift")
		if distro != "" {
			args = append(args, "-d", distro)
		}
	default:
		args = append(args, "--servers", servers)
		if agents != "" {
			args = append(args, "--agents", agents)
		}
		if distro != "" {
			args = append(args, "-d", distro)
		}
	}
	for _, kv := range [][3]string{{"-c", f("cpus"), "cpu"}, {"-r", f("ram"), "ram"}, {"-s", f("disk"), "disk"}} {
		if kv[1] == "" {
			continue
		}
		ok := app.SizeRE.MatchString(kv[1])
		if kv[2] == "cpu" {
			ok = app.CPURE.MatchString(kv[1])
		}
		if !ok {
			h.a.Fail(w, "Check the "+kv[2]+" value: "+kv[1]+".")
			return
		}
		args = append(args, kv[0], kv[1])
	}
	h.done(w, "create cluster "+name, key(name), args...)
}
