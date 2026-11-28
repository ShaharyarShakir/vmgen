package space

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"vmgen/internal/registry"
	"vmgen/internal/vmrun"
)

// Every call into a hub used to open its own ssh connection (key exchange, auth: 0.2 to 0.5 s each), and
// "space new" makes a dozen of them plus a polling loop. With a multiplexed master connection (ControlPath)
// the later calls reuse one authenticated connection and cost a few milliseconds.
//
// The master is started once, detached, with its input and output on /dev/null. That matters: a master
// that inherits the caller's pipes keeps them open and makes cmd.Output() wait until the master exits.
// If the master cannot be started (or VMGEN_NO_MUX=1), calls simply open their own connection as before.

var (
	ensureMasterFunc = ensureMaster
	muxChecked       sync.Map // control path -> time of the last successful check
)

const muxRecheck = 20 * time.Second

func controlPath(port string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if st, err := os.Stat(dir); dir == "" || err != nil || !st.IsDir() {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "vmgen-cm-"+port) // unix socket paths are limited to about 107 bytes
}

// muxArgs returns the ssh options that reuse the hub's master connection, or nil when there is none.
func muxArgs(m *registry.Meta) []string {
	if os.Getenv("VMGEN_NO_MUX") != "" {
		return nil
	}
	cp := controlPath(m.Port)
	if t, ok := muxChecked.Load(cp); !ok || time.Since(t.(time.Time)) > muxRecheck {
		if !ensureMasterFunc(m, cp) {
			return nil
		}
		muxChecked.Store(cp, time.Now())
	}
	return []string{"-o", "ControlPath=" + cp, "-o", "ControlMaster=no"}
}

func ensureMaster(m *registry.Meta, cp string) bool {
	target := m.VMUser + "@localhost"
	if exec.Command("ssh", "-S", cp, "-O", "check", target).Run() == nil {
		return true
	}
	_ = os.Remove(cp) // a leftover socket of a master that is gone
	args := []string{"-a", "-fN", "-M", "-S", cp, "-o", "ControlPersist=300", "-p", m.Port, "-i", m.KeyPath()}
	args = append(args, vmrun.SSHOpts...)
	args = append(args, "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", target)
	return exec.Command("ssh", args...).Run() == nil // stdin, stdout and stderr are /dev/null
}
