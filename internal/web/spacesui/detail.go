package spacesui

import (
	"bytes"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"vmgen/internal/sh"

	"vmgen/internal/ide"
	"vmgen/internal/k8s"
	"vmgen/internal/registry"
	"vmgen/internal/settings"
	"vmgen/internal/space"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
)

// The page of one workspace: everything `vmgen space ...` can do for it. Reading it never starts a hub.

// SvcRow is one service of a workspace.
type SvcRow struct {
	Name  string
	Port  string
	State string
}

// PortRow is one forwarded port.
type PortRow struct {
	Port string
	URL  string
	Up   bool
}

// Detail is everything the workspace page shows.
type Detail struct {
	Row         SpaceRow
	Running     bool
	HubUp       bool
	Services    []SvcRow
	CanAddSvc   []string
	Ports       []PortRow
	Display     bool
	DisplayURL  string
	Env         []string
	Kube        string
	Clusters    []string
	Packages    []string
	Extensions  []string
	Hub         string
	Machine     string
	Autostart   bool
	GitCommands []string
	ZedURL      string
	CodeURL     string
}

func (h *handler) detail(name string) (Detail, bool) {
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		return Detail{}, false
	}
	hm, _ := registry.Load(h.a.Base, sp.Hub)
	d := Detail{Hub: sp.Hub, Machine: sp.Machine, Autostart: sp.Autostart == "1", Kube: sp.Kube,
		Packages: strings.Fields(sp.Packages), Extensions: strings.Fields(sp.Extensions),
		HubUp: hm != nil && vmrun.Listening(hm), Display: sp.Display == "vnc"}
	st := "stopped"
	if d.HubUp {
		st = space.MachineState(h.a.Base, sp.Hub, sp.Machine)
	}
	d.Running = st == "running"
	d.Row = SpaceRow{Name: name, Status: st, Busy: h.a.Jobs.Busy(key(name)), Folder: sp.Folder, Distro: sp.Distro, Hub: sp.Hub, Port: sp.Port,
		Tools: strings.Fields(sp.Tools), Autostart: d.Autostart}
	if d.Running && sp.HasEditor() {
		d.Row.EditorURL = fmt.Sprintf("http://127.0.0.1:%s/?folder=/workspace", sp.Port)
	}
	d.ZedURL = ide.ZedProtocolURL("space-"+name, "dev", sp.SSHPort, "/workspace")
	d.CodeURL = ide.VSCodeProtocolURL("space-"+name, "/workspace")
	states := map[string]string{}
	if d.HubUp && len(space.SvcPairs(sp)) > 0 {
		eng := "podman"
		if v, ok := settings.Get("services_engine"); ok && v != "" {
			eng = v
		}
		if cmd, err := space.HubSSH(h.a.Base, sp.Hub, false, "sudo "+eng+` ps -a --format '{{.Names}} {{.State}}' 2>/dev/null`); err == nil {
			var out bytes.Buffer
			cmd.Stdout = &out
			_ = cmd.Run()
			for _, l := range strings.Split(out.String(), "\n") {
				if f := strings.Fields(l); len(f) == 2 {
					states[f[0]] = f[1]
				}
			}
		}
	}
	have := map[string]bool{}
	for _, p := range space.SvcPairs(sp) {
		have[p[0]] = true
		s := "hub stopped"
		if d.HubUp {
			s = states["vmgen-"+name+"-"+p[0]]
			if s == "" {
				s = "missing"
			}
		}
		d.Services = append(d.Services, SvcRow{Name: p[0], Port: p[1], State: s})
	}
	for _, s := range space.SvcList {
		if !have[s] {
			d.CanAddSvc = append(d.CanAddSvc, s)
		}
	}
	for _, p := range strings.Fields(sp.Ports) {
		n, _ := strconv.Atoi(p)
		d.Ports = append(d.Ports, PortRow{Port: p, URL: "http://127.0.0.1:" + p + "/", Up: registry.Listening(n)})
	}
	if d.Display {
		d.DisplayURL = space.DisplayURL(sp)
	}
	d.Env = space.EnvLines(sp)
	d.Clusters = k8s.Names(h.a.Base)
	return d, true
}

func (h *handler) page(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !app.Valid(name) {
		http.NotFound(w, r)
		return
	}
	d, ok := h.detail(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.a.View.Page(w, name, "/spaces", "spacesui/detail.html", d)
}

func (h *handler) live(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	d, ok := h.detail(name)
	if !app.Valid(name) || !ok {
		http.NotFound(w, r)
		return
	}
	h.a.View.Fragment(w, "spacesui/detail.html", "live", d)
}

func (h *handler) panel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	d, ok := h.detail(name)
	if !app.Valid(name) || !ok {
		http.NotFound(w, r)
		return
	}
	h.a.View.Fragment(w, "spacesui/detail.html", "panel", d)
}

// open sends the browser to the editor, when the workspace is running.
func (h *handler) open(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	d, ok := h.detail(name)
	if !app.Valid(name) || !ok {
		http.NotFound(w, r)
		return
	}
	if d.Row.EditorURL == "" {
		http.Redirect(w, r, "/spaces/"+name, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, d.Row.EditorURL, http.StatusFound)
}

var (
	portRE = regexp.MustCompile(`^[0-9]{2,5}$`)
)

func inList(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// do runs one thing for one workspace as a background job and answers with the refreshed page body and a toast.
func (h *handler) do(w http.ResponseWriter, r *http.Request) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if !app.Valid(name) || !space.Exists(h.a.Base, name) {
		http.NotFound(w, r)
		return
	}
	f, err := app.Form(r)
	if err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	var label string
	var args []string
	switch action {
	case "svc-add":
		s := f("svc")
		if !inList(space.SvcList, s) {
			h.a.Fail(w, "Pick one of: "+strings.Join(space.SvcList, ", ")+".")
			return
		}
		label, args = "add "+s+" to "+name, []string{"space", "svc", name, "add", s}
	case "svc-rm":
		s := f("svc")
		if !inList(space.SvcList, s) {
			http.NotFound(w, r)
			return
		}
		args = []string{"space", "svc", name, "rm", s}
		if f("keep") == "1" {
			args = append(args, "--keep-data")
		}
		label = "remove " + s + " from " + name
	case "svc-start":
		label, args = "start services of "+name, []string{"space", "svc", name, "start"}
	case "svc-stop":
		label, args = "stop services of "+name, []string{"space", "svc", name, "stop"}
	case "port-add":
		p := strings.TrimSpace(f("port"))
		if n, _ := strconv.Atoi(p); !portRE.MatchString(p) || n < 1024 || n > 65535 {
			h.a.Fail(w, "Port: a number from 1024 to 65535.")
			return
		}
		label, args = "forward port "+p+" of "+name, []string{"space", "ports", name, "add", p}
	case "port-rm":
		p := f("port")
		if !portRE.MatchString(p) {
			http.NotFound(w, r)
			return
		}
		label, args = "stop keeping port "+p+" for "+name, []string{"space", "ports", name, "rm", p}
	case "display-on":
		label, args = "turn on the desktop of "+name, []string{"space", "display", name, "on"}
	case "display-off":
		label, args = "turn off the desktop of "+name, []string{"space", "display", name, "off"}
	case "git-identity":
		label, args = "copy your git identity into "+name, []string{"space", "git", name, "identity"}
	case "kube-link":
		c := f("cluster")
		if !inList(k8s.Names(h.a.Base), c) {
			h.a.Fail(w, "Pick one of your clusters.")
			return
		}
		label, args = "link cluster "+c+" into "+name, []string{"space", "kube", name, "link", c}
	case "kube-unlink":
		label, args = "unlink the cluster from "+name, []string{"space", "kube", name, "unlink"}
	case "pkg-add":
		pk := strings.Fields(f("packages"))
		if len(pk) == 0 {
			h.a.Fail(w, "Packages: name at least one, like git or ripgrep.")
			return
		}
		for _, p := range pk {
			if !sh.PkgWord(p) {
				h.a.Fail(w, "Package name not allowed: "+p)
				return
			}
		}
		label, args = "install packages in "+name, append([]string{"space", "pkg", "add", name}, pk...)
	case "ext-add":
		x := strings.TrimSpace(f("ext"))
		if !sh.ExtID(x) {
			h.a.Fail(w, "Extension: publisher.name, like ms-python.python.")
			return
		}
		label, args = "install "+x+" in "+name, []string{"space", "ext", "add", name, x}
	case "start":
		label, args = "start "+name, []string{"space", "start", name}
	case "stop":
		label, args = "stop "+name, []string{"space", "stop", name}
	case "backup":
		label, args = "back up "+name, []string{"space", "backup", name}
	case "rm":
		label, args = "remove "+name, []string{"space", "rm", "-y", name}
	case "repair":
		label, args = "repair "+name, []string{"space", "repair", name}
	case "rebuild":
		label, args = "rebuild "+name, []string{"space", "rebuild", name, "-y"}
	case "ide-zed":
		sp, err := space.Load(h.a.Base, name)
		if err != nil {
			h.a.Fail(w, err.Error())
			return
		}
		d, ok := h.detail(name)
		if !ok || !d.Running {
			h.a.Fail(w, name+" is stopped. Start it first.")
			return
		}
		subpath, okPath := workspacePath(r.URL.Query().Get("path"), f("path"))
		if !okPath {
			h.a.Fail(w, "Path: a folder inside /workspace.")
			return
		}
		p, _ := strconv.Atoi(sp.SSHPort)
		uri := ide.ZedSpaceURI(name, "dev", p, subpath)
		if err := ide.LaunchZed(uri); err != nil {
			h.a.Fail(w, "failed to launch Zed: "+err.Error())
			return
		}
		h.a.View.Fragment(w, "spacesui/detail.html", "panel", d)
		h.a.Notify(w, "opened "+name+" ("+subpath+") in Zed", false)
		return
	case "ide-vscode":
		d, ok := h.detail(name)
		if !ok || !d.Running {
			h.a.Fail(w, name+" is stopped. Start it first.")
			return
		}
		subpath, okPath := workspacePath(r.URL.Query().Get("path"), f("path"))
		if !okPath {
			h.a.Fail(w, "Path: a folder inside /workspace.")
			return
		}
		if err := ide.LaunchCode("ssh-remote+space-"+name, subpath); err != nil {
			h.a.Fail(w, "failed to launch VS Code: "+err.Error())
			return
		}
		h.a.View.Fragment(w, "spacesui/detail.html", "panel", d)
		h.a.Notify(w, "opened "+name+" ("+subpath+") in VS Code", false)
		return
	case "autostart":
		v := ""
		if f("on") == "1" {
			v = "1"
		}
		if err := space.SetKey(h.a.Base, name, "autostart", v); err != nil {
			h.a.Fail(w, err.Error())
			return
		}
		d, _ := h.detail(name)
		h.a.View.Fragment(w, "spacesui/detail.html", "panel", d)
		h.a.Notify(w, "autostart for "+name+": "+map[bool]string{true: "on", false: "off"}[v == "1"], false)
		return
	default:
		http.NotFound(w, r)
		return
	}
	j, msg, bad := h.a.Start(label, key(name), args...)
	if action == "rm" && !bad {
		w.Header().Set("HX-Redirect", "/jobs/"+j.ID)
	}
	d, _ := h.detail(name)
	h.a.View.Fragment(w, "spacesui/detail.html", "panel", d)
	h.a.Started(w, j, msg, bad)
}

// workspacePath picks the folder to open in an editor: the first non-empty of the candidates, default
// /workspace. It must be a clean absolute path inside /workspace with no control characters, because
// it ends up as an argument of the editor program on this computer (a value like "--user-data-dir=..." must not).
func workspacePath(candidates ...string) (string, bool) {
	p := "/workspace"
	for _, c := range candidates {
		if c != "" {
			p = c
			break
		}
	}
	if strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", false
	}
	if path.Clean(p) != strings.TrimSuffix(p, "/") && p != "/workspace/" {
		return "", false
	}
	p = path.Clean(p)
	if p != "/workspace" && !strings.HasPrefix(p, "/workspace/") {
		return "", false
	}
	return p, true
}
