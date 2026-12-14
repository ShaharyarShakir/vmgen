// Package hostdeps knows where vmgen keeps programs it downloads itself (mise, when it is not installed).
package hostdeps

import (
	"os"
	"path/filepath"
	"strings"
)

// ToolsDir is where vmgen keeps programs it fetched itself.
func ToolsDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "vmgen", "tools")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share", "vmgen", "tools")
}

// systemDirs are where distributions put programs that are not on a user's PATH: virtiofsd (libexec on
// Debian, Ubuntu and Fedora; lib on Arch) and sfdisk (sbin on Debian).
var systemDirs = []string{"/usr/libexec", "/usr/lib", "/usr/sbin", "/sbin"}

// AddSystemDirs puts them last on PATH, so anything found earlier still wins.
func AddSystemDirs() {
	os.Setenv("PATH", strings.Join(append([]string{os.Getenv("PATH")}, systemDirs...), string(os.PathListSeparator)))
}

// AddToolsToPath puts vmgen's own tools directory first on PATH when it exists.
func AddToolsToPath() {
	bin := filepath.Join(ToolsDir(), "bin")
	if st, err := os.Stat(bin); err == nil && st.IsDir() {
		os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	}
}
