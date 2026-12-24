package envs

import (
	"os"
	"path/filepath"

	"vmgen/internal/toolchain"
)

// UnusedTools are the installed versions in the shared store that no environment uses: an environment keeps the
// exact version of each tool it was made with (Pins). An environment with a tool but no pin for it (made before pins)
// keeps every version of that tool, as nothing says which one it uses.
func UnusedTools(installed []toolchain.ToolInfo, all []*Env) []toolchain.ToolInfo {
	keep := map[string]bool{}    // "name@version"
	keepAll := map[string]bool{} // name
	for _, e := range all {
		for _, spec := range e.Tools {
			if v := e.Pins[spec]; v != "" {
				keep[toolName(spec)+"@"+v] = true
			} else {
				keepAll[toolName(spec)] = true
			}
		}
	}
	var out []toolchain.ToolInfo
	for _, t := range installed {
		if !keep[t.Name+"@"+t.Version] && !keepAll[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// Layers are the folders where each environment keeps what it downloaded into the shared cache.
func Layers(base string, all []*Env) map[string]string {
	m := map[string]string{}
	for _, e := range all {
		m[e.Name] = e.CacheLayer(base)
	}
	return m
}

// EmptyFolder removes everything inside dir and keeps dir. Files made inside a layer by the machine's user are the
// host user's, so no special rights are needed.
func EmptyFolder(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
