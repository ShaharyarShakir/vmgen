package hub

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"

	"vmgen/internal/ui"
)

// Every space has its own network namespace in the hub (a /30 on a veth). It reaches the internet and the DNS
// server, and nothing else: not the hub, not other spaces, not this computer (10.0.2.2) and not the LAN.
// The few ports that must cross are carried by systemd socket bridges between the two loopbacks (BridgeScript),
// so programs on both sides keep using 127.0.0.1.

//go:embed privnet.sh
var privNetScript string

const privNetUnit = `[Unit]
Description=vmgen private network of %i
StopWhenUnneeded=yes

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/bash /usr/local/lib/vmgen/net.sh up %i
ExecStop=/bin/bash /usr/local/lib/vmgen/net.sh down %i
`

// prepareSpaceScript installs the network unit and points one machine at its own namespace. It also removes the
// whole-home bind that spaces used to get. A running machine that needed a change is powered off, so the next
// start has it. VMGEN_ROOT prefixes the paths (tests).
func prepareSpaceScript(machine string) string {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	return fmt.Sprintf(`set -eu
R=${VMGEN_ROOT:-}
M=%[1]s
conf=$R/etc/systemd/nspawn/$M.nspawn
[ -f "$conf" ] || exit 0
mkdir -p "$R/usr/local/lib/vmgen" "$R/etc/systemd/system/systemd-nspawn@$M.service.d"
echo %[2]s | base64 -d > "$R/usr/local/lib/vmgen/net.sh"
echo %[3]s | base64 -d > "$R/etc/systemd/system/vmgen-net@.service"
printf '[Unit]\nRequires=vmgen-net@%%s.service\nAfter=vmgen-net@%%s.service\n' "$M" "$M" > "$R/etc/systemd/system/systemd-nspawn@$M.service.d/vmgen-net.conf"
changed=
if grep -qx 'Bind=/mnt/host' "$conf"; then sed -i '\|^Bind=/mnt/host$|d' "$conf"; changed=1; echo VMGEN:HOMEBIND=REMOVED; fi
for f in "$conf" "$R/etc/systemd/system/systemd-nspawn@$M.service.d/vmgen-netns.conf"; do
  [ -f "$f" ] || continue
  if grep -q '/proc/1/ns/net' "$f"; then sed -i "s|/proc/1/ns/net|/run/netns/vmg-$M|g" "$f"; changed=1; echo VMGEN:NET=PRIVATE; fi
done
grep -qs "/run/netns/vmg-$M" "$conf" "$R/etc/systemd/system/systemd-nspawn@$M.service.d/vmgen-netns.conf" || { echo "no private network in the config of $M" >&2; exit 1; }
systemctl daemon-reload
# SELinux hubs: the socket proxy may only use a few port types. Let that one service use any TCP port.
if command -v semodule >/dev/null 2>&1 && ! semodule -l 2>/dev/null | grep -q '^vmgen_bridge'; then
  d=$(mktemp -d)
  echo '(allow systemd_socket_proxyd_t port_type (tcp_socket (name_bind name_connect)))' > "$d/vmgen_bridge.cil"
  semodule -i "$d/vmgen_bridge.cil"
  rm -rf "$d"
fi
if [ -n "$changed" ] && machinectl show "$M" >/dev/null 2>&1; then
  machinectl poweroff "$M" >/dev/null 2>&1 || true
  for i in $(seq 1 40); do machinectl show "$M" >/dev/null 2>&1 || break; sleep 0.5; done
fi
`, machine, b64(privNetScript), b64(privNetUnit))
}

// PrepareSpace must succeed before a space's machine is started: on failure the caller does not start it.
func PrepareSpace(base, hubName, machine string) error {
	if !machineNameRe.MatchString(machine) {
		return fmt.Errorf("bad machine name %q", machine)
	}
	c, err := hubSudoFunc(base, hubName, false, "bash", "-c", prepareSpaceScript(machine))
	if err != nil {
		return err
	}
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	if err := c.Run(); err != nil {
		return fmt.Errorf("could not set up the private network of %s: %w: %s", machine, err, strings.TrimSpace(errOut.String()))
	}
	if strings.Contains(out.String(), "VMGEN:HOMEBIND=REMOVED") {
		ui.Info("%s no longer sees your whole home folder (only its project folder)", machine)
	}
	if strings.Contains(out.String(), "VMGEN:NET=PRIVATE") {
		ui.Info("%s now has its own network", machine)
	}
	return nil
}

// Bridge is one port carried between the hub and a space.
type Bridge struct {
	Port int
	// Out false: the hub's 127.0.0.1:Port reaches a server in the space (editor, forwarded ports, sshd).
	// Out true: the space's 127.0.0.1:Port reaches Target in the hub (services, an X display).
	Out    bool
	Target string // for Out; "" means 127.0.0.1:Port
}

var bridgeTargets = map[string]bool{"127.0.0.1": true, "10.0.2.2": true} // the hub itself, or this computer

// BridgeScript makes the bridges of a machine. It prints VMGEN:BUSY=port for a port something else holds.
func BridgeScript(machine string, bridges []Bridge) (string, error) {
	if !machineNameRe.MatchString(machine) {
		return "", fmt.Errorf("bad machine name %q", machine)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `set -u
M=%s
D=${VMGEN_UNITS:-/run/systemd/system}
# bridges belong to a running machine: they close with it, so a stopped space holds no port
machinectl show "$M" >/dev/null 2>&1 || exit 0
mk() { # unit socket-netns listen service-netns target
  s="$D/$1.socket"; v="$D/$1.service"
  new_s="# $M
[Unit]
# no default dependencies: a socket ordered before sockets.target and after a service is an ordering cycle
DefaultDependencies=no
Conflicts=shutdown.target
Before=shutdown.target
BindsTo=systemd-nspawn@$M.service
After=systemd-nspawn@$M.service
[Socket]
ListenStream=127.0.0.1:$3
${2:+NetworkNamespacePath=$2}"
  new_v="[Unit]
BindsTo=systemd-nspawn@$M.service
After=systemd-nspawn@$M.service
[Service]
ExecStart=/usr/lib/systemd/systemd-socket-proxyd $5
${4:+NetworkNamespacePath=$4}"
  if [ -f "$s" ] && [ "$(cat "$s")" = "$new_s" ] && [ "$(cat "$v")" = "$new_v" ] && systemctl is-active -q "$1.socket"; then return; fi
  if [ -f "$s" ] && systemctl is-active -q "$1.socket" && [ "$(head -n1 "$s")" != "# $M" ]; then echo "VMGEN:BUSY=$3"; return; fi
  systemctl stop "$1.socket" "$1.service" 2>/dev/null
  printf '%%s\n' "$new_s" > "$s"; printf '%%s\n' "$new_v" > "$v"
  systemctl daemon-reload
  systemctl start "$1.socket" || echo "VMGEN:BUSY=$3"
}
`, machine)
	ns := "/run/netns/vmg-" + machine
	for _, br := range bridges {
		if br.Port < 1 || br.Port > 65535 {
			return "", fmt.Errorf("bad port %d", br.Port)
		}
		if !br.Out {
			fmt.Fprintf(&b, "mk vmgen-in-%d '' %d %s 127.0.0.1:%d\n", br.Port, br.Port, ns, br.Port)
			continue
		}
		target := br.Target
		if target == "" {
			target = fmt.Sprintf("127.0.0.1:%d", br.Port)
		}
		host, port, ok := strings.Cut(target, ":")
		if !ok || !bridgeTargets[host] || !portRe.MatchString(port) {
			return "", fmt.Errorf("bad bridge target %q", target)
		}
		fmt.Fprintf(&b, "mk vmgen-out-%s-%d %s %d '' %s\n", machine, br.Port, ns, br.Port, target)
	}
	return b.String(), nil
}

// StopBridgeScript closes one port of a machine, in either direction. The socket and the proxy process are both
// stopped: the process holds the listening socket, so stopping only the socket unit leaves the port open.
// VMGEN_UNITS overrides /run/systemd/system (tests).
func StopBridgeScript(machine string, port int) (string, error) {
	if !machineNameRe.MatchString(machine) || port < 1 || port > 65535 {
		return "", fmt.Errorf("bad bridge")
	}
	return fmt.Sprintf(`D=${VMGEN_UNITS:-/run/systemd/system}
for u in vmgen-in-%[1]d vmgen-out-%[2]s-%[1]d; do
  [ "$(head -n1 "$D/$u.socket" 2>/dev/null)" = "# %[2]s" ] || continue
  systemctl stop "$u.socket" "$u.service" 2>/dev/null
  rm -f "$D/$u.socket" "$D/$u.service"
  systemctl daemon-reload
done
`, port, machine), nil
}
