// Package registry knows where vmgen keeps its files.
package registry

import (
	"os"
	"path/filepath"
)

// Base is vmgen's folder: $VMGEN_HOME, default ~/.vms (or ~/vms when only that exists).
func Base() string {
	if v := os.Getenv("VMGEN_HOME"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	dotVms := filepath.Join(h, ".vms")
	if _, err := os.Stat(dotVms); err == nil {
		return dotVms
	}
	plainVms := filepath.Join(h, "vms")
	if _, err := os.Stat(plainVms); err == nil {
		return plainVms
	}
	return dotVms
}
