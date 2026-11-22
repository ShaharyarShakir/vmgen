// Package jobsui is the Jobs area: what is running or ran in the background, with its output.
package jobsui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"

	"vmgen/internal/jobs"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Jobs area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Jobs", Path: "/jobs", Icon: "jobs", Group: "Operations", Order: 70}}
}

var idRE = regexp.MustCompile(`^[0-9a-f]{8}$`)

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /jobs", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Jobs", "/jobs", "jobs/list.html", a.Jobs.List())
	})
	mux.HandleFunc("GET /jobs/rows", func(w http.ResponseWriter, r *http.Request) {
		a.View.Fragment(w, "jobs/list.html", "rows", a.Jobs.List())
	})
	mux.HandleFunc("GET /jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		j, ok := get(a, r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		a.View.Page(w, j.Label, "/jobs", "jobs/detail.html", j)
	})
	mux.HandleFunc("GET /jobs/{id}/log", func(w http.ResponseWriter, r *http.Request) {
		j, ok := get(a, r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		a.View.Fragment(w, "jobs/detail.html", "log", j)
	})
	mux.HandleFunc("GET /jobs/{id}/head", func(w http.ResponseWriter, r *http.Request) {
		j, ok := get(a, r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		a.View.Fragment(w, "jobs/detail.html", "head", j)
	})
	mux.HandleFunc("POST /jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		j, ok := get(a, r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if !a.Jobs.Cancel(j.ID) {
			a.Notify(w, "That job is not running any more.", true)
			return
		}
		j, _ = a.Jobs.Get(j.ID)
		a.View.Fragment(w, "jobs/detail.html", "head", j)
		a.Notify(w, "Stopping "+j.Label+"…", false)
	})
	mux.HandleFunc("POST /jobs/clear", func(w http.ResponseWriter, r *http.Request) {
		n := a.Jobs.ClearFinished()
		a.View.Fragment(w, "jobs/list.html", "rows", a.Jobs.List())
		a.Notify(w, fmt.Sprintf("Cleared %d finished job(s).", n), false)
	})
	// the little counter in the top bar
	mux.HandleFunc("GET /jobs/badge", func(w http.ResponseWriter, r *http.Request) {
		a.View.Partial(w, "jobbadge", a.Jobs.Running())
	})
	// the same list as JSON (scripts and status bars can poll it)
	mux.HandleFunc("GET /jobs.json", func(w http.ResponseWriter, r *http.Request) {
		type item struct {
			ID     string `json:"id"`
			Label  string `json:"label"`
			Status string `json:"status"`
		}
		out := []item{}
		for _, j := range a.Jobs.List() {
			out = append(out, item{j.ID, j.Label, j.Status})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
}

func get(a *app.App, r *http.Request) (jobs.Job, bool) {
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		return jobs.Job{}, false
	}
	return a.Jobs.Get(id)
}
