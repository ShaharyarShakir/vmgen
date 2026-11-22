package space

import (
	"fmt"
	"regexp"

	"vmgen/internal/sh"
)

// Scripts for the hub (run as root with "bash -s") that snapshot, restore and prepare the data folder of a
// space's service. They rely on "cp --reflink=auto": instant and nearly free on the btrfs data disk, a plain
// copy elsewhere. The folder layout inside the hub:
//
//	.vmgen/svc/SPACE/SERVICE                  the live data folder, mounted into the container
//	.vmgen/svc-snaps/SPACE/SERVICE/TAG        snapshots
//	.vmgen/svc-templates/KEY/{data,.ok}       a ready-made data folder, copied instead of running initdb
//
// VMGEN_SVC_ROOT overrides ".vmgen" for tests.

var (
	tagRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,40}$`)
	spaceRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,24}$`)
	svcRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,20}$`)
	keyRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,30}$`)
	ctrRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,80}$`)
)

// ValidTag reports whether s can name a snapshot.
func ValidTag(s string) bool { return tagRe.MatchString(s) }

const svcPre = `set -euo pipefail
R=${VMGEN_SVC_ROOT:-/var/lib/machines/.vmgen}
`

func svcArgs(space, svc, tag string) error {
	if !spaceRe.MatchString(space) {
		return fmt.Errorf("bad space name %q", space)
	}
	if !svcRe.MatchString(svc) {
		return fmt.Errorf("bad service name %q", svc)
	}
	if tag != "" && !tagRe.MatchString(tag) {
		return fmt.Errorf("bad snapshot name %q (letters, digits, . _ -)", tag)
	}
	return nil
}

// stopStart is a shell fragment: stop the container (when it runs) and start it again on exit, even on failure.
func stopStart(engine, ctr string) string {
	return fmt.Sprintf(`E=%s
C=%s
was=false
if [ "$($E inspect -f '{{.State.Running}}' "$C" 2>/dev/null || echo false)" = true ]; then was=true; $E stop -t 30 "$C" >/dev/null; fi
trap '[ "$was" = true ] && $E start "$C" >/dev/null 2>&1 || true' EXIT
`, sh.Quote(engine), sh.Quote(ctr))
}

// SnapshotScript copies the data folder of a service to a snapshot. The container is stopped for the copy
// (a consistent copy) and started again afterwards. It prints VMGEN:SNAP=OK.
func SnapshotScript(engine, ctr, space, svc, tag string) (string, error) {
	if err := svcArgs(space, svc, tag); err != nil {
		return "", err
	}
	if tag == "" || !ctrRe.MatchString(ctr) {
		return "", fmt.Errorf("bad snapshot or container name")
	}
	return svcPre + fmt.Sprintf(`D=$R/svc/%[1]s/%[2]s
S=$R/svc-snaps/%[1]s/%[2]s/%[3]s
[ -d "$D" ] || { echo "no data folder for %[2]s in %[1]s" >&2; exit 1; }
[ ! -e "$S" ] || { echo "snapshot %[3]s already exists" >&2; exit 1; }
mkdir -p "$(dirname "$S")"
`, space, svc, tag) + stopStart(engine, ctr) + `T="$S.tmp.$$"
trap 'rm -rf "$T"; [ "$was" = true ] && $E start "$C" >/dev/null 2>&1 || true' EXIT
cp -a --reflink=auto "$D" "$T"
mv -T "$T" "$S"
echo VMGEN:SNAP=OK
`, nil
}

// RestoreScript puts a snapshot back as the live data folder. The old data is removed only after the copy
// worked; a failure leaves the live data as it was.
func RestoreScript(engine, ctr, space, svc, tag string) (string, error) {
	if err := svcArgs(space, svc, tag); err != nil {
		return "", err
	}
	if tag == "" || !ctrRe.MatchString(ctr) {
		return "", fmt.Errorf("bad snapshot or container name")
	}
	return svcPre + fmt.Sprintf(`D=$R/svc/%[1]s/%[2]s
S=$R/svc-snaps/%[1]s/%[2]s/%[3]s
[ -d "$S" ] || { echo "no snapshot %[3]s of %[2]s in %[1]s" >&2; exit 1; }
`, space, svc, tag) + stopStart(engine, ctr) + `T="$D.restore.$$"
trap 'rm -rf "$T"; [ "$was" = true ] && $E start "$C" >/dev/null 2>&1 || true' EXIT
mkdir -p "$(dirname "$D")"
cp -a --reflink=auto "$S" "$T"
if [ -e "$D" ]; then mv -T "$D" "$D.old.$$"; fi
mv -T "$T" "$D"
rm -rf "$D.old.$$"
echo VMGEN:RESTORED=OK
`, nil
}

// ListSnapshotsScript prints one snapshot name per line, oldest first.
func ListSnapshotsScript(space, svc string) (string, error) {
	if err := svcArgs(space, svc, ""); err != nil {
		return "", err
	}
	return svcPre + fmt.Sprintf(`ls -1tr "$R/svc-snaps/%s/%s" 2>/dev/null || true
`, space, svc), nil
}

// RemoveSnapshotScript deletes one snapshot.
func RemoveSnapshotScript(space, svc, tag string) (string, error) {
	if err := svcArgs(space, svc, tag); err != nil || tag == "" {
		return "", fmt.Errorf("bad snapshot")
	}
	return svcPre + fmt.Sprintf(`rm -rf "$R/svc-snaps/%s/%s/%s"
`, space, svc, tag), nil
}

// TemplateScript makes (once) a ready-made, initialised data folder for an image: it runs the image on an
// empty folder, waits until it is ready, stops it and keeps the folder. TemplateSeedScript then copies it
// into a space's data folder, so the service starts without running initdb. Prints VMGEN:TEMPLATE=BUILT or =REUSED.
func TemplateScript(engine, key, image, vol string, runArgs, ready []string) (string, error) {
	if !keyRe.MatchString(key) || image == "" {
		return "", fmt.Errorf("bad template")
	}
	q := func(l []string) string {
		s := ""
		for _, w := range l {
			s += " " + sh.Quote(w)
		}
		return s
	}
	return svcPre + fmt.Sprintf(`E=%[1]s
T=$R/svc-templates/%[2]s
if [ -f "$T/.ok" ]; then echo VMGEN:TEMPLATE=REUSED; exit 0; fi
mkdir -p "$R/svc-templates"
W="$T.tmp.$$"
C="vmgen-template-$$"
trap '$E rm -f "$C" >/dev/null 2>&1 || true; rm -rf "$W"' EXIT
mkdir -p "$W/data"
$E run -d --name "$C" -v "$W/data:%[3]s:Z"%[4]s %[5]s >/dev/null
for i in $(seq 1 120); do $E exec "$C"%[6]s >/dev/null 2>&1 && break; sleep 1; [ "$i" = 120 ] && { echo "the service did not become ready" >&2; exit 1; }; done
$E stop -t 30 "$C" >/dev/null
$E rm -f "$C" >/dev/null
touch "$W/.ok"
rm -rf "$T"
mv -T "$W" "$T"
echo VMGEN:TEMPLATE=BUILT
`, sh.Quote(engine), key, vol, q(runArgs), sh.Quote(image), q(ready)), nil
}

// TemplateSeedScript copies a template into an empty service data folder. It prints VMGEN:SEED=USED when it
// did, and SEED=NONE when there is no template or the folder already has data (nothing is overwritten).
func TemplateSeedScript(space, svc, key string) (string, error) {
	if err := svcArgs(space, svc, ""); err != nil || !keyRe.MatchString(key) {
		return "", fmt.Errorf("bad seed")
	}
	return svcPre + fmt.Sprintf(`D=$R/svc/%[1]s/%[2]s
T=$R/svc-templates/%[3]s
if [ -f "$T/.ok" ] && { [ ! -d "$D" ] || [ -z "$(ls -A "$D" 2>/dev/null)" ]; }; then
  mkdir -p "$(dirname "$D")"
  rm -rf "$D"
  cp -a --reflink=auto "$T/data" "$D"
  echo VMGEN:SEED=USED
else
  mkdir -p "$D"
  echo VMGEN:SEED=NONE
fi
`, space, svc, key), nil
}
