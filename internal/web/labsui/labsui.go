// Package labsui is the Labs area of the web UI: ready-made practice labs. The first is the cybersecurity lab.
package labsui

import (
	"fmt"
	"net/http"
	"strings"

	"vmgen/internal/lab"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the Labs area.
type Module struct{}

func (Module) Nav() []view.NavItem {
	return []view.NavItem{{Title: "Labs", Path: "/labs", Icon: "shield", Group: "Compute", Order: 55}}
}

// Link is one address of a target.
type Link struct {
	Label, Host, FromAttacker, URL string
}

// TargetRow is a target as shown on a lab card.
type TargetRow struct {
	Title, Level, Note, Start, State string
	Links                            []Link
}

// Card is a lab as shown on the page.
type Card struct {
	Name, Kind, Status, Attacker, AttackerVM, AttackerState string
	Installer, Private                                      bool
	Network, AttackerIP, NetCmd                             string
	Targets                                                 []TargetRow
	Busy                                                    bool
}

// Form is what the New lab dialog offers.
type Form struct {
	Kinds     []lab.Kind
	Attackers []lab.Attacker
	Targets   []Opt
}

// Opt is a target option in the dialog.
type Opt struct {
	lab.Target
	Checked bool
}

// Data is the page.
type Data struct {
	Total, Running int
	Cards          []Card
	Form           Form
}

type handler struct{ a *app.App }

func key(n string) string { return "lab:" + n }

func (h *handler) data() Data {
	d := Data{}
	for _, t := range lab.Targets {
		d.Form.Targets = append(d.Form.Targets, Opt{Target: t, Checked: t.ID == "juice-shop" || t.ID == "dvwa"})
	}
	d.Form.Kinds, d.Form.Attackers = lab.Kinds, lab.Attackers
	for _, n := range lab.Names(h.a.Base) {
		l, err := lab.Load(h.a.Base, n)
		if err != nil {
			continue
		}
		at, _ := lab.AttackerByID(l.Attacker)
		astate, tstates := lab.States(h.a.Base, l)
		c := Card{Name: n, Kind: l.Kind, Attacker: at.Title, AttackerVM: l.AttackerVM(), AttackerState: astate, Installer: at.Installer, Private: l.Private(), Busy: h.a.Jobs.Busy(key(n))}
		c.Network = "targets run on this computer, reached at 10.0.2.2"
		if l.Private() {
			c.Network = fmt.Sprintf("private network 10.88.%d.0/24", l.Idx)
			c.AttackerIP, c.NetCmd = l.AttackerIP(), l.AttackerNetCmd()
		}
		up := 0
		if astate == "running" {
			up++
		}
		for _, id := range l.Targets {
			t, _ := lab.TargetByID(id)
			row := TargetRow{Title: t.Title, Level: t.Level, Note: t.Note, Start: t.Start, State: tstates[id]}
			if tstates[id] == "running" {
				up++
			}
			for _, p := range t.Ports {
				hp := l.HostPort(id, p.Container)
				ln := Link{Label: p.Note}
				if l.Private() {
					ln.FromAttacker = fmt.Sprintf("%s:%d", l.TargetIP(id), p.Container)
				} else if hp > 0 {
					ln.FromAttacker = lab.FromAttacker(hp)
				} else {
					continue
				}
				if hp > 0 {
					ln.Host = lab.FromHost(hp)
					if p.Web {
						ln.URL = fmt.Sprintf("http://127.0.0.1:%d/", hp)
					}
				}
				row.Links = append(row.Links, ln)
			}
			c.Targets = append(c.Targets, row)
		}
		total := 1 + len(l.Targets)
		switch {
		case up == total:
			c.Status = "running"
			d.Running++
		case up > 0:
			c.Status = "warn"
		default:
			c.Status = "stopped"
		}
		d.Cards = append(d.Cards, c)
	}
	d.Total = len(d.Cards)
	return d
}

func (h *handler) rows(w http.ResponseWriter) {
	h.a.View.Fragment(w, "labsui/list.html", "rows", h.data())
}

func (h *handler) done(w http.ResponseWriter, label, k string, args ...string) {
	j, msg, bad := h.a.Start(label, k, args...)
	h.rows(w)
	h.a.Started(w, j, msg, bad)
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	mux.HandleFunc("GET /labs", func(w http.ResponseWriter, r *http.Request) {
		a.View.Page(w, "Labs", "/labs", "labsui/list.html", h.data())
	})
	mux.HandleFunc("GET /labs/rows", func(w http.ResponseWriter, r *http.Request) { h.rows(w) })
	mux.HandleFunc("POST /labs/new", h.create)
	mux.HandleFunc("POST /labs/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		name, action := r.PathValue("name"), r.PathValue("action")
		if !lab.ValidName(name) || !lab.Exists(a.Base, name) {
			http.NotFound(w, r)
			return
		}
		switch action {
		case "start", "stop":
			h.done(w, action+" lab "+name, key(name), "lab", action, name)
		case "rm":
			h.done(w, "delete lab "+name, key(name), "lab", "rm", "-y", name)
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
	name, kind, attacker := f("name"), f("kind"), f("attacker")
	targets := r.PostForm["target"]
	switch {
	case !lab.ValidName(name):
		h.a.Fail(w, "Name: lowercase letters, digits and hyphens, up to 25 (for example: sec).")
		return
	case lab.Exists(h.a.Base, name):
		h.a.Fail(w, "A lab called "+name+" already exists.")
		return
	}
	if k, ok := lab.KindByID(kind); !ok || !k.Ready {
		h.a.Fail(w, "That kind of lab is not built yet. Choose Cybersecurity.")
		return
	}
	if _, ok := lab.AttackerByID(attacker); !ok {
		h.a.Fail(w, "Choose Kali Linux, Parrot Security or Fedora Security Lab.")
		return
	}
	if _, err := lab.ParseTargets(strings.Join(targets, ",")); err != nil {
		h.a.Fail(w, "One of the targets is not known.")
		return
	}
	args := []string{"lab", "create", kind, name, "--attacker", attacker}
	switch n := f("network"); n {
	case "", "private":
		args = append(args, "--network", "private")
	case "simple":
		args = append(args, "--network", "simple")
	default:
		h.a.Fail(w, "Network: private or simple.")
		return
	}
	if len(targets) > 0 {
		args = append(args, "--targets", strings.Join(targets, ","))
	}
	if ram := f("ram"); ram != "" {
		if !app.SizeRE.MatchString(ram) {
			h.a.Fail(w, "Check the memory value: "+ram+".")
			return
		}
		args = append(args, "-r", ram)
	}
	h.done(w, "create lab "+name, key(name), args...)
}
