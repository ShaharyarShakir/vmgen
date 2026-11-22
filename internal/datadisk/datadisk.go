// Package datadisk holds the script that prepares a hub VM's data disk (btrfs on /var/lib/machines) and the one that grows it.
package datadisk

import "fmt"

// Label is the file system label of a hub's data disk. A disk that has it is never formatted again.
const Label = "vmgen-data"

// Dev is where the hub VM sees its data disk (the qcow2 is attached with serial=vmgendata).
const Dev = "/dev/disk/by-id/virtio-vmgendata"

// Script prepares the hub's data disk as btrfs (zstd) mounted on mp (/var/lib/machines), so
// "cp --reflink" of a base machine is instant. It runs from cloud-init's runcmd, after the packages
// (btrfs-progs) are installed. Rules it keeps:
//   - a disk that already carries the vmgen-data label is mounted, never formatted;
//   - a disk with some other file system is left alone (exit 1), never formatted;
//   - only an empty disk is formatted: btrfs, or ext4 when mkfs.btrfs is missing or fails;
//   - the fstab line is replaced, so a reboot mounts it again, and nofail keeps the hub bootable;
//   - /var/lib/machines/.vmgen is created only after the mount (before it, it would sit on the system disk).
func Script(mp string) string {
	return fmt.Sprintf(`#!/bin/bash
# vmgen: prepare the hub's data disk on %[1]s (btrfs + zstd; ext4 only as a fallback)
set -u
DEV=${VMGEN_DATA_DEV:-%[2]s}
FSTAB=${VMGEN_FSTAB:-/etc/fstab}
ISBLK=-b; [ -n "${VMGEN_DD_TEST:-}" ] && ISBLK=-e # tests use a plain file as the disk
MP=%[1]s
LABEL=%[3]s
for i in $(seq 1 60); do [ $ISBLK "$DEV" ] && break; sleep 1; done
if [ ! $ISBLK "$DEV" ]; then
  echo "vmgen: no data disk at $DEV; machines stay on the system disk" >&2
  mkdir -p "$MP/.vmgen"
  exit 0
fi
TYPE=$(blkid -o value -s TYPE "$DEV" 2>/dev/null || true)
HAVE=$(blkid -o value -s LABEL "$DEV" 2>/dev/null || true)
if [ -z "$TYPE" ]; then
  if command -v mkfs.btrfs >/dev/null 2>&1 && mkfs.btrfs -q -L "$LABEL" "$DEV"; then
    TYPE=btrfs
  elif mkfs.ext4 -q -L "$LABEL" "$DEV"; then
    TYPE=ext4
  else
    echo "vmgen: could not format $DEV" >&2; exit 1
  fi
elif [ "$HAVE" != "$LABEL" ]; then
  echo "vmgen: $DEV holds a $TYPE file system that is not ours (label '$HAVE'); not touching it" >&2
  exit 1
fi
case "$TYPE" in
  btrfs) OPTS=compress=zstd:1,noatime,nofail ;;
  *) OPTS=defaults,noatime,nofail ;;
esac
sed -i '\|[[:space:]]'"$MP"'[[:space:]]|d' "$FSTAB"
echo "LABEL=$LABEL $MP $TYPE $OPTS 0 0" >> "$FSTAB"
mkdir -p "$MP"
systemctl daemon-reload 2>/dev/null || true
# something else (for example systemd's machines.raw loop) may already be mounted there
if mountpoint -q "$MP" && [ "$(findmnt -no SOURCE "$MP")" != "$(readlink -f "$DEV")" ]; then umount "$MP" || true; fi
mountpoint -q "$MP" || mount "$MP" || { echo "vmgen: could not mount $MP" >&2; exit 1; }
command -v restorecon >/dev/null 2>&1 && restorecon -R "$MP" 2>/dev/null || true
mkdir -p "$MP/.vmgen"
echo "vmgen: data disk ready on $MP ($TYPE)"
`, mp, Dev, Label)
}

// GrowScript makes the file system fill the disk after it was resized from the host.
func GrowScript() string {
	return fmt.Sprintf(`T=$(blkid -o value -s TYPE %[1]s 2>/dev/null)
case "$T" in
  btrfs) M=$(findmnt -no TARGET -S LABEL=%[2]s | head -n1); [ -n "$M" ] && btrfs filesystem resize max "$M" >/dev/null 2>&1 ;;
  ext4) resize2fs %[1]s >/dev/null 2>&1 ;;
esac
true`, Dev, Label)
}
