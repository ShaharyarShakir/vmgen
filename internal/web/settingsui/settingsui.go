// Package settingsui is the Settings area: the values `vmgen config` manages, editable here.
package settingsui

import (
	"net/http"

	"vmgen/internal/settings"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Settings area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Settings", Path: "/settings", Icon: "settings", Group: "System", Order: 80}}
}

type field struct {
	settings.Def
	Value string
}

func fields() []field {
	var out []field
	for _, d := range settings.Defs {
		v, _ := settings.Get(d.Key)
		out = append(out, field{d, v})
	}
	return out
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Settings", "/settings", "settings/settings.html", fields())
	})
	mux.HandleFunc("POST /settings", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		for _, d := range settings.Defs {
			if !r.PostForm.Has(d.Key) {
				continue
			}
			if err := settings.Set(d.Key, r.PostForm.Get(d.Key)); err != nil {
				a.Notify(w, d.Key+": "+err.Error(), true)
				return
			}
		}
		a.Notify(w, "Settings saved.", false)
	})
}
