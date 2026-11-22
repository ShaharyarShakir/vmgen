// Package cacheui is the Storage page: what vmgen has downloaded, and a button to free what nothing needs.
package cacheui

import (
	"fmt"
	"net/http"

	"vmgen/internal/cache"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Storage area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Storage", Path: "/storage", Icon: "server", Group: "System", Order: 75}}
}

// Group is one kind of cached thing.
type Group struct {
	Kind, Title, Note string
	Items             []Line
	Total, Free       string
	CanFree           bool
}

// Line is one cached item.
type Line struct {
	cache.Item
	SizeStr string
}

// Data is the page.
type Data struct {
	Groups      []Group
	Total, Free string
}

var meta = map[string][2]string{
	cache.Images:   {"Images", "Installer and cloud images. Downloaded again when a new VM needs one."},
	cache.Tools:    {"Toolchains", "Node, Go, Rust and friends, shared by every VM and workspace."},
	cache.Packages: {"Package caches", "Downloaded packages and build caches."},
	cache.Kernels:  {"MicroVM kernels", "Kernels for vmgen mvm."},
	cache.Staging:  {"Unfinished downloads", "Leftovers of installers that did not finish downloading."},
}

func human(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(u), 0
	for x := n / u; x >= u; x /= u {
		d *= u
		e++
	}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(d), []string{"KB", "MB", "GB", "TB"}[e])
}

func data(base string) Data {
	items := cache.Scan(base, cache.QemuBacking)
	var d Data
	var free int64
	for _, k := range cache.All {
		g := Group{Kind: k, Title: meta[k][0], Note: meta[k][1]}
		var t, f int64
		for _, it := range items {
			if it.Category != k {
				continue
			}
			g.Items = append(g.Items, Line{it, human(it.Size)})
			t += it.Size
			if it.Removable() {
				f += it.Size
			}
		}
		if len(g.Items) == 0 {
			continue
		}
		g.Total, g.Free, g.CanFree = human(t), human(f), f > 0
		free += f
		d.Groups = append(d.Groups, g)
	}
	d.Total, d.Free = human(cache.Total(items)), human(free)
	return d
}

// Mount registers the routes.
func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /storage", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Storage", "/storage", "cacheui/list.html", data(a.Base))
	})
	mux.HandleFunc("POST /storage/prune/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if !cache.Valid(kind) {
			http.NotFound(w, r)
			return
		}
		removed, _, err := cache.PruneFresh(a.Base, cache.QemuBacking, []string{kind})
		a.View.Fragment(w, "cacheui/list.html", "groups", data(a.Base))
		if err != nil {
			a.Notify(w, "Could not remove everything: "+err.Error(), true)
			return
		}
		a.Notify(w, fmt.Sprintf("Removed %d items, freed %s", len(removed), human(cache.Total(removed))), false)
	})
}
