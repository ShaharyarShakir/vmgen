// Package backups is the "Snapshots & Backups" area: the disk snapshots of every VM, and the backups of workspaces.
package backups

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/snap"
	"vmgen/internal/space"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Backups area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Snapshots & Backups", Path: "/backups", Icon: "camera", Group: "Operations", Order: 60}}
}

// Snapshot is one VM disk snapshot.
type Snapshot struct{ VM, Tag, Date string }

// Backup is one saved workspace.
type Backup struct {
	Name  string // the folder name, as `vmgen space restore` takes it
	Space string
	When  string
	Size  string
	Exist bool // a workspace of that name exists now (restoring needs it removed first)
}

// Data is what the page shows.
type Data struct {
	Snapshots []Snapshot
	VMs       []string
	Backups   []Backup
	Spaces    []string
}

type handler struct{ a *app.App }

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /backups", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Snapshots & Backups", "/backups", "backups/list.html", h.build())
	})
	mux.HandleFunc("GET /backups/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /backups/snapshots/{vm}/{action}", h.snapshot)
	mux.HandleFunc("POST /backups/spaces/{name}/backup", h.backup)
	mux.HandleFunc("POST /backups/spaces/{name}/restore", h.restore)
	mux.HandleFunc("POST /backups/spaces/{name}/delete", h.remove)
}

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "backups/list.html", "rows", h.build())
}

func (h *handler) done(w http.ResponseWriter, label, key string, args ...string) {
	j, msg, bad := h.a.Start(label, key, args...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

func (h *handler) build() Data {
	base := h.a.Base
	d := Data{Spaces: space.Names(base)}
	for _, vm := range registry.Names(base) {
		d.VMs = append(d.VMs, vm)
		for _, s := range snap.List(runner.Real{}, base, vm) {
			d.Snapshots = append(d.Snapshots, Snapshot{vm, s.Tag, s.Date})
		}
	}
	ents, _ := os.ReadDir(filepath.Join(base, ".backups"))
	for _, e := range ents {
		dir := filepath.Join(base, ".backups", e.Name())
		if !e.IsDir() || !app.BackupRE.MatchString(e.Name()) || !exists(filepath.Join(dir, "space.env")) {
			continue
		}
		n := e.Name()
		sp, stamp := n[:len(n)-16], n[len(n)-15:]
		when := stamp
		if t, err := time.ParseInLocation("20060102-150405", stamp, time.Local); err == nil {
			when = t.Format("2006-01-02 15:04")
		}
		d.Backups = append(d.Backups, Backup{Name: n, Space: sp, When: when, Size: size(dir), Exist: space.Exists(base, sp)})
	}
	sort.Slice(d.Backups, func(i, j int) bool { return d.Backups[i].Name > d.Backups[j].Name }) // newest first
	return d
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func size(dir string) string {
	var n int64
	_ = filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			n += fi.Size()
		}
		return nil
	})
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB", "TB"} {
		if f < 1024 || u == "TB" {
			if u == "B" {
				return fmt.Sprintf("%d B", n)
			}
			return fmt.Sprintf("%.1f %s", f, u)
		}
		f /= 1024
	}
	return ""
}

// snapshot takes, restores or deletes a VM snapshot (a job: restoring stops the VM first).
func (h *handler) snapshot(w http.ResponseWriter, r *http.Request) {
	vm, action := r.PathValue("vm"), r.PathValue("action")
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	if vm == "_" { // the "take snapshot" form picks the machine from a list
		vm = f("vm")
	}
	if !app.Valid(vm) || !registry.Exists(h.a.Base, vm) {
		http.NotFound(w, r)
		return
	}
	tag := f("tag")
	if !app.TagRE.MatchString(tag) {
		h.a.Fail(w, "Snapshot name: letters, digits, . _ - (up to 60).")
		return
	}
	switch action {
	case "take":
		h.done(w, "snapshot "+vm+" ("+tag+")", vm, "snapshot", "-y", vm, tag)
	case "restore":
		h.done(w, "restore "+vm+" ("+tag+")", vm, "restore", "-y", vm, tag)
	case "delete":
		h.done(w, "delete snapshot "+tag+" of "+vm, vm, "snapshot-rm", "-y", vm, tag)
	default:
		http.NotFound(w, r)
	}
}

func (h *handler) backup(w http.ResponseWriter, r *http.Request) {
	n := r.PathValue("name")
	if !app.Valid(n) || !space.Exists(h.a.Base, n) {
		http.NotFound(w, r)
		return
	}
	h.done(w, "back up workspace "+n, "space:"+n, "space", "backup", n)
}

func (h *handler) restore(w http.ResponseWriter, r *http.Request) {
	n := r.PathValue("name")
	if !app.BackupRE.MatchString(n) || !exists(filepath.Join(h.a.Base, ".backups", n, "space.env")) {
		http.NotFound(w, r)
		return
	}
	h.done(w, "restore workspace from "+n, "backup:"+n, "space", "restore", n)
}

func (h *handler) remove(w http.ResponseWriter, r *http.Request) {
	n := r.PathValue("name")
	if !app.BackupRE.MatchString(n) || !exists(filepath.Join(h.a.Base, ".backups", n, "space.env")) {
		http.NotFound(w, r)
		return
	}
	if h.a.Jobs.Busy("backup:" + n) {
		h.rows(w)
		h.a.Notify(w, n+" is being used by another action", true)
		return
	}
	if err := os.RemoveAll(filepath.Join(h.a.Base, ".backups", n)); err != nil {
		h.rows(w)
		h.a.Notify(w, "could not delete "+n+": "+err.Error(), true)
		return
	}
	h.rows(w)
	h.a.Notify(w, "deleted backup "+n, false)
}
