// Package termui opens terminals in the browser: persistent tmux multiplexed sessions or single-use ttyd processes.
package termui

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/space"
	"vmgen/internal/tmux"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module is the terminal area.
type Module struct{}

func (Module) Nav() []view.NavItem { return nil }

type handler struct {
	a    *app.App
	mu   sync.Mutex
	proc map[string]*exec.Cmd // one terminal per thing: a new one closes the old one
}

// Page is what the terminal page shows.
type Page struct {
	Title       string
	Port        int
	Path        string // random, so another page or user cannot find the terminal
	Err         string
	Back        string
	SessionName string
	HasTmux     bool
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a: a, proc: map[string]*exec.Cmd{}}
	mux.HandleFunc("GET /terminal/{kind}/{name}", h.open)
	mux.HandleFunc("POST /terminal/{kind}/{name}", h.open)
	mux.HandleFunc("GET /terminal/machine/{hub}/{name}", h.openMachine)
	mux.HandleFunc("POST /terminal/machine/{hub}/{name}", h.openMachine)

	// tmux Multiplexer remote controls
	mux.HandleFunc("POST /terminal/tmux/{session}/split-h", func(w http.ResponseWriter, r *http.Request) {
		s := r.PathValue("session")
		_ = tmux.SplitHorizontal(s)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /terminal/tmux/{session}/split-v", func(w http.ResponseWriter, r *http.Request) {
		s := r.PathValue("session")
		_ = tmux.SplitVertical(s)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /terminal/tmux/{session}/new-win", func(w http.ResponseWriter, r *http.Request) {
		s := r.PathValue("session")
		_ = tmux.NewWindow(s, "")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /terminal/tmux/{session}/zoom", func(w http.ResponseWriter, r *http.Request) {
		s := r.PathValue("session")
		_ = tmux.ToggleZoom(s)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /terminal/tmux/{session}/kill-pane", func(w http.ResponseWriter, r *http.Request) {
		s := r.PathValue("session")
		_ = tmux.KillActivePane(s)
		w.WriteHeader(http.StatusNoContent)
	})
}

// command returns the arguments of the terminal, session name, and error if any.
func (h *handler) command(kind, name string) ([]string, string, string, string) {
	switch kind {
	case "tmux":
		if !tmux.IsInstalled() {
			return nil, "", "tmux is not installed.", ""
		}
		sName := name
		if !strings.HasPrefix(sName, "vmgen-") {
			sName = "vmgen-" + name
		}
		return tmux.AttachArgs(sName, ""), "tmux: " + sName, "", sName

	case "vm":
		m, err := registry.Load(h.a.Base, name)
		switch {
		case err != nil:
			return nil, "", "No such machine.", ""
		case m.VMUser == "" || m.VMUser == "none":
			return nil, "", "This machine has no ssh user (installer or prebuilt image). Use its console.", ""
		case !vmrun.Listening(m):
			return nil, "", "The machine is not running. Start it first.", ""
		}
		return []string{"ssh", name}, name, "", ""

	case "space":
		sp, err := space.Load(h.a.Base, name)
		if err != nil {
			return nil, "", "No such workspace.", ""
		}
		if space.MachineState(h.a.Base, sp.Hub, sp.Machine) != "running" {
			return nil, "", "The workspace is not running. Start it first.", ""
		}
		if tmux.IsInstalled() {
			exe, err := os.Executable()
			if err != nil {
				return nil, "", err.Error(), ""
			}
			sName := "vmgen-space-" + name
			// the session runs inside the space, never as a shell on this computer
			return append(tmux.AttachArgs(sName, ""), sh.Quote(exe)+" space shell "+sh.Quote(name)), "workspace: " + name, "", sName
		}
		return []string{"space", "shell", name}, "workspace " + name, "", ""

	case "box":
		return []string{"box", "enter", name}, "box " + name, "", ""
	}
	return nil, "", "Unknown kind of terminal.", ""
}

func (h *handler) open(w http.ResponseWriter, r *http.Request) {
	kind, name := r.PathValue("kind"), r.PathValue("name")
	if !app.Valid(name) {
		http.NotFound(w, r)
		return
	}
	args, title, why, sName := h.command(kind, name)
	h.serve(w, kind+"/"+name, title, args, why, backFor(kind, name), sName)
}

func (h *handler) openMachine(w http.ResponseWriter, r *http.Request) {
	hub, name := r.PathValue("hub"), r.PathValue("name")
	if !app.Valid(hub) || !app.Valid(name) {
		http.NotFound(w, r)
		return
	}
	if space.MachineState(h.a.Base, hub, name) != "running" {
		h.serve(w, "m/"+hub+"/"+name, "", nil, "The machine is not running. Start it first.", "/hub", "")
		return
	}
	h.serve(w, "m/"+hub+"/"+name, "machine "+name, []string{"machine", "enter", "--hub", hub, name}, "", "/hub", "")
}

func backFor(kind, name string) string {
	switch kind {
	case "vm":
		return "/machines/" + name
	case "space":
		return "/spaces/" + name
	case "tmux":
		return "/multiplexer"
	}
	return "/containers"
}

func (h *handler) serve(w http.ResponseWriter, id, title string, args []string, why, back, sessionName string) {
	pg := Page{Title: title, Back: back, Err: why, SessionName: sessionName, HasTmux: tmux.IsInstalled() && sessionName != ""}
	if why == "" {
		path := randomPath()
		pg.Path = path
		port, err := h.start(id, title, path, args)
		if err != nil {
			pg.Err = err.Error()
		}
		pg.Port = port
	}
	if pg.Title == "" {
		pg.Title = "Terminal"
	}
	h.a.View.Fragment(w, "termui/term.html", "page", pg)
}

// ttydArgs: ttyd has no login of its own, so it serves only under an unguessable path and refuses
// websockets from other origins.
func ttydArgs(port int, path, theme, title string) []string {
	return []string{"-i", "127.0.0.1", "-p", fmt.Sprint(port), "-m", "1", "-o", "-W", "-O", "-b", path,
		"-t", "fontSize=14", "-t", "theme=" + theme, "-t", "titleFixed=" + title}
}

func randomPath() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "/" + hex.EncodeToString(b)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func hasClient(port int) bool {
	out, err := exec.Command("ss", "-Htn", "state", "established", fmt.Sprintf("sport = :%d", port)).Output()
	return err == nil && len(out) > 0
}

// start runs ttyd (one client, closes when that client leaves) and waits until it listens.
func (h *handler) start(id, title, path string, args []string) (int, error) {
	ttyd, err := exec.LookPath("ttyd")
	if err != nil {
		return 0, fmt.Errorf("ttyd is not installed. Please symlink or install ttyd")
	}
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	port, err := freePort()
	if err != nil {
		return 0, err
	}
	h.mu.Lock()
	if old := h.proc[id]; old != nil && old.Process != nil {
		_ = old.Process.Kill()
	}
	h.mu.Unlock()
	theme := `{"background":"#000000","foreground":"#d7dae0","cursor":"#d7dae0","selectionBackground":"#2a3550"}`
	a := ttydArgs(port, path, theme, title)

	if len(args) > 0 && args[0] == "tmux" {
		a = append(a, args...)
	} else {
		a = append(a, exe)
		a = append(a, args...)
	}

	c := exec.Command(ttyd, a...)
	c.Env = os.Environ()
	if err := c.Start(); err != nil {
		return 0, err
	}
	h.mu.Lock()
	h.proc[id] = c
	h.mu.Unlock()
	go func() { _ = c.Wait() }()
	time.AfterFunc(60*time.Second, func() {
		if c.ProcessState == nil && !hasClient(port) {
			_ = c.Process.Kill()
		}
	})
	for i := 0; i < 50; i++ {
		if cn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond); err == nil {
			_ = cn.Close()
			return port, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = c.Process.Kill()
	return 0, fmt.Errorf("the terminal did not start")
}
