package machines

import (
	"fmt"
	"net/http"
	"strings"

	"vmgen/internal/ide"
	"vmgen/internal/jobs"
	"vmgen/internal/registry"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
)

var tagRE = app.TagRE

// action maps a button to the vmgen command it runs. -y is added where the command would otherwise ask on a terminal.
type action struct {
	label string
	args  func(name, tag string) []string
	needs string // "tag" when the button carries a snapshot name
}

var actions = map[string]action{
	"start":    {"start", func(n, _ string) []string { return []string{"start", n} }, ""},
	"stop":     {"stop", func(n, _ string) []string { return []string{"stop", n} }, ""},
	"kill":     {"force stop", func(n, _ string) []string { return []string{"stop", "-f", n} }, ""},
	"rm":       {"delete", func(n, _ string) []string { return []string{"rm", "-y", n} }, ""},
	"snapshot": {"snapshot", func(n, t string) []string { return []string{"snapshot", "-y", n, t} }, "tag"},
	"restore":  {"restore", func(n, t string) []string { return []string{"restore", "-y", n, t} }, "tag"},
	"snaprm":   {"delete snapshot", func(n, t string) []string { return []string{"snapshot-rm", "-y", n, t} }, "tag"},
}

// act starts the job for a button and answers with what the page needs to refresh itself.
func (h *handler) act(w http.ResponseWriter, r *http.Request) {
	name, key := r.PathValue("name"), r.PathValue("action")
	act, ok := actions[key]
	if !ok || !app.NameRE.MatchString(name) || !registry.Exists(h.a.Base, name) {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	tag := r.PostForm.Get("tag")
	if act.needs == "tag" && !tagRE.MatchString(tag) {
		h.refresh(w, r, name, "snapshot name: letters, digits, . _ - (up to 60)", true)
		return
	}
	if h.a.Jobs.Busy(name) {
		h.refresh(w, r, name, name+" is busy with another action", true)
		return
	}
	label := act.label + " " + name
	if tag != "" {
		label += " (" + tag + ")"
	}
	j := h.a.Jobs.Start(label, name, act.args(name, tag)...)
	h.refresh(w, r, name, fmt.Sprintf("%s: started", label), false, j)
}

// create starts `vmgen create` with the values from the form. Everything is checked first, so a bad value is explained in the
// dialog instead of failing minutes later in a job.
func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	name, distro, ram, cpus, disk := f("name"), f("distro"), f("ram"), f("cpus"), f("disk")
	switch {
	case !app.Valid(name):
		h.a.Fail(w, "Name: letters, digits and hyphens, starting with a letter or digit.")
		return
	case registry.Exists(h.a.Base, name):
		h.a.Fail(w, "A machine called "+name+" already exists.")
		return
	case !app.DistroRE.MatchString(distro):
		h.a.Fail(w, "Image: something like ubuntu:24.04, debian:12, fedora or arch.")
		return
	case ram != "" && !app.RAMRE.MatchString(ram):
		h.a.Fail(w, "Memory: a number with M or G, for example 4G.")
		return
	case cpus != "" && !app.CPURE.MatchString(cpus):
		h.a.Fail(w, "CPUs: a whole number.")
		return
	case disk != "" && !app.SizeRE.MatchString(disk):
		h.a.Fail(w, "Disk: a number with G, for example 20G.")
		return
	}
	args := []string{"create", "-n", name, "-d", distro}
	if ram != "" {
		args = append(args, "-r", ram)
	}
	if cpus != "" {
		args = append(args, "-c", cpus)
	}
	if disk != "" {
		args = append(args, "-s", disk)
	}
	if v := f("data"); v != "" {
		if !app.SizeRE.MatchString(v) {
			h.a.Fail(w, "Data disk: a number with G, for example 50G.")
			return
		}
		args = append(args, "--data-disk", v)
	}
	if v := f("idle"); v != "" {
		if !app.MinutesRE.MatchString(v) {
			h.a.Fail(w, "Idle stop: minutes, a whole number (empty = never).")
			return
		}
		args = append(args, "--idle", v)
	}
	for _, fw := range strings.FieldsFunc(f("forwards"), func(r rune) bool { return r == ',' || r == ' ' }) {
		if !app.ForwardRE.MatchString(fw) {
			h.a.Fail(w, "Port forwards: HOST:GUEST pairs such as 8080:80, separated by spaces or commas.")
			return
		}
		args = append(args, "-f", fw)
	}
	if v := f("packages"); v != "" {
		if !app.PackageRE.MatchString(v) {
			h.a.Fail(w, "Packages: names separated by spaces.")
			return
		}
		args = append(args, "-e", v)
	}
	if v := f("tools"); v != "" {
		args = append(args, "-t", v)
	}
	args = append(args, "-y")
	j := h.a.Jobs.Start("create "+name, name, args...)
	h.refresh(w, r, name, "create "+name+": started", false, j)
}

func (h *handler) ideLaunch(w http.ResponseWriter, r *http.Request) {
	name, editor := r.PathValue("name"), r.PathValue("editor")
	if !app.NameRE.MatchString(name) || !registry.Exists(h.a.Base, name) {
		http.NotFound(w, r)
		return
	}
	m, err := registry.Load(h.a.Base, name)
	if err != nil || m.VMUser == "" {
		h.refresh(w, r, name, "machine does not have SSH/cloud-init configured", true)
		return
	}
	if !vmrun.Listening(m) {
		h.refresh(w, r, name, name+" is stopped. Start it first.", true)
		return
	}

	targetPath := "/home/" + m.VMUser
	if sub := r.URL.Query().Get("path"); sub != "" {
		targetPath = sub
	} else if sub := r.FormValue("path"); sub != "" {
		targetPath = sub
	}
	switch editor {
	case "zed":
		uri := ide.ZedVMURI(name, m.VMUser, m.Port, targetPath)
		if err := ide.LaunchZed(uri); err != nil {
			h.refresh(w, r, name, fmt.Sprintf("failed to launch Zed: %v", err), true)
			return
		}
		h.refresh(w, r, name, "opened "+name+" ("+targetPath+") in Zed", false)
	case "vscode", "code":
		if err := ide.LaunchCode(fmt.Sprintf("ssh-remote+%s", name), targetPath); err != nil {
			h.refresh(w, r, name, fmt.Sprintf("failed to launch VS Code: %v", err), true)
			return
		}
		h.refresh(w, r, name, "opened "+name+" ("+targetPath+") in VS Code", false)
	default:
		http.NotFound(w, r)
	}
}

// refresh answers an action: the list rows (from the list page), or the panel (from a machine page), plus a toast.
func (h *handler) refresh(w http.ResponseWriter, r *http.Request, name, msg string, bad bool, job ...jobs.Job) {
	var j jobs.Job
	if len(job) > 0 {
		j = job[0]
	}
	if r.Header.Get("HX-Target") == "panel" {
		d, ok := h.detailData(name)
		if ok {
			if key := r.PathValue("action"); key == "rm" && !bad {
				w.Header().Set("HX-Redirect", "/machines")
				return
			}
			h.a.View.Fragment(w, "machines/detail.html", "panel", d)
			h.a.Started(w, j, msg, bad)
			return
		}
		w.Header().Set("HX-Redirect", "/machines")
		return
	}
	h.a.View.Fragment(w, "machines/list.html", "rows", h.data(r))
	h.a.Started(w, j, msg, bad)
}
