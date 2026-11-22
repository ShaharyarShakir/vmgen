package app

import (
	"net/http"
	"regexp"
	"strings"

	"vmgen/internal/jobs"
)

// What the web forms may contain. Every value that reaches a vmgen command line is checked against one of these first, and
// none of them can start with a dash (so a value can never be read as an option).
var (
	SizeRE    = regexp.MustCompile(`^[1-9][0-9]{0,5}[MGT]?$`)
	RAMRE     = regexp.MustCompile(`^[1-9][0-9]{0,5}[MG]$`)
	CPURE     = regexp.MustCompile(`^[1-9][0-9]?$`)
	DistroRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,50}(:[A-Za-z0-9._-]{1,30})?$`)
	ImageRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,200}$`)
	ForwardRE = regexp.MustCompile(`^[0-9]{1,5}:[0-9]{1,5}$`)
	PortRE    = regexp.MustCompile(`^[0-9]{1,5}$`)
	ToolRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]{0,30}$`)
	MinutesRE = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)
	PackageRE = regexp.MustCompile(`^[A-Za-z0-9+._ -]{1,300}$`)
	TagRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,60}$`)
	// BackupRE is a backup folder name: NAME-YYYYMMDD-HHMMSS.
	BackupRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}-[0-9]{8}-[0-9]{6}$`)
)

// Valid says whether s is an acceptable resource name (VM, workspace, hub, machine, box, container, cluster).
func Valid(s string) bool { return NameRE.MatchString(s) }

// Form reads the posted form and returns a trimmed value getter.
func Form(r *http.Request) (func(key string) string, error) {
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	return func(k string) string { return strings.TrimSpace(r.PostForm.Get(k)) }, nil
}

// Start runs a vmgen command as a background job unless the resource is already busy. key identifies the resource (a VM name, or
// "space:NAME", "hub:NAME"...). It returns the toast to show: a message, whether it is an error, and the job (for its link).
func (a *App) Start(label, key string, args ...string) (jobs.Job, string, bool) {
	if a.Jobs.Busy(key) {
		return jobs.Job{}, label + ": " + keyName(key) + " is busy with another action", true
	}
	j := a.Jobs.Start(label, key, args...)
	return j, label + ": started", false
}

func keyName(key string) string {
	if i := strings.LastIndex(key, ":"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// Fail answers a form that was refused: 422 so the page keeps its dialog open, and the toast explains why.
func (a *App) Fail(w http.ResponseWriter, msg string) {
	w.WriteHeader(http.StatusUnprocessableEntity)
	a.View.Partial(w, "toast", Toast{Msg: msg, Bad: true})
}

// Started answers an accepted action: the refreshed fragment is written by the caller first, then this adds the toast.
func (a *App) Started(w http.ResponseWriter, j jobs.Job, msg string, bad bool) {
	t := Toast{Msg: msg, Bad: bad}
	if j.ID != "" {
		t.Href = "/jobs/" + j.ID
	}
	a.View.Partial(w, "toast", t)
}
