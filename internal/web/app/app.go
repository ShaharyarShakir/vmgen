// Package app is the little the web modules share: where the VMs live, the background-job manager, the renderer, and the Module
// interface every page area implements. It exists so modules depend on this, never on each other or on the server.
package app

import (
	"html/template"
	"net/http"
	"net/url"
	"regexp"

	"vmgen/internal/jobs"
	"vmgen/internal/web/view"
)

// App is the shared context handed to every module.
type App struct {
	Base string // the VM home (VMGEN_HOME)
	Port int    // the port this server listens on
	Jobs *jobs.Manager
	View *view.Renderer
}

// Module is one area of the UI (machines, jobs, settings...). To add a page area, write a module and list it in web.modules.
type Module interface {
	Nav() []view.NavItem
	Mount(mux *http.ServeMux, a *App)
}

// NameRE is what a VM name may look like in a URL.
var NameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)

// Toast is the small message shown after an action (swapped into #toast by htmx).
type Toast struct {
	Msg  string
	Bad  bool
	Href string // where "View output" goes (a job page), if anything
}

// Notify writes the toast fragment.
func (a *App) Notify(w http.ResponseWriter, msg string, bad bool) {
	a.View.Partial(w, "toast", Toast{Msg: msg, Bad: bad})
}

// Esc escapes a string for use in a URL path segment.
func Esc(s string) string { return url.PathEscape(s) }

// HTML marks trusted markup.
func HTML(s string) template.HTML { return template.HTML(s) }
