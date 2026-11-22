package k8s

import (
	"fmt"
	"strings"
)

// SupportedMicroShiftDistros lists supported Enterprise Linux 9 distributions for MicroShift.
var SupportedMicroShiftDistros = []string{
	"rocky-9",
	"centos-stream-9",
	"alma-9",
	"rhel-9",
}

// ResolveMicroShiftDistro resolves a user-supplied distro string to a catalog image key.
// Defaults to "centos-stream-9": it is the Enterprise Linux 9 system the upstream MicroShift RPMs are built and tested on.
func ResolveMicroShiftDistro(d string) (string, error) {
	d = strings.TrimSpace(strings.ToLower(d))
	if d == "" {
		return "centos-stream-9", nil
	}
	switch d {
	case "rocky", "rocky:9", "rocky9", "rocky-9":
		return "rocky-9", nil
	case "centos", "centos:9", "centos9", "centos-stream", "centos-stream-9", "centos:stream9":
		return "centos-stream-9", nil
	case "alma", "alma:9", "alma9", "alma-9":
		return "alma-9", nil
	case "rhel", "rhel:9", "rhel9", "rhel-9":
		return "rhel-9", nil
	default:
		return "", fmt.Errorf("unsupported MicroShift distro '%s': use centos:9 (default), rocky:9, alma:9, or rhel:9", d)
	}
}

// MicroShiftConfig generates /etc/microshift/config.yaml content.
func MicroShiftConfig(ip string, extraSANs ...string) string {
	sans := []string{"127.0.0.1", "localhost", ip}
	for _, s := range extraSANs {
		if s != "" && !sliceContains(sans, s) {
			sans = append(sans, s)
		}
	}

	var sb strings.Builder
	sb.WriteString("apiServer:\n  subjectAltNames:\n")
	for _, s := range sans {
		sb.WriteString(fmt.Sprintf("    - %q\n", s))
	}
	sb.WriteString(fmt.Sprintf("node:\n  nodeIP: %q\n", ip))
	return sb.String()
}

// MicroShiftProvisionScript generates the first-boot provisioning script for a MicroShift VM.
func MicroShiftProvisionScript(ip, mac string, idx int, extraSANs ...string) string {
	cfgYAML := MicroShiftConfig(ip, extraSANs...)

	return fmt.Sprintf(`#!/bin/bash
set -e
exec > >(tee -a /var/log/vmgen-microshift.log) 2>&1
echo "=== vmgen MicroShift provisioning starting at $(date) ==="

# 1. Configure network interface for k8s switch network
mkdir -p /etc/NetworkManager/system-connections
cat > /etc/NetworkManager/system-connections/k8s0.nmconnection <<'EOF'
[connection]
id=k8s0
type=ethernet
interface-name=k8s0

[ethernet]
mac-address=%s

[ipv4]
address1=%s/24
method=manual

[ipv6]
method=disabled
EOF
chmod 600 /etc/NetworkManager/system-connections/k8s0.nmconnection
nmcli connection reload 2>/dev/null || true
nmcli connection up k8s0 2>/dev/null || true

# Fallback immediate IP assignment if NetworkManager has not applied it yet
ip link set dev $(ip -br link | grep -i "%s" | awk '{print $1}') name k8s0 2>/dev/null || true
ip addr add "%s/24" dev k8s0 2>/dev/null || true
ip link set k8s0 up 2>/dev/null || true

# 2. Configure MicroShift settings
mkdir -p /etc/microshift
cat > /etc/microshift/config.yaml <<'EOF'
%sEOF
chmod 644 /etc/microshift/config.yaml

# 3. Firewalld configuration
if command -v systemctl >/dev/null 2>&1; then
  systemctl enable --now firewalld 2>/dev/null || true
  if command -v firewall-cmd >/dev/null 2>&1; then
    firewall-cmd --permanent --zone=trusted --add-source=10.42.0.0/16 2>/dev/null || true
    firewall-cmd --permanent --zone=trusted --add-source=169.254.169.1 2>/dev/null || true
    firewall-cmd --permanent --add-port=6443/tcp 2>/dev/null || true
    firewall-cmd --reload 2>/dev/null || true
  fi
fi

# 4. Install MicroShift and CRI-O
# Try DNF repository configuration (Copr / EPEL / CRB)
if command -v dnf >/dev/null 2>&1; then
  echo "· configuring repositories..."
  dnf install -y epel-release || echo "! epel-release not installed"
  crb enable || dnf config-manager --set-enabled crb || echo "! could not enable the CRB repository"
  dnf install -y 'dnf-command(copr)' || echo "! dnf copr plugin not installed"
  # upstream community MicroShift (microshift-io); its dependency package brings CRI-O
  dnf copr enable -y @microshift-io/microshift-nightly || echo "! could not enable the microshift-io Copr repository"

  echo "· installing microshift and its dependencies..."
  dnf install -y microshift-io-dependencies || echo "! dnf install of microshift-io-dependencies failed (see messages above)"
  dnf install -y microshift microshift-kindnet || echo "! dnf install of microshift failed (see messages above)"
fi

if ! rpm -q microshift >/dev/null 2>&1; then
  echo "FAILED: the microshift package is not installed, so there is nothing to start."
  echo "        Check the dnf messages above (network, or the Copr repository has no build for this distro)."
  exit 1
fi

# 5. Start and enable services
systemctl daemon-reload 2>/dev/null || true
systemctl enable --now crio 2>/dev/null || true
systemctl enable --now microshift 2>/dev/null || true

# 6. Wait for kubeconfig to be generated
echo "· waiting for microshift kubeconfig..."
for i in $(seq 120); do
  if [ -s /var/lib/microshift/resources/kubeadmin/kubeconfig ]; then
    echo "✓ kubeconfig is ready"
    chmod 644 /var/lib/microshift/resources/kubeadmin/kubeconfig
    break
  fi
  sleep 2
done

echo "=== vmgen MicroShift provisioning finished at $(date) ==="
`, mac, ip, mac, ip, cfgYAML)
}

// RewriteMicroShiftKubeconfig updates the cluster endpoint and names in the kubeconfig.
func RewriteMicroShiftKubeconfig(raw []byte, clusterName string, hostPort int) (string, error) {
	cfg := string(raw)
	if !strings.Contains(cfg, "apiVersion") || !strings.Contains(cfg, "clusters") {
		return "", fmt.Errorf("invalid kubeconfig format: missing apiVersion or clusters")
	}

	targetURL := fmt.Sprintf("https://127.0.0.1:%d", hostPort)

	// Replace standard MicroShift server endpoints
	lines := strings.Split(cfg, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "server:") {
			indent := line[:strings.Index(line, "server:")]
			lines[i] = fmt.Sprintf("%sserver: %s", indent, targetURL)
		}
	}
	cfg = strings.Join(lines, "\n")

	// Update cluster and context name to match clusterName
	cfg = strings.ReplaceAll(cfg, "cluster: microshift", "cluster: "+clusterName)
	cfg = strings.ReplaceAll(cfg, "name: microshift", "name: "+clusterName)
	cfg = strings.ReplaceAll(cfg, "current-context: microshift", "current-context: "+clusterName)

	return cfg, nil
}

func sliceContains(slice []string, val string) bool {
	for _, item := range slice {
		if item == val {
			return true
		}
	}
	return false
}
