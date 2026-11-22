package hub

import (
	"fmt"
	"regexp"
)

// Snapshots of a whole machine (a space): a reflink copy of /var/lib/machines/NAME into
// /var/lib/machines/.vmgen/snaps/NAME/TAG. On the btrfs data disk that is instant and costs almost nothing;
// elsewhere it is a full copy. The machine is stopped for the copy and started again if it was running.
// VMGEN_MACHINES overrides /var/lib/machines (tests).

var snapTagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,40}$`)

// ValidSnapTag reports whether s can name a snapshot.
func ValidSnapTag(s string) bool { return snapTagRe.MatchString(s) }

const snapPre = `set -euo pipefail
M=${VMGEN_MACHINES:-/var/lib/machines}
`

// stopMachine is a shell fragment: power the machine off and wait, and start it again on exit if it ran.
func stopMachine(name string) string {
	return fmt.Sprintf(`N=%s
was=false
if [ "$(machinectl show -p State --value "$N" 2>/dev/null || true)" = running ]; then
  was=true
  machinectl poweroff "$N" >/dev/null 2>&1 || true
  for i in $(seq 1 60); do [ "$(machinectl show -p State --value "$N" 2>/dev/null || true)" = running ] || break; sleep 1; done
  if [ "$(machinectl show -p State --value "$N" 2>/dev/null || true)" = running ]; then machinectl terminate "$N" >/dev/null 2>&1 || true; sleep 2; fi
fi
`, name)
}

func snapCheck(machine, tag string) error {
	if !machineNameRe.MatchString(machine) {
		return fmt.Errorf("bad machine name %q", machine)
	}
	if tag != "" && !snapTagRe.MatchString(tag) {
		return fmt.Errorf("bad snapshot name %q (letters, digits, . _ -)", tag)
	}
	return nil
}

// SnapshotMachineScript makes the snapshot. It prints VMGEN:SNAP=OK.
func SnapshotMachineScript(machine, tag string) (string, error) {
	if err := snapCheck(machine, tag); err != nil || tag == "" {
		return "", fmt.Errorf("bad snapshot request")
	}
	return snapPre + fmt.Sprintf(`D=$M/%[1]s
S=$M/.vmgen/snaps/%[1]s/%[2]s
[ -d "$D" ] || { echo "no machine %[1]s" >&2; exit 1; }
[ ! -e "$S" ] || { echo "snapshot %[2]s already exists" >&2; exit 1; }
mkdir -p "$(dirname "$S")"
`, machine, tag) + stopMachine(machine) + `T="$S.tmp.$$"
trap 'rm -rf "$T"; [ "$was" = true ] && machinectl start "$N" >/dev/null 2>&1 || true' EXIT
cp -a --reflink=auto "$D" "$T"
mv -T "$T" "$S"
echo VMGEN:SNAP=OK
`, nil
}

// RollbackMachineScript puts a snapshot back as the machine. The current machine is kept aside until the
// copy worked, so a failure leaves it as it was. It prints VMGEN:ROLLBACK=OK.
func RollbackMachineScript(machine, tag string) (string, error) {
	if err := snapCheck(machine, tag); err != nil || tag == "" {
		return "", fmt.Errorf("bad rollback request")
	}
	return snapPre + fmt.Sprintf(`D=$M/%[1]s
S=$M/.vmgen/snaps/%[1]s/%[2]s
[ -d "$S" ] || { echo "no snapshot %[2]s of %[1]s" >&2; exit 1; }
`, machine, tag) + stopMachine(machine) + `T="$D.rollback.$$"
trap 'rm -rf "$T"; [ "$was" = true ] && machinectl start "$N" >/dev/null 2>&1 || true' EXIT
cp -a --reflink=auto "$S" "$T"
if [ -e "$D" ]; then mv -T "$D" "$D.old.$$"; fi
mv -T "$T" "$D"
rm -rf "$D.old.$$"
echo VMGEN:ROLLBACK=OK
`, nil
}

// ListMachineSnapshotsScript prints one snapshot name per line, oldest first.
func ListMachineSnapshotsScript(machine string) (string, error) {
	if err := snapCheck(machine, ""); err != nil {
		return "", err
	}
	return snapPre + fmt.Sprintf("ls -1tr \"$M/.vmgen/snaps/%s\" 2>/dev/null || true\n", machine), nil
}

// RemoveMachineSnapshotScript deletes one snapshot.
func RemoveMachineSnapshotScript(machine, tag string) (string, error) {
	if err := snapCheck(machine, tag); err != nil || tag == "" {
		return "", fmt.Errorf("bad snapshot")
	}
	return snapPre + fmt.Sprintf("rm -rf \"$M/.vmgen/snaps/%s/%s\"\n", machine, tag), nil
}
