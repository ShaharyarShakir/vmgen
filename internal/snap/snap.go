// Package snap lists a VM's disk snapshots.
package snap

import (
	"path/filepath"
	"regexp"
	"strings"

	"vmgen/internal/runner"
)

// Snapshot is one named point in a disk's history.
type Snapshot struct {
	Tag  string `json:"tag"`
	Date string `json:"date"`
}

var dateRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// List returns the snapshots of VM name. It works while the VM runs (-U shares the file); older qemu-img builds are tried without it.
func List(r runner.Runner, base, name string) []Snapshot {
	disk := filepath.Join(base, name, "disk.qcow2")
	out, err := r.Output("qemu-img", "snapshot", "-l", "-U", disk)
	if err != nil {
		out, err = r.Output("qemu-img", "snapshot", "-l", disk)
		if err != nil {
			return nil
		}
	}
	var res []Snapshot
	for i, line := range strings.Split(out, "\n") {
		if i < 2 {
			continue
		}
		f := strings.Fields(line)
		for j := 2; j < len(f)-1; j++ {
			if dateRE.MatchString(f[j]) {
				res = append(res, Snapshot{Tag: f[1], Date: f[j] + " " + f[j+1]})
				break
			}
		}
	}
	return res
}
