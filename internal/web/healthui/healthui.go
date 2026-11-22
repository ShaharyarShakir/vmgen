// Package healthui is the Health page: it runs `vmgen doctor` as a background job and links to its report.
package healthui

import (
	"net/http"

	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Health area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Health", Path: "/health", Icon: "check", Group: "System", Order: 70}}
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Health", "/health", "healthui/health.html", nil)
	})
	mux.HandleFunc("POST /health/run", func(w http.ResponseWriter, r *http.Request) {
		var args []string
		label := "Health check"
		switch r.PostFormValue("mode") {
		case "host":
			args, label = []string{"doctor", "--host"}, "Host check"
		case "fix":
			args, label = []string{"doctor", "--fix"}, "Health check and repair"
		default:
			args = []string{"doctor"}
		}
		j, msg, bad := a.Start(label, "doctor", args...)
		if !bad {
			w.Header().Set("HX-Redirect", "/jobs/"+j.ID)
			return
		}
		a.Fail(w, msg)
	})
}
