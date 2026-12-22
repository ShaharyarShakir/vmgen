package envs

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Snapshots are qcow2 internal snapshots of an environment's own disk: what is installed in it, the home
// folder, /etc. The project folder lives on this computer and is not in them (use git for it), nor are the
// environment's settings (tools, ports, memory), which stay as they are now.
// A running machine is snapshotted through QMP after a sync inside, like pulling the plug at that moment
// with nothing unwritten; restoring needs the machine stopped.

var snapRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// ValidSnapName says whether s can name a snapshot.
func ValidSnapName(s string) bool { return snapRE.MatchString(s) }

// Snapshot is one entry of `qemu-img snapshot -l`.
type Snapshot struct {
	Name string
	Date time.Time
	Size int64 // bytes of machine state (0: disk only)
}

// Snapshots lists an environment's snapshots, oldest first. It works while the machine runs.
func Snapshots(base string, e *Env) ([]Snapshot, error) {
	// -U: read without taking QEMU's lock, so listing works while the machine runs
	out, err := exec.Command("qemu-img", "info", "-U", "--output=json", e.Disk(base)).Output()
	if err != nil {
		return nil, fmt.Errorf("qemu-img info: %w", err)
	}
	return parseSnapshots(out)
}

func parseSnapshots(js []byte) ([]Snapshot, error) {
	var info struct {
		Snapshots []struct {
			Name        string `json:"name"`
			DateSec     int64  `json:"date-sec"`
			VMStateSize int64  `json:"vm-state-size"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal(js, &info); err != nil {
		return nil, err
	}
	var list []Snapshot
	for _, s := range info.Snapshots {
		list = append(list, Snapshot{Name: s.Name, Date: time.Unix(s.DateSec, 0), Size: s.VMStateSize})
	}
	return list, nil
}

// HasSnapshot says whether the environment has a snapshot with this name.
func HasSnapshot(base string, e *Env, name string) (bool, error) {
	list, err := Snapshots(base, e)
	if err != nil {
		return false, err
	}
	for _, s := range list {
		if s.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// TakeSnapshot saves the disk as it is now under name ("" means the date and time).
func TakeSnapshot(base string, e *Env, name string) (string, error) {
	unlock, err := e.lockEnv(base, os.Stderr)
	if err != nil {
		return "", err
	}
	defer unlock()
	if name == "" {
		name = time.Now().Format("2006-01-02-150405")
	}
	if !ValidSnapName(name) {
		return "", fmt.Errorf("snapshot name: letters, digits, . _ -, up to 40, not %q", name)
	}
	if ok, err := HasSnapshot(base, e, name); err != nil {
		return "", err
	} else if ok {
		return "", fmt.Errorf("%s already has a snapshot %q", e.Name, name)
	}
	if e.PID(base) == 0 {
		return name, qemuImg("snapshot", "-c", name, e.Disk(base))
	}
	// write out what the machine holds in memory first, so the snapshot has it
	c := e.SSH(base, false, "sync")
	c.Stdin = nil
	if b, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("sync inside: %v: %s", err, b)
	}
	_, err = qmp(e.qmpSock(), "blockdev-snapshot-internal-sync", map[string]string{"device": "root", "name": name})
	return name, err
}

// RemoveSnapshot deletes one snapshot; it works while the machine runs.
func RemoveSnapshot(base string, e *Env, name string) error {
	unlock, err := e.lockEnv(base, os.Stderr)
	if err != nil {
		return err
	}
	defer unlock()
	if ok, err := HasSnapshot(base, e, name); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("%s has no snapshot %q (see: vmgen snaps %s)", e.Name, name, e.Name)
	}
	if e.PID(base) == 0 {
		return qemuImg("snapshot", "-d", name, e.Disk(base))
	}
	_, err = qmp(e.qmpSock(), "blockdev-snapshot-delete-internal-sync", map[string]string{"device": "root", "name": name})
	return err
}

// RestoreSnapshot puts the disk back to a snapshot. The machine must be stopped.
func RestoreSnapshot(base string, e *Env, name string) error {
	unlock, err := e.lockEnv(base, os.Stderr)
	if err != nil {
		return err
	}
	defer unlock()
	if e.PID(base) != 0 {
		return fmt.Errorf("%s is running; stop it first", e.Name)
	}
	if ok, err := HasSnapshot(base, e, name); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("%s has no snapshot %q (see: vmgen snaps %s)", e.Name, name, e.Name)
	}
	return qemuImg("snapshot", "-a", name, e.Disk(base))
}

func qemuImg(args ...string) error {
	if b, err := exec.Command("qemu-img", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img %s: %v: %s", args[0], err, strings.TrimSpace(string(b)))
	}
	return nil
}
