package picker

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module implements the host file & folder picker.
type Module struct{}

func (Module) Nav() []view.NavItem { return nil }

type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size,omitempty"`
}

type Crumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type BrowseResult struct {
	Current     string  `json:"current"`
	Parent      string  `json:"parent"`
	Breadcrumbs []Crumb `json:"breadcrumbs"`
	Folders     []Entry `json:"folders"`
	Files       []Entry `json:"files,omitempty"`
	Error       string  `json:"error,omitempty"`
}

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	mux.HandleFunc("GET /picker/browse", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		mode := r.URL.Query().Get("mode") // "dir" (default) or "file"
		if path == "" {
			if h, err := os.UserHomeDir(); err == nil {
				path = h
			} else {
				path = "/"
			}
		}
		path = filepath.Clean(path)
		res := browsePath(path, mode == "file")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})

	mux.HandleFunc("POST /picker/mkdir", func(w http.ResponseWriter, r *http.Request) {
		f, err := app.Form(r)
		if err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		parent := filepath.Clean(strings.TrimSpace(f("parent")))
		name := strings.TrimSpace(f("name"))
		if parent == "" || name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || name == "." || name == ".." {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid folder name"})
			return
		}
		target := filepath.Join(parent, name)
		if err := os.MkdirAll(target, 0755); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		res := browsePath(target, false)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})
}

func browsePath(dir string, includeFiles bool) BrowseResult {
	home, _ := os.UserHomeDir()
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		if home != "" {
			dir = home
		} else {
			dir = "/"
		}
	}

	res := BrowseResult{
		Current: dir,
		Parent:  filepath.Dir(dir),
	}

	// Build breadcrumbs
	parts := strings.Split(filepath.Clean(dir), string(filepath.Separator))
	acc := ""
	for i, p := range parts {
		if p == "" {
			if i == 0 {
				acc = "/"
				res.Breadcrumbs = append(res.Breadcrumbs, Crumb{Name: "/", Path: "/"})
			}
			continue
		}
		acc = filepath.Join(acc, p)
		label := p
		if home != "" && acc == home {
			label = "~"
		}
		res.Breadcrumbs = append(res.Breadcrumbs, Crumb{Name: label, Path: acc})
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		res.Error = err.Error()
		return res
	}

	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") && name != ".vms" && name != ".config" {
			continue // skip hidden items unless notable
		}
		full := filepath.Join(dir, name)
		if e.IsDir() {
			res.Folders = append(res.Folders, Entry{
				Name:  name,
				Path:  full,
				IsDir: true,
			})
		} else if includeFiles {
			info, _ := e.Info()
			var sz int64
			if info != nil {
				sz = info.Size()
			}
			res.Files = append(res.Files, Entry{
				Name:  name,
				Path:  full,
				IsDir: false,
				Size:  sz,
			})
		}
	}

	sort.Slice(res.Folders, func(i, j int) bool {
		return strings.ToLower(res.Folders[i].Name) < strings.ToLower(res.Folders[j].Name)
	})
	sort.Slice(res.Files, func(i, j int) bool {
		return strings.ToLower(res.Files[i].Name) < strings.ToLower(res.Files[j].Name)
	})

	return res
}
