#!/bin/bash
# Installed in the hub by vmgen: the private network of one machine. Usage: net.sh up|down MACHINE
set -euo pipefail
M=$2
[[ $M =~ ^[a-z0-9][a-z0-9-]{0,30}$ ]] || { echo "bad machine name" >&2; exit 1; }
NS=vmg-$M
STATE=${VMGEN_NET_STATE:-/var/lib/machines/.vmgen/net}
mkdir -p "$STATE"
# the lock is held only while a number is picked, so the tools run later do not inherit it
(
  flock 9
  if [ ! -s "$STATE/$M" ]; then
    for i in $(seq 1 250); do
      grep -qsx "$i" "$STATE"/* || { echo "$i" > "$STATE/$M"; break; }
    done
  fi
) 9>"$STATE/.lock"
N=$(cat "$STATE/$M")
[[ $N =~ ^[0-9]{1,3}$ ]] || { echo "bad network number" >&2; exit 1; }
IF=vg-$N

if [ "$1" = down ]; then
  ip link del "$IF" 2>/dev/null || true
  ip netns del "$NS" 2>/dev/null || true
  exit 0
fi

# NetworkManager must leave these links alone
if [ -d /etc/NetworkManager/conf.d ] && [ ! -f /etc/NetworkManager/conf.d/90-vmgen.conf ]; then
  printf '[keyfile]\nunmanaged-devices=interface-name:vg-*\n' > /etc/NetworkManager/conf.d/90-vmgen.conf
  nmcli general reload >/dev/null 2>&1 || true
fi

# DNS servers the hub uses: the only private addresses a space may reach, and only on port 53
DNS=
for f in /run/systemd/resolve/resolv.conf /etc/resolv.conf; do
  [ -r "$f" ] || continue
  DNS=$(awk '$1=="nameserver" && $2 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && $2 !~ /^127\./ {print $2}' "$f")
  [ -n "$DNS" ] && break
done
dnsrules=
for d in $DNS; do
  dnsrules+="    iifname \"vg-*\" ip daddr $d udp dport 53 accept"$'\n'
  dnsrules+="    iifname \"vg-*\" ip daddr $d tcp dport 53 accept"$'\n'
done

# The rules go in before any link comes up. "table; delete table; table {}" replaces them atomically.
nft -f - <<NFT
table inet vmgen
delete table inet vmgen
table inet vmgen {
  chain forward {
    type filter hook forward priority -5; policy accept;
    ct state established,related accept
    iifname "vg-*" meta nfproto ipv6 drop
$dnsrules    iifname "vg-*" ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 198.18.0.0/15, 224.0.0.0/4, 240.0.0.0/4 } drop
    oifname "vg-*" drop
  }
  chain input {
    type filter hook input priority -5; policy accept;
    iifname "vg-*" ct state established,related accept
    iifname "vg-*" drop
  }
  chain postrouting {
    type nat hook postrouting priority 100; policy accept;
    ip saddr 10.213.0.0/16 oifname != "vg-*" masquerade
  }
}
NFT
sysctl -qw net.ipv4.ip_forward=1

ip link del "$IF" 2>/dev/null || true
ip netns del "$NS" 2>/dev/null || true
ip netns add "$NS"
nsenter --net="/run/netns/$NS" sysctl -qw net.ipv6.conf.all.disable_ipv6=1 net.ipv6.conf.default.disable_ipv6=1
ip link add "$IF" type veth peer name host0 netns "$NS"
sysctl -qw "net.ipv6.conf.$IF.disable_ipv6=1"
ip addr add "10.213.$N.1/30" dev "$IF"
ip link set "$IF" up
nsenter --net="/run/netns/$NS" ip link set lo up
nsenter --net="/run/netns/$NS" ip addr add "10.213.$N.2/30" dev host0
nsenter --net="/run/netns/$NS" ip link set host0 up
nsenter --net="/run/netns/$NS" ip route add default via "10.213.$N.1"
