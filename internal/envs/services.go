package envs

// Services are containers that run in one Podman pod inside the machine, so they reach each other and are
// reached on localhost. The script that makes them is on the read-only share; it runs when they are asked for
// and again at every start.

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"vmgen/internal/sh"
)

const servicesCommand = "bash /mnt/vmgen/services.sh"

// needs adds to the environment's packages what its services need, and leaves nothing in its lists twice.
func (e *Env) needs() {
	e.unique()
	if len(e.Services) > 0 {
		e.Packages = union(e.Packages, Sets["containers"].Packages)
	}
}

// CheckServices says why these services cannot run together, such as two on one port.
func CheckServices(list []string) error { return checkServices(list) }

func checkServices(list []string) error {
	port := map[int]string{}
	for _, n := range list {
		s, ok := Services[n]
		if !ok {
			return fmt.Errorf("no service %q (services: %s)", n, strings.Join(ServiceNames(), ", "))
		}
		for _, p := range s.AllPorts() {
			if other, taken := port[p]; taken && other != n {
				return fmt.Errorf("%s and %s both use port %d", other, n, p)
			}
			port[p] = n
		}
	}
	return nil
}

// servicesScript makes the machine's containers match the list. The pod carries a mark of what it was made
// from, and is made again when that changes; the services' data is in named volumes and stays.
func servicesScript(list []string, images map[string]string) string {
	list = slices.Clone(list)
	slices.Sort(list)
	var ports, creates []string
	for _, n := range list {
		s := Services[n]
		if i := images[n]; i != "" {
			// Podman takes a tag or a checksum, not both
			at := strings.LastIndex(i, "@")
			name := i[:at]
			if c := strings.LastIndex(name, ":"); c > strings.LastIndex(name, "/") {
				name = name[:c]
			}
			s.Image = name + i[at:]
		}
		for _, p := range s.AllPorts() {
			ports = append(ports, fmt.Sprintf("-p %d:%d", p, p))
		}
		c := "podman container exists " + n + " || podman create --pod vmgen --name " + n + " --restart always"
		for _, v := range s.Env {
			c += " -e " + sh.Quote(v)
		}
		if s.Volume != "" {
			c += " -v " + sh.Quote("vmgen-"+n+":"+s.Volume)
		}
		creates = append(creates, c+" "+sh.Quote(s.Image))
	}
	mark := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(append(slices.Clone(ports), creates...), "\n"))))[:16]
	var b strings.Builder
	b.WriteString(`#!/usr/bin/env bash
# written by vmgen
set -eu
command -v podman >/dev/null || exit 0
# one at a time; -o keeps the lock out of the containers' processes
if [ "${1:-}" != locked ]; then exec flock -o /tmp/vmgen-services.lock bash "$0" locked; fi
export XDG_RUNTIME_DIR=/run/user/$(id -u)
# containers must outlive the ssh connection that starts them
sudo loginctl enable-linger "$(id -un)"
# the session's message bus, which Podman asks to keep the containers; new right after the packages are installed
for _ in $(seq 100); do
  [ -S "$XDG_RUNTIME_DIR/bus" ] && break
  { systemctl --user daemon-reload && systemctl --user start dbus.socket; } >/dev/null 2>&1 || sleep 0.1
done
`)
	if len(list) == 0 {
		b.WriteString("if podman pod exists vmgen; then podman pod rm -f vmgen >/dev/null; fi\n")
		return b.String()
	}
	fmt.Fprintf(&b, `if podman pod exists vmgen && [ "$(podman pod inspect -f '{{index .Labels "vmgen"}}' vmgen)" != %s ]; then
  podman pod rm -f vmgen >/dev/null
fi
podman pod exists vmgen || podman pod create --name vmgen --label vmgen=%s %s >/dev/null
`, mark, mark, strings.Join(ports, " "))
	for _, c := range creates {
		b.WriteString(c + " >/dev/null\n")
	}
	b.WriteString("podman pod start vmgen >/dev/null\n")
	fmt.Fprintf(&b, "echo 'services running: %s'\n", strings.Join(list, " "))
	return b.String()
}
