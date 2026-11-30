package hub

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/registry"
)

// A hub sees only the project folders it was given. Each is a share tagged "host", "host2", ...
// mounted at /mnt/host/<path below home>, so ~/code/app is /mnt/host/code/app in the hub. Hubs made
// earlier share the whole home folder at /mnt/host and map the same way.

var hostTagRe = regexp.MustCompile(`^host[0-9]*$`)

var hostDirRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// HostShares returns the shares that give a hub access to folders of this computer.
func HostShares(shares []registry.Share) []registry.Share {
	var out []registry.Share
	for _, s := range shares {
		if hostTagRe.MatchString(s.Tag) {
			out = append(out, s)
		}
	}
	return out
}

// HubPath says where the host folder p is inside the hub, and whether the hub can see it at all.
func HubPath(shares []registry.Share, p string) (string, bool) {
	p = filepath.Clean(p)
	for _, s := range HostShares(shares) {
		if underDir(p, s.HostPath) {
			rel := strings.TrimPrefix(p, strings.TrimSuffix(s.HostPath, "/"))
			return filepath.Join(s.GuestPath, rel), true
		}
	}
	return "", false
}

// ProjectShares turns the folders named by the user into hub shares. A folder must be below the home
// folder, with no hidden part (~/.ssh, ~/.config, ~/.vms) and not holding vmgen's own data.
func ProjectShares(home, base string, dirs []string) ([]registry.Share, error) {
	real := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	h, b := real(home), real(base)
	var out []registry.Share
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			return nil, err
		}
		r := real(abs)
		if r == h || !underDir(r, h) {
			return nil, fmt.Errorf("%s: pick a folder inside your home folder, not the home folder itself", d)
		}
		rel := strings.TrimPrefix(r, h+"/")
		if !hostDirRe.MatchString(rel) {
			return nil, fmt.Errorf("%s: use a folder path with letters, digits, . _ - only", d)
		}
		if strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
			return nil, fmt.Errorf("%s: hidden folders hold keys and settings and are not shared", d)
		}
		if underDir(b, r) || underDir(r, b) {
			return nil, fmt.Errorf("%s holds vmgen's own data (%s)", d, base)
		}
		for _, s := range out {
			if underDir(r, s.HostPath) || underDir(s.HostPath, r) {
				return nil, fmt.Errorf("%s and %s overlap", s.HostPath, r)
			}
		}
		tag := "host"
		if len(out) > 0 {
			tag = fmt.Sprintf("host%d", len(out)+1)
		}
		out = append(out, registry.Share{Tag: tag, HostPath: r, GuestPath: "/mnt/host/" + rel, Mode: "raw"})
	}
	return out, nil
}
