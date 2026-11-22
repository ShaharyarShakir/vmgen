// Package overview is the landing page: counts, running machines and recent jobs at a glance.
package overview

import (
	"net/http"

	"vmgen/internal/jobs"
	"vmgen/internal/web/app"
	"vmgen/internal/web/machines"
	"vmgen/internal/web/spacesui"
	"vmgen/internal/web/view"
)

// Module is the Overview area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Overview", Path: "/", Icon: "overview", Order: 5}}
}

type data struct {
	TotalVMs, RunningVMs, StoppedVMs int
	TotalSpaces, RunningSpaces       int
	JobsRunning                      int
	RunningSpacesList                []spacesui.SpaceRow
	UpVMs                            []machines.Row
	Jobs                             []jobs.Job
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { page(w, a) })
	mux.HandleFunc("GET /overview/body", func(w http.ResponseWriter, r *http.Request) {
		a.View.Fragment(w, "overview/overview.html", "body", build(a))
	})
}

func build(a *app.App) data {
	spData := spacesui.GetSpacesData(a.Base)
	d := data{
		TotalSpaces:   spData.Total,
		RunningSpaces: spData.Running,
		JobsRunning:   a.Jobs.Running(),
	}

	for _, s := range spData.Rows {
		if s.Status == "running" {
			d.RunningSpacesList = append(d.RunningSpacesList, s)
		}
	}

	allVMs := machines.Rows(a, "")
	d.TotalVMs = len(allVMs)
	for _, r := range allVMs {
		if r.State == "running" {
			d.RunningVMs++
			d.UpVMs = append(d.UpVMs, r)
		} else {
			d.StoppedVMs++
		}
	}

	d.Jobs = a.Jobs.List()
	if len(d.Jobs) > 8 {
		d.Jobs = d.Jobs[:8]
	}
	return d
}

func page(w http.ResponseWriter, a *app.App) {
	a.View.Page(w, "Overview", "/", "overview/overview.html", build(a))
}
