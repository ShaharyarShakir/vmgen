package filemgr

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"

	"vmgen/internal/ide"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/vminfo"
	"vmgen/internal/vmrun"
	"vmgen/internal/web/app"
	"vmgen/internal/web/view"
)

// Module mounts the Server File Manager and File Serving for VMs and Workspaces.
type Module struct{}

func (Module) Nav() []view.NavItem { return nil }

type handler struct{ a *app.App }

func (Module) Mount(mux *http.ServeMux, a *app.App) {
	h := &handler{a}
	// Machine routes
	mux.HandleFunc("GET /machines/{name}/files", h.machineFiles)
	mux.HandleFunc("GET /machines/{name}/files/view", h.machineViewFile)
	mux.HandleFunc("GET /machines/{name}/files/download", h.machineDownload)
	mux.HandleFunc("POST /machines/{name}/files/save", h.machineSave)
	mux.HandleFunc("POST /machines/{name}/files/upload", h.machineUpload)
	mux.HandleFunc("POST /machines/{name}/files/mkdir", h.machineMkdir)
	mux.HandleFunc("POST /machines/{name}/files/new-file", h.machineNewFile)
	mux.HandleFunc("POST /machines/{name}/files/rm", h.machineRm)

	// Space routes
	mux.HandleFunc("GET /spaces/{name}/files", h.spaceFiles)
	mux.HandleFunc("GET /spaces/{name}/files/view", h.spaceViewFile)
	mux.HandleFunc("GET /spaces/{name}/files/download", h.spaceDownload)
	mux.HandleFunc("POST /spaces/{name}/files/save", h.spaceSave)
	mux.HandleFunc("POST /spaces/{name}/files/upload", h.spaceUpload)
	mux.HandleFunc("POST /spaces/{name}/files/mkdir", h.spaceMkdir)
	mux.HandleFunc("POST /spaces/{name}/files/new-file", h.spaceNewFile)
	mux.HandleFunc("POST /spaces/{name}/files/rm", h.spaceRm)
}

type FileItem struct {
	Name    string
	Path    string
	IsDir   bool
	Size    int64
	SizeStr string
	Mode    string
	ModTime string
}

type Breadcrumb struct {
	Name string
	Path string
}

type FilesData struct {
	Kind        string // "vm" or "space"
	Name        string
	CurrentPath string
	ParentPath  string
	Breadcrumbs []Breadcrumb
	Items       []FileItem
	Running     bool
	SFTPURL     string
	ActiveFile  string
	FileContent string
	FileSizeStr string
	Error       string
	ZedURL      string
	CodeURL     string
}

func formatSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func makeBreadcrumbs(curr string) []Breadcrumb {
	curr = path.Clean(curr)
	if curr == "." || curr == "" {
		curr = "/"
	}
	parts := strings.Split(strings.Trim(curr, "/"), "/")
	var b []Breadcrumb
	b = append(b, Breadcrumb{Name: "root", Path: "/"})
	accum := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		accum += "/" + p
		b = append(b, Breadcrumb{Name: p, Path: accum})
	}
	return b
}

func parentOf(curr string) string {
	curr = path.Clean(curr)
	if curr == "/" || curr == "." || curr == "" {
		return "/"
	}
	p := path.Dir(curr)
	if p == "" {
		return "/"
	}
	return p
}

// executeSSH runs a command inside the VM and returns stdout, stderr, err.
func (h *handler) executeSSH(m *registry.Meta, stdin io.Reader, cmdStr string) ([]byte, error) {
	args := append(vmrun.SSHArgs(m, "-o", "BatchMode=yes"), cmdStr)
	c := exec.Command("ssh", args...)
	if stdin != nil {
		c.Stdin = stdin
	}
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// listVMFiles queries find over SSH to get structured file listing.
func (h *handler) listVMFiles(m *registry.Meta, targetPath string) ([]FileItem, error) {
	_, q, err := vmPath(targetPath)
	if err != nil {
		return nil, err
	}
	cmd := fmt.Sprintf("find %s -maxdepth 1 -mindepth 1 -printf '%%y\\t%%s\\t%%m\\t%%TY-%%Tm-%%Td %%TH:%%TM\\t%%f\\n' 2>/dev/null", q)
	out, err := h.executeSSH(m, nil, cmd)
	if err != nil {
		return nil, err
	}

	var items []FileItem
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		fields := strings.Split(l, "\t")
		if len(fields) < 5 {
			continue
		}
		isDir := fields[0] == "d"
		size, _ := strconv.ParseInt(fields[1], 10, 64)
		name := fields[4]
		itemPath := path.Join(targetPath, name)
		items = append(items, FileItem{
			Name:    name,
			Path:    itemPath,
			IsDir:   isDir,
			Size:    size,
			SizeStr: formatSize(size),
			Mode:    fields[2],
			ModTime: fields[3],
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	return items, nil
}

// listSpaceFiles lists files for a space folder directly on the host.
func (h *handler) listSpaceFiles(rootFolder, targetPath string) ([]FileItem, error) {
	fullPath, err := spaceFull(rootFolder, targetPath)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		return nil, err
	}

	var items []FileItem
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		name := e.Name()
		itemPath := path.Join(targetPath, name)
		items = append(items, FileItem{
			Name:    name,
			Path:    itemPath,
			IsDir:   e.IsDir(),
			Size:    info.Size(),
			SizeStr: formatSize(info.Size()),
			Mode:    fmt.Sprintf("%o", info.Mode().Perm()),
			ModTime: info.ModTime().Format("2006-01-02 15:04"),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	return items, nil
}

func (h *handler) machineFiles(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !app.NameRE.MatchString(name) || !registry.Exists(h.a.Base, name) {
		http.NotFound(w, r)
		return
	}
	m, err := registry.Load(h.a.Base, name)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	running := vmrun.Listening(m)
	currPath := r.URL.Query().Get("path")
	if currPath == "" {
		if m.VMUser != "" {
			currPath = "/home/" + m.VMUser
		} else {
			currPath = "/"
		}
	}
	currPath = path.Clean(currPath)

	sftpURL := ""
	if m.VMUser != "" && m.Port != "" {
		sftpURL = fmt.Sprintf("sftp://%s@localhost:%s%s", m.VMUser, m.Port, currPath)
	}

	data := FilesData{
		Kind:        "vm",
		Name:        name,
		CurrentPath: currPath,
		ParentPath:  parentOf(currPath),
		Breadcrumbs: makeBreadcrumbs(currPath),
		Running:     running,
		SFTPURL:     sftpURL,
		ZedURL:      ide.ZedProtocolURL(name, m.VMUser, m.Port, currPath),
		CodeURL:     ide.VSCodeProtocolURL(name, currPath),
	}

	if running && m.VMUser != "" {
		items, err := h.listVMFiles(m, currPath)
		if err != nil {
			data.Error = err.Error()
		} else {
			data.Items = items
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		h.a.View.Fragment(w, "filemgr/filemgr.html", "filelist", data)
		return
	}
	h.a.View.Page(w, "Files: "+name, "/machines", "filemgr/filemgr.html", data)
}

func (h *handler) machineViewFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	filePath := path.Clean(r.URL.Query().Get("path"))
	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}

	fp, q, perr := vmPath(filePath)
	if perr != nil {
		http.Error(w, perr.Error(), 400)
		return
	}
	filePath = fp
	out, err := h.executeSSH(m, nil, "cat -- "+q)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	dir := parentOf(filePath)
	data := FilesData{
		Kind:        "vm",
		Name:        name,
		CurrentPath: dir,
		ParentPath:  parentOf(dir),
		Breadcrumbs: makeBreadcrumbs(filePath),
		Running:     true,
		ActiveFile:  filePath,
		FileContent: string(out),
		FileSizeStr: formatSize(int64(len(out))),
		ZedURL:      ide.ZedProtocolURL(name, m.VMUser, m.Port, filePath),
		CodeURL:     ide.VSCodeProtocolURL(name, filePath),
	}

	h.a.View.Fragment(w, "filemgr/filemgr.html", "editor", data)
}

func (h *handler) machineDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	filePath := path.Clean(r.URL.Query().Get("path"))
	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}

	fp, q, perr := vmPath(filePath)
	if perr != nil {
		http.Error(w, perr.Error(), 400)
		return
	}
	filePath = fp
	out, err := h.executeSSH(m, nil, "cat -- "+q)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(filePath)))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	_, _ = w.Write(out)
}

func (h *handler) machineSave(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	filePath := path.Clean(r.PostForm.Get("path"))
	content := r.PostForm.Get("content")

	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}

	fp, q, perr := vmPath(filePath)
	if perr != nil {
		h.a.Notify(w, "Save failed: "+perr.Error(), true)
		return
	}
	filePath = fp
	_, err = h.executeSSH(m, strings.NewReader(content), "cat > "+q)
	if err != nil {
		h.a.Notify(w, "Save failed: "+err.Error(), true)
		return
	}

	h.a.Notify(w, "Saved "+path.Base(filePath), false)
}

func (h *handler) machineUpload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}

	if err := r.ParseMultipartForm(100 << 20); err != nil { // 100MB limit
		http.Error(w, "bad upload form", 400)
		return
	}

	destDir := path.Clean(r.FormValue("dir"))
	file, header, err := r.FormFile("file")
	if err != nil {
		h.a.Fail(w, "Pick a file to upload.")
		return
	}
	defer file.Close()

	fn, nerr := entryName(path.Base(strings.ReplaceAll(header.Filename, "\\", "/")))
	dd, _, derr := vmPath(destDir)
	if nerr != nil || derr != nil {
		h.a.Fail(w, "That file name or folder is not allowed.")
		return
	}
	destDir = dd
	_, q, _ := vmPath(path.Join(destDir, fn))
	_, err = h.executeSSH(m, file, "cat > "+q)
	if err != nil {
		h.a.Fail(w, "Upload failed: "+err.Error())
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/machines/%s/files?path=%s", name, destDir), http.StatusSeeOther)
}

func (h *handler) machineMkdir(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	dir := path.Clean(r.PostForm.Get("dir"))
	folderName := strings.TrimSpace(r.PostForm.Get("name"))
	if folderName == "" {
		h.a.Fail(w, "Folder name cannot be blank.")
		return
	}

	fn, nerr := entryName(folderName)
	dd, _, derr := vmPath(dir)
	if nerr != nil || derr != nil {
		h.a.Fail(w, "Folder name: use a plain name without slashes.")
		return
	}
	dir = dd
	_, q, _ := vmPath(path.Join(dir, fn))
	if _, err := h.executeSSH(m, nil, "mkdir -p -- "+q); err != nil {
		h.a.Fail(w, "mkdir failed: "+err.Error())
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/machines/%s/files?path=%s", name, dir), http.StatusSeeOther)
}

func (h *handler) machineNewFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	dir := path.Clean(r.PostForm.Get("dir"))
	fileName := strings.TrimSpace(r.PostForm.Get("name"))
	if fileName == "" {
		h.a.Fail(w, "File name cannot be blank.")
		return
	}

	fn, nerr := entryName(fileName)
	dd, _, derr := vmPath(dir)
	if nerr != nil || derr != nil {
		h.a.Fail(w, "File name: use a plain name without slashes.")
		return
	}
	dir = dd
	_, q, _ := vmPath(path.Join(dir, fn))
	if _, err := h.executeSSH(m, nil, "touch -- "+q); err != nil {
		h.a.Fail(w, "touch failed: "+err.Error())
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/machines/%s/files?path=%s", name, dir), http.StatusSeeOther)
}

func (h *handler) machineRm(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m, err := registry.Load(h.a.Base, name)
	if err != nil || !vmrun.Listening(m) {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	target, q, perr := vmPath(r.PostForm.Get("path"))
	if perr != nil || protectedVM(target, m.VMUser) {
		h.a.Fail(w, "That folder is protected (root, system folders and your home folder cannot be deleted here).")
		return
	}

	if _, err := h.executeSSH(m, nil, "rm -rf -- "+q); err != nil {
		h.a.Fail(w, "delete failed: "+err.Error())
		return
	}

	dir := parentOf(target)
	http.Redirect(w, r, fmt.Sprintf("/machines/%s/files?path=%s", name, dir), http.StatusSeeOther)
}

// ---------------- Workspace (Space) Handlers ----------------

func (h *handler) spaceFiles(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !app.Valid(name) || !space.Exists(h.a.Base, name) {
		http.NotFound(w, r)
		return
	}
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	currPath := r.URL.Query().Get("path")
	if currPath == "" {
		currPath = "/workspace"
	}
	currPath = path.Clean(currPath)

	data := FilesData{
		Kind:        "space",
		Name:        name,
		CurrentPath: currPath,
		ParentPath:  parentOf(currPath),
		Breadcrumbs: makeBreadcrumbs(currPath),
		Running:     true,
		SFTPURL:     fmt.Sprintf("sftp://dev@localhost:%s%s", sp.SSHPort, currPath),
		ZedURL:      ide.ZedProtocolURL("space-"+name, "dev", sp.SSHPort, currPath),
		CodeURL:     ide.VSCodeProtocolURL("space-"+name, currPath),
	}

	items, err := h.listSpaceFiles(sp.Folder, currPath)
	if err != nil {
		data.Error = err.Error()
	} else {
		data.Items = items
	}

	if r.Header.Get("HX-Request") == "true" {
		h.a.View.Fragment(w, "filemgr/filemgr.html", "filelist", data)
		return
	}
	h.a.View.Page(w, "Files: "+name, "/spaces", "filemgr/filemgr.html", data)
}

func (h *handler) spaceViewFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	filePath := path.Clean(r.URL.Query().Get("path"))
	full, perr := spaceFull(sp.Folder, filePath)
	if perr != nil {
		http.Error(w, perr.Error(), 400)
		return
	}

	out, err := os.ReadFile(full)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	dir := parentOf(filePath)
	data := FilesData{
		Kind:        "space",
		Name:        name,
		CurrentPath: dir,
		ParentPath:  parentOf(dir),
		Breadcrumbs: makeBreadcrumbs(filePath),
		Running:     true,
		ActiveFile:  filePath,
		FileContent: string(out),
		FileSizeStr: formatSize(int64(len(out))),
		ZedURL:      ide.ZedProtocolURL("space-"+name, "dev", sp.SSHPort, filePath),
		CodeURL:     ide.VSCodeProtocolURL("space-"+name, filePath),
	}

	h.a.View.Fragment(w, "filemgr/filemgr.html", "editor", data)
}

func (h *handler) spaceDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	filePath := path.Clean(r.URL.Query().Get("path"))
	full, perr := spaceFull(sp.Folder, filePath)
	if perr != nil {
		http.Error(w, perr.Error(), 400)
		return
	}

	out, err := os.ReadFile(full)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(filePath)))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	_, _ = w.Write(out)
}

func (h *handler) spaceSave(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}

	filePath := path.Clean(r.PostForm.Get("path"))
	content := r.PostForm.Get("content")
	full, perr := spaceFull(sp.Folder, filePath)
	if perr != nil {
		h.a.Notify(w, "Save failed: "+perr.Error(), true)
		return
	}

	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		h.a.Notify(w, "Save failed: "+err.Error(), true)
		return
	}

	h.a.Notify(w, "Saved "+path.Base(filePath), false)
}

func (h *handler) spaceUpload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	if err := r.ParseMultipartForm(100 << 20); err != nil {
		http.Error(w, "bad form", 400)
		return
	}

	destDir := path.Clean(r.FormValue("dir"))
	file, header, err := r.FormFile("file")
	if err != nil {
		h.a.Fail(w, "Pick a file to upload.")
		return
	}
	defer file.Close()

	fn, nerr := entryName(path.Base(strings.ReplaceAll(header.Filename, "\\", "/")))
	full, perr := spaceFull(sp.Folder, path.Join(destDir, fn))
	if nerr != nil || perr != nil {
		h.a.Fail(w, "That file name or folder is not allowed.")
		return
	}

	dst, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		h.a.Fail(w, "Upload failed: "+err.Error())
		return
	}
	defer dst.Close()

	if _, err := io.Copy(dst, file); err != nil {
		h.a.Fail(w, "Write failed: "+err.Error())
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/spaces/%s/files?path=%s", name, destDir), http.StatusSeeOther)
}

func (h *handler) spaceMkdir(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	dir := path.Clean(r.PostForm.Get("dir"))
	folderName := strings.TrimSpace(r.PostForm.Get("name"))
	if folderName == "" {
		h.a.Fail(w, "Folder name cannot be blank.")
		return
	}

	fn, nerr := entryName(folderName)
	full, perr := spaceFull(sp.Folder, path.Join(dir, fn))
	if nerr != nil || perr != nil {
		h.a.Fail(w, "Folder name: use a plain name without slashes.")
		return
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		h.a.Fail(w, "mkdir failed: "+err.Error())
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/spaces/%s/files?path=%s", name, dir), http.StatusSeeOther)
}

func (h *handler) spaceNewFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	dir := path.Clean(r.PostForm.Get("dir"))
	fileName := strings.TrimSpace(r.PostForm.Get("name"))
	if fileName == "" {
		h.a.Fail(w, "File name cannot be blank.")
		return
	}

	fn, nerr := entryName(fileName)
	full, perr := spaceFull(sp.Folder, path.Join(dir, fn))
	if nerr != nil || perr != nil {
		h.a.Fail(w, "File name: use a plain name without slashes.")
		return
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		h.a.Fail(w, "Create file failed: "+err.Error())
		return
	}
	f.Close()

	http.Redirect(w, r, fmt.Sprintf("/spaces/%s/files?path=%s", name, dir), http.StatusSeeOther)
}

func (h *handler) spaceRm(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sp, err := space.Load(h.a.Base, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	target := path.Clean(r.PostForm.Get("path"))
	full, perr := spaceFull(sp.Folder, target)
	if target == "/workspace" || target == "/" || perr != nil {
		h.a.Fail(w, "Cannot delete the workspace folder itself, or anything outside it.")
		return
	}
	if err := os.RemoveAll(full); err != nil {
		h.a.Fail(w, "delete failed: "+err.Error())
		return
	}

	dir := parentOf(target)
	http.Redirect(w, r, fmt.Sprintf("/spaces/%s/files?path=%s", name, dir), http.StatusSeeOther)
}

var _ = vminfo.Info{}
