package k8s

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

var clusterNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,14}$`)

// Cluster represents a vmgen k3s cluster configuration.
type Cluster struct {
	Name    string
	Dir     string
	Idx     int
	Servers int
	Agents  int
	Distro  string
	API     int
	Flavor  string // "" or "k3s" (Ubuntu VMs running k3s) or "talos" (Talos Linux VMs)
}

// ValidateName checks cluster naming rules (lowercase letters, digits and hyphens, max 15).
func ValidateName(name string) error {
	if !clusterNameRe.MatchString(name) {
		return fmt.Errorf("cluster name '%s': lowercase letters, digits and hyphens (max 15)", name)
	}
	return nil
}

// Dir returns the cluster directory path.
func Dir(base, name string) string {
	return filepath.Join(base, ".k8s", name)
}

// Names lists all registered cluster names.
func Names(base string) []string {
	matches, err := filepath.Glob(filepath.Join(base, ".k8s", "*", "cluster.env"))
	if err != nil {
		return nil
	}
	var names []string
	for _, m := range matches {
		name := filepath.Base(filepath.Dir(m))
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Load loads cluster details from cluster.env.
// Exists says whether a cluster with that name is registered.
func Exists(base, name string) bool {
	for _, n := range Names(base) {
		if n == name {
			return true
		}
	}
	return false
}

func Load(base, name string) (*Cluster, error) {
	d := Dir(base, name)
	f, err := os.Open(filepath.Join(d, "cluster.env"))
	if err != nil {
		return nil, fmt.Errorf("no cluster '%s' found: %w", name, err)
	}
	defer f.Close()

	c := &Cluster{Name: name, Dir: d}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key, val := parts[0], parts[1]
		switch key {
		case "idx":
			c.Idx, _ = strconv.Atoi(val)
		case "servers":
			c.Servers, _ = strconv.Atoi(val)
		case "agents":
			c.Agents, _ = strconv.Atoi(val)
		case "distro":
			c.Distro = val
		case "api":
			c.API, _ = strconv.Atoi(val)
		case "flavor":
			c.Flavor = val
		}
	}
	return c, nil
}

// Nodes returns list of VM node names for the cluster.
func Nodes(c *Cluster) []string {
	var nodes []string
	for i := 1; i <= c.Servers; i++ {
		nodes = append(nodes, fmt.Sprintf("%s-s%d", c.Name, i))
	}
	for i := 1; i <= c.Agents; i++ {
		nodes = append(nodes, fmt.Sprintf("%s-a%d", c.Name, i))
	}
	return nodes
}

// PickCluster resolves a cluster name or prompts if none was provided.
func PickCluster(base, want, verb string) (string, error) {
	if want != "" {
		if _, err := os.Stat(filepath.Join(Dir(base, want), "cluster.env")); err == nil {
			return want, nil
		}
		return "", ui.Die("no cluster '%s' (vmgen k8s ls)", want)
	}

	names := Names(base)
	if len(names) == 0 {
		return "", ui.Die("no clusters yet (create one: vmgen k8s create NAME)")
	}
	if len(names) == 1 {
		return names[0], nil
	}

	if !ui.IsTerminal() {
		return "", ui.Die("cluster name is required (%s)", strings.Join(names, ", "))
	}

	var choices []string
	for _, n := range names {
		if c, err := Load(base, n); err == nil {
			choices = append(choices, fmt.Sprintf("%s (%d servers, %d agents)", n, c.Servers, c.Agents))
		} else {
			choices = append(choices, n)
		}
	}
	picked := prompt.Choose(fmt.Sprintf("Select cluster to %s:", verb), choices)
	if picked == "" {
		return "", ui.Die("cancelled")
	}
	return strings.Fields(picked)[0], nil
}

// FreeIndex finds an unused cluster index between 1 and 249.
func FreeIndex(base string) (int, error) {
	used := map[int]bool{}
	for _, n := range Names(base) {
		if c, err := Load(base, n); err == nil && c.Idx > 0 {
			used[c.Idx] = true
		}
	}
	for idx := 1; idx < 250; idx++ {
		if !used[idx] {
			return idx, nil
		}
	}
	return 0, fmt.Errorf("too many clusters (maximum 249)")
}

// FreeAPIPort finds an unused port starting from 16000 + idx.
func FreeAPIPort(start int) int {
	port := start
	for registry.Listening(port) {
		port++
	}
	return port
}

// NodeScript generates cloud-init / provision script for a cluster node.
func NodeScript(ip, mac, role, sip, token, version string, totalServers int) string {
	execArgs := ""
	k3sEnv := ""
	if version != "" {
		k3sEnv = "INSTALL_K3S_VERSION=" + version + " "
	}
	switch role {
	case "server-first":
		execArgs = fmt.Sprintf("server --node-ip %s --advertise-address %s --flannel-iface k8s0 --tls-san 127.0.0.1 --write-kubeconfig-mode 644", ip, ip)
		if totalServers > 1 {
			execArgs += " --cluster-init"
		}
	case "server":
		execArgs = fmt.Sprintf("server --server https://%s:6443 --node-ip %s --advertise-address %s --flannel-iface k8s0 --tls-san 127.0.0.1 --write-kubeconfig-mode 644", sip, ip, ip)
		k3sEnv += fmt.Sprintf("K3S_TOKEN=%s ", token)
	case "agent":
		execArgs = fmt.Sprintf("agent --server https://%s:6443 --node-ip %s --flannel-iface k8s0", sip, ip)
		k3sEnv += fmt.Sprintf("K3S_TOKEN=%s ", token)
	}

	agentCheck := ""
	if role == "agent" {
		agentCheck = `for i in $(seq 60); do systemctl is-active --quiet k3s-agent && sleep 5 && systemctl is-active --quiet k3s-agent && exit 0; sleep 2; done
echo "k3s-agent did not stay active" >&2; exit 1`
	} else {
		agentCheck = `for i in $(seq 90); do sudo k3s kubectl get node "$(hostname)" 2>/dev/null | grep -q ' Ready' && exit 0; sleep 2; done
echo "node $(hostname) did not become Ready in time" >&2; exit 1`
	}

	return fmt.Sprintf(`#!/bin/bash
set -e
sudo tee /etc/netplan/60-k8s.yaml >/dev/null <<'Y'
network:
  version: 2
  ethernets:
    k8s0:
      match:
        macaddress: "%s"
      set-name: k8s0
      addresses: [%s/24]
Y
sudo chmod 600 /etc/netplan/60-k8s.yaml
sudo netplan apply
for i in $(seq 30); do ip -4 addr show k8s0 2>/dev/null | grep -q "%s/" && break; sleep 1; done
curl -sfL https://get.k3s.io | sudo env %sINSTALL_K3S_EXEC="%s" sh -s -
%s
`, mac, ip, ip, k3sEnv, execArgs, agentCheck)
}
