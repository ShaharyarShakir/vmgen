// Package web is vmgen's local web UI: a small HTTP server (127.0.0.1 only) made of independent modules. The server itself only
// wires them together and puts the guard in front; each area of the UI lives in its own package under internal/web.
package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"syscall"
	"time"

	"vmgen/internal/jobs"
	"vmgen/internal/web/aiui"
	"vmgen/internal/web/app"
	"vmgen/internal/web/backups"
	"vmgen/internal/web/cacheui"
	"vmgen/internal/web/containersui"
	"vmgen/internal/web/filemgr"
	"vmgen/internal/web/healthui"
	"vmgen/internal/web/hubui"
	"vmgen/internal/web/jobsui"
	"vmgen/internal/web/k8sui"
	"vmgen/internal/web/labsui"
	"vmgen/internal/web/machines"
	"vmgen/internal/web/mvmui"
	"vmgen/internal/web/overview"
	"vmgen/internal/web/palette"
	"vmgen/internal/web/picker"
	"vmgen/internal/web/settingsui"
	"vmgen/internal/web/spacesui"
	"vmgen/internal/web/termui"
	"vmgen/internal/web/view"
)

// modules lists the areas of the UI, in no particular order (each module says where it sits in the sidebar).
func modules() []app.Module {
	return []app.Module{
		overview.Module{},
		machines.Module{},
		backups.Module{},
		spacesui.Module{},
		hubui.Module{},
		jobsui.Module{},
		k8sui.Module{},
		mvmui.Module{},
		labsui.Module{},
		containersui.Module{},
		aiui.Module{},
		settingsui.Module{},
		cacheui.Module{},
		termui.Module{},
		healthui.Module{},
		palette.Module{},
		filemgr.Module{},
		picker.Module{},
	}
}

// Config says how to run the server.
type Config struct {
	Port    int
	Token   string
	Base    string // VM home
	Bin     string // the vmgen program that jobs run
	Version string
}

// Server is the web UI.
type Server struct {
	port int
	cfg  Config
	http *http.Server
}

// New builds the server and mounts every module.
func New(cfg Config) *Server {
	a := &app.App{Base: cfg.Base, Port: cfg.Port, Jobs: jobs.NewManager(cfg.Bin), View: view.New(cfg.Version)}
	a.View.Addr = fmt.Sprintf("%s:%d", UIHost, cfg.Port)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", view.Static())
	var nav []view.NavItem
	for _, m := range modules() {
		nav = append(nav, m.Nav()...)
		m.Mount(mux, a)
	}
	sort.SliceStable(nav, func(i, j int) bool { return nav[i].Order < nav[j].Order })
	a.View.SetNav(nav)
	return &Server{port: cfg.Port, cfg: cfg, http: &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", cfg.Port),
		Handler:           &guard{port: cfg.Port, base: cfg.Base, token: cfg.Token, next: mux},
		ReadHeaderTimeout: 10 * time.Second,
	}}
}

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.http.Addr)
	if err != nil {
		return err
	}
	// A browser may try [::1] first for vmgen.localhost. Hold that port too, or another program could take it
	// and receive the session cookie. Without IPv6 on loopback there is nothing to hold.
	ln6, err6 := net.Listen("tcp", fmt.Sprintf("[::1]:%d", s.port))
	if errors.Is(err6, syscall.EADDRINUSE) {
		_ = ln.Close()
		return fmt.Errorf("another program is listening on [::1]:%d: stop it or use another --port", s.port)
	}
	if err6 == nil {
		go func() { _ = s.http.Serve(ln6) }()
	}
	go func() {
		<-ctx.Done()
		sh, c := context.WithTimeout(context.Background(), 3*time.Second)
		defer c()
		_ = s.http.Shutdown(sh)
	}()
	if err := s.http.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
