package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/space"
)

var (
	spaceToolRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+#._/@-]{0,40}$`)
	spaceExtRe  = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9._-]+$`)
	spacePortRe = regexp.MustCompile(`^[0-9]{1,5}$`)
	spaceDispRe = regexp.MustCompile(`^[a-z0-9]+$`)
)

// underDir reports whether p is dir itself or inside it ("/home/ab" is not inside "/home/a").
func underDir(p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// validateSpaceNew checks every free-form value of "space new" before any of it reaches a script that
// runs as root in the machine (the editor script, the extension installs, the port in a unit file).
func validateSpaceNew(port, tools, exts, svcs, ports, disp, user string) error {
	if port != "" && !spacePortRe.MatchString(port) {
		return fmt.Errorf("bad --port '%s' (a number)", port)
	}
	for _, t := range strings.Fields(tools) {
		if !spaceToolRe.MatchString(t) {
			return fmt.Errorf("bad toolchain name '%s'", t)
		}
	}
	for _, x := range strings.Fields(exts) {
		if !spaceExtRe.MatchString(x) {
			return fmt.Errorf("bad extension id '%s' (publisher.name)", x)
		}
	}
	for _, s := range strings.Fields(svcs) {
		ok := false
		for _, k := range space.SvcList {
			ok = ok || k == s
		}
		if !ok {
			return fmt.Errorf("unknown service '%s' (%s)", s, strings.Join(space.SvcList, ", "))
		}
	}
	for _, p := range strings.Fields(ports) {
		if !spacePortRe.MatchString(p) {
			return fmt.Errorf("bad port '%s'", p)
		}
	}
	if disp != "" && !spaceDispRe.MatchString(disp) {
		return fmt.Errorf("bad --display '%s'", disp)
	}
	if user != "" && !usernameRegex.MatchString(user) {
		return fmt.Errorf("your $USER ('%s') is not a valid Linux user name", user)
	}
	return nil
}

// privateDirs are folders under the home folder that hold keys or credentials.
var privateDirs = []string{".ssh", ".gnupg", ".aws", ".kube", ".docker", ".config", ".password-store", ".local/share/keyrings"}

// checkProjectFolder refuses a project folder that would hand a space your keys: the home folder (or above),
// a folder with credentials or the VM folder, anything inside one, or anything that contains one. Symlinks are
// followed first.
func checkProjectFolder(home, base, folder string) error {
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	h, f := resolve(home), resolve(folder)
	if underDir(h, f) {
		return fmt.Errorf("%s contains your whole home folder: pick a project folder", folder)
	}
	private := []string{resolve(base)}
	for _, d := range privateDirs {
		private = append(private, resolve(filepath.Join(h, d)))
	}
	for _, p := range private {
		if underDir(f, p) || underDir(p, f) {
			return fmt.Errorf("%s would expose %s to the space: pick another project folder", folder, p)
		}
	}
	return nil
}

func currentUser() string { return os.Getenv("USER") } // raw on purpose: validateSpaceNew reports a bad one

var spaceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,24}$`)

func spaceNameOK(n string) bool { return spaceNameRe.MatchString(n) }
