// Package hostdeps knows where vmgen keeps programs it downloads itself (mise, when it is not installed).
package hostdeps

import (
	"os"
	"path/filepath"
)

// ToolsDir is where vmgen keeps programs it fetched itself.
func ToolsDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "vmgen", "tools")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share", "vmgen", "tools")
}

// AddToolsToPath puts vmgen's own tools directory first on PATH when it exists.
func AddToolsToPath() {
	bin := filepath.Join(ToolsDir(), "bin")
	if st, err := os.Stat(bin); err == nil && st.IsDir() {
		os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	}
}
