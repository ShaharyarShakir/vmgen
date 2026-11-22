// Package palette serves the Ctrl+K command palette its list of things to jump to (machines, workspaces, hubs).
package palette

import (
	"encoding/json"
	"net/http"

	"vmgen/internal/hub"
	"vmgen/internal/web/app"
	"vmgen/internal/web/machines"
	"vmgen/internal/web/spacesui"
	"vmgen/internal/web/view"
)

// Module is the palette's data source; it has no page of its own.
type Module struct{}

func (Module) Nav() []view.NavItem { return nil }

type item struct {
	Title string `json:"t"`
	Kind  string `json:"k"`
	Href  string `json:"h"`
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /palette", func(w http.ResponseWriter, r *http.Request) {
		out := []item{}
		for _, m := range machines.Rows(a, "") {
			out = append(out, item{m.Name, "machine", "/machines/" + m.Name})
		}
		for _, s := range spacesui.GetSpacesData(a.Base).Rows {
			out = append(out, item{s.Name, "workspace", "/spaces/" + s.Name})
		}
		for _, h := range hub.HubNames(a.Base) {
			out = append(out, item{h, "hub", "/hub"})
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(out)
	})
}
