package envs

// Scripts and units that go into the base disk. Every machine boots Debian's own systemd; vmgen-boot
// applies the environment's settings from the "vmgen" share before ssh starts.

// basePackages are installed once into the base disk. The two terminfo packages are for the TERM that ssh
// brings along (xterm-kitty and others); without it clear fails and the shell scrolls long lines sideways.
const basePackages = "build-essential pkg-config libssl-dev libudev-dev git curl ca-certificates sudo xz-utils unzip bzip2 openssh-server less procps file nano kitty-terminfo ncurses-term"

// setupScript runs once, from PID 1's shell, inside the official Debian image while the base is built.
// Its arguments are USER, UID and GID, already checked on this computer.
const setupScript = `set -euo pipefail
U=$1 UID_=$2 GID_=$3
export PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/root DEBIAN_FRONTEND=noninteractive
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev 2>/dev/null || true
mkdir -p /dev/pts; mount -t devpts devpts /dev/pts; mount -t tmpfs tmpfs /tmp; mount -t tmpfs tmpfs /run
echo "vmgen: growing the root filesystem"
resize2fs /dev/vda1 >/dev/null 2>&1
ip link set lo up; ip link set eth0 up; ip addr add 10.0.2.15/24 dev eth0; ip route add default via 10.0.2.2
rm -f /etc/resolv.conf; echo "nameserver 10.0.2.3" > /etc/resolv.conf
echo "vmgen: installing the base packages"
apt-get update -q
apt-get install -y -q --no-install-recommends ` + basePackages + `
echo "vmgen: adding user $U"
getent group "$GID_" >/dev/null || groupadd -g "$GID_" "$U"
useradd -m -u "$UID_" -g "$GID_" -s /bin/bash "$U"
echo "$U ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/90-vmgen; chmod 440 /etc/sudoers.d/90-vmgen
install -m 755 /mnt/setup/vmgen-boot /mnt/setup/vmgen-idle /mnt/setup/vmgen-packages /usr/local/sbin/
install -m 644 /mnt/setup/vmgen-boot.service /mnt/setup/vmgen-idle.service /etc/systemd/system/
mkdir -p /mnt/vmgen /opt/vmgen-tools /var/cache/vmgen /var/lib/vmgen
# vmgen starts the kernel itself; waiting for the EFI partition cost 0.7 s per boot
sed -i '\| /boot/efi |d' /etc/fstab
cat >> /etc/fstab <<'FSTAB'
vmgen /mnt/vmgen virtiofs ro,nofail 0 0
tools /opt/vmgen-tools virtiofs ro,nofail 0 0
cache /var/cache/vmgen virtiofs rw,nofail 0 0
FSTAB
printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin no\nPrintMotd no\nPrintLastLog no\nHostKey /etc/ssh/ssh_host_ed25519_key\n' > /etc/ssh/sshd_config.d/vmgen.conf
: > /etc/motd; rm -f /etc/update-motd.d/*
rm -f /etc/ssh/ssh_host_*
# QEMU inside may use KVM (where this computer allows it) without joining a group: the machine has one user
echo 'KERNEL=="kvm", MODE="0666"' > /etc/udev/rules.d/99-vmgen-kvm.rules
systemctl enable vmgen-boot.service vmgen-idle.service ssh.service
systemctl mask systemd-firstboot.service apt-daily.timer apt-daily-upgrade.timer man-db.timer e2scrub_all.timer getty@tty1.service
# not needed in a development machine, and on the way to ssh at boot (systemd-binfmt alone took 1 s)
systemctl mask systemd-binfmt.service proc-sys-fs-binfmt_misc.automount proc-sys-fs-binfmt_misc.mount \
  grub-common.service sshd-keygen.service e2scrub_reap.service unattended-upgrades.service systemd-pstore.service \
  systemd-growfs-root.service systemd-networkd-wait-online.service apt-listchanges.timer dpkg-db-backup.timer
: > /etc/machine-id
apt-get clean; rm -rf /var/lib/apt/lists/*
sync
echo "vmgen: base ready"
`

// bootScript applies the environment's settings. /mnt/vmgen holds env.conf, authorized_keys,
// environment, profile.sh and packages, written by vmgen on this computer.
const bootScript = `#!/usr/bin/env bash
set -u
C=/mnt/vmgen
# all of them before ssh answers: systemd mounts them about half a second later, and a command that came first
# found no tools
for m in $C /opt/vmgen-tools /var/cache/vmgen; do mountpoint -q $m || mount $m; done
. $C/env.conf
hostname "$NAME"; echo "$NAME" > /etc/hostname
grep -q " $NAME\$" /etc/hosts || echo "127.0.1.1 $NAME" >> /etc/hosts
rm -f /etc/resolv.conf; echo "nameserver 10.0.2.3" > /etc/resolv.conf
# one host key, made on the first boot (ssh-keygen -A would also make a slow RSA key)
K=/etc/ssh/ssh_host_ed25519_key
[ -s $K ] || ssh-keygen -q -t ed25519 -N '' -f $K
H=$(getent passwd "$VMUSER" | cut -d: -f6)
install -d -m 700 -o "$VMUSER" "$H/.ssh"
install -m 600 -o "$VMUSER" $C/authorized_keys "$H/.ssh/authorized_keys"
install -m 644 $C/environment /etc/environment
install -m 644 $C/profile.sh /etc/profile.d/vmgen.sh
case $PROJECT in
  "$H"/*) runuser -u "$VMUSER" -- mkdir -p "$PROJECT" ;;
  *) mkdir -p "$PROJECT" ;;
esac
mountpoint -q "$PROJECT" || mount -t virtiofs project "$PROJECT"
ln -sfn "$PROJECT" /workspace
if mountpoint -q /var/cache/vmgen; then
  install -d -m 777 /var/cache/vmgen/apt /var/cache/vmgen/npm /var/cache/vmgen/cargo
  # files in the shared cache belong to you on this computer, so apt cannot hand them to _apt or root
  printf 'Dir::Cache::archives "/var/cache/vmgen/apt";\nAPT::Sandbox::User "root";\n' > /etc/apt/apt.conf.d/90vmgen
fi
echo "$IDLE" > /run/vmgen-idle
`

// packagesScript installs the environment's extra Debian packages when the list changed.
const packagesScript = `#!/usr/bin/env bash
set -euo pipefail
want=$(cat /mnt/vmgen/packages 2>/dev/null || true)
have=$(cat /var/lib/vmgen/packages 2>/dev/null || true)
[ -n "$want" ] && [ "$want" != "$have" ] || exit 0
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y -q --no-install-recommends $want 2>&1 | grep -v '^W: chown to root:root'
echo "$want" > /var/lib/vmgen/packages
`

// idleScript powers the machine off after the set minutes without logins or open connections.
const idleScript = `#!/usr/bin/env bash
# Every 30 s: give memory back after a busy spell, and power off after the set idle minutes.
idle=0 busy=0 quiet=0
# connections from outside, without vmgen's own helper. Only its port says which that is: the address it comes from
# depends on this computer's network.
outside() {
  local helper
  helper=$(cat /tmp/vmgen-helper 2>/dev/null)
  ss -Htn state established | grep -v ' 127\.0\.0\.1:' | grep -Evc ":${helper:-none} *$"
}
if [ "${1:-}" = outside ]; then outside; exit 0; fi # vmgen doctor asks
R=/sys/module/page_reporting/parameters/page_reporting_order
giveback() {
  # A build leaves page cache and scattered free pages; free page reporting hands only whole free
  # blocks back to the host. Drop the cache, pack the free pages, and report smaller blocks for a moment
  # (smaller all the time made builds about 8% slower).
  [ -w $R ] && echo 4 > $R
  sync; echo 1 > /proc/sys/vm/drop_caches; echo 1 > /proc/sys/vm/compact_memory
  sleep 20
  [ -w $R ] && echo 9 > $R
}
while sleep 30; do
  load=$(cut -d' ' -f1 /proc/loadavg)
  if [ "${load%.*}" -ge 1 ]; then
    busy=1 quiet=0
  elif [ $busy = 1 ] && [ "${load#0.}" -lt 30 ] 2>/dev/null; then
    quiet=$((quiet + 1))
    if [ $quiet -ge 2 ]; then giveback; busy=0 quiet=0; fi
  fi
  limit=$(cat /run/vmgen-idle 2>/dev/null || echo 0)
  [ "$limit" -gt 0 ] 2>/dev/null || { idle=0; continue; }
  # in use: a terminal login (Debian also lists ssh without a terminal, the helper too), a connection from outside (not vmgen's own helper), a forwarded port someone here is
  # connected to (ssh's end of it is on localhost), or an open window
  # not a connection the other way, to a port of the computer (vmgen allow): there sshd is the one listening
  allowed=$(ss -Htlnp | grep sshd | awk '{n = split($4, a, ":"); printf "%s|", a[n]}')
  forwarded=$(ss -Htnp state established | grep sshd | grep -Ev "^[0-9 ]+127\.0\.0\.1:(${allowed}none) " |
    grep -Ec ' (127\.0\.0\.1|\[::1\]|\[::ffff:127\.0\.0\.1\]):')
  windows=$(ss -Hx state connected | grep -c 'vmgen-wayland')
  if [ -z "$(who | grep pts/)" ] && [ "$(outside)" -eq 0 ] && [ "$forwarded" -eq 0 ] && [ "$windows" -eq 0 ]; then
    idle=$((idle + 30))
  else
    idle=0
  fi
  if [ "$idle" -ge $((limit * 60)) ]; then
    echo "vmgen: idle for $limit minutes, stopping"
    systemctl poweroff
  fi
done
`

const bootUnit = `[Unit]
Description=vmgen environment settings
After=local-fs.target
Before=ssh.service
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/vmgen-boot
RemainAfterExit=yes
[Install]
WantedBy=multi-user.target
`

const idleUnit = `[Unit]
Description=vmgen idle stop and memory give-back
After=vmgen-boot.service
[Service]
ExecStart=/usr/local/sbin/vmgen-idle
[Install]
WantedBy=multi-user.target
`
