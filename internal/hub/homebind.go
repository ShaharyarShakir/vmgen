package hub

import (
	"fmt"
	"strings"

	"vmgen/internal/ui"
)

// dropHomeBindScript removes the whole-home bind from a machine's .nspawn file, stopping the machine so the
// next start comes up without it. Spaces made before they stopped getting that bind still have the line.
// VMGEN_NSPAWN_DIR overrides /etc/systemd/nspawn (tests).
func dropHomeBindScript(machine string) string {
	return `set -eu
f="${VMGEN_NSPAWN_DIR:-/etc/systemd/nspawn}/` + machine + `.nspawn"
grep -qx 'Bind=/mnt/host' "$f" 2>/dev/null || exit 0
sed -i '\|^Bind=/mnt/host$|d' "$f"
machinectl poweroff ` + machine + ` >/dev/null 2>&1 || true
for i in $(seq 1 40); do machinectl show ` + machine + ` >/dev/null 2>&1 || break; sleep 0.5; done
echo VMGEN:HOMEBIND=REMOVED
`
}

// DropHomeBind makes sure a space's machine cannot see the whole home folder.
func DropHomeBind(base, hubName, machine string) error {
	if !machineNameRe.MatchString(machine) {
		return fmt.Errorf("bad machine name %q", machine)
	}
	c, err := hubSudoFunc(base, hubName, false, "bash", "-c", dropHomeBindScript(machine))
	if err != nil {
		return err
	}
	out, err := c.Output()
	if err != nil {
		return fmt.Errorf("could not check the shared folders of %s: %w", machine, err)
	}
	if strings.Contains(string(out), "VMGEN:HOMEBIND=REMOVED") {
		ui.Info("%s no longer sees your whole home folder (only its project folder)", machine)
	}
	return nil
}
