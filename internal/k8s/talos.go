package k8s

import (
	"encoding/json"
	"fmt"
	"strings"
)

// VanillaSchematic is the Image Factory id of the stock Talos image (no extensions).
const VanillaSchematic = "376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba"

// TalosImageURL is where the compressed raw disk image of a Talos release is downloaded (Image Factory).
func TalosImageURL(version string) string {
	return fmt.Sprintf("https://factory.talos.dev/image/%s/%s/metal-amd64.raw.xz", VanillaSchematic, version)
}

// LatestTalos reads the newest release tag out of GitHub's "releases/latest" answer.
func LatestTalos(body []byte) (string, error) {
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &r); err != nil || !strings.HasPrefix(r.Tag, "v") {
		return "", fmt.Errorf("could not read the latest Talos version")
	}
	return r.Tag, nil
}

// TalosCommonPatch applies to every node (controlplane and worker): ensures the kubelet uses
// the private cluster network.
func TalosCommonPatch(idx int) string {
	return fmt.Sprintf(`apiVersion: v1alpha1
kind: KubeNodeConfig
nodeIP:
  validSubnets:
    - 10.77.%d.0/24
`, idx)
}

// TalosControlPlanePatch configures etcd advertised subnets on control plane nodes,
// and deletes the control plane taint when running with 0 workers (schedulable).
func TalosControlPlanePatch(idx int, schedulable bool) string {
	s := fmt.Sprintf(`cluster:
  etcd:
    advertisedSubnets:
      - 10.77.%d.0/24
`, idx)
	if schedulable {
		s += `---
apiVersion: v1alpha1
kind: KubeNodeConfig
taints:
  node-role.kubernetes.io/control-plane:
    $patch: delete
`
	}
	return s
}

// TalosNodePatch gives one node its network: the first card (quickemu's user network) keeps DHCP for internet access and the
// port forward, the second (the private switch) gets the node's fixed address, found by its MAC.
func TalosNodePatch(ip, mac string) string {
	return fmt.Sprintf(`machine:
  network:
    interfaces:
      - interface: eth0
        dhcp: true
      - deviceSelector:
          hardwareAddr: %q
        dhcp: false
        addresses:
          - %s/24
`, mac, ip)
}

// RewriteTalosKubeconfig points a Talos kubeconfig at the forwarded API port on this computer instead of the cluster network.
func RewriteTalosKubeconfig(cfg, sip string, api int) string {
	return strings.ReplaceAll(cfg, fmt.Sprintf("https://%s:6443", sip), fmt.Sprintf("https://127.0.0.1:%d", api))
}
