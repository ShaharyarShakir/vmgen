package k8s

import (
	"strings"
	"testing"
)

func TestResolveMicroShiftDistro(t *testing.T) {
	tests := []struct {
		input    string
		expected string
		wantErr  bool
	}{
		{"", "centos-stream-9", false},
		{"rocky", "rocky-9", false},
		{"rocky:9", "rocky-9", false},
		{"centos", "centos-stream-9", false},
		{"centos:9", "centos-stream-9", false},
		{"centos-stream-9", "centos-stream-9", false},
		{"alma", "alma-9", false},
		{"alma:9", "alma-9", false},
		{"rhel", "rhel-9", false},
		{"rhel:9", "rhel-9", false},
		{"ubuntu:24.04", "", true},
		{"arch", "", true},
	}

	for _, tc := range tests {
		got, err := ResolveMicroShiftDistro(tc.input)
		if tc.wantErr && err == nil {
			t.Errorf("ResolveMicroShiftDistro(%q) expected error, got nil", tc.input)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("ResolveMicroShiftDistro(%q) unexpected error: %v", tc.input, err)
		}
		if got != tc.expected {
			t.Errorf("ResolveMicroShiftDistro(%q) = %q, want %q", tc.input, got, tc.expected)
		}
	}
}

func TestMicroShiftConfig(t *testing.T) {
	cfg := MicroShiftConfig("10.77.3.11", "127.0.0.1")
	if !strings.Contains(cfg, `nodeIP: "10.77.3.11"`) {
		t.Errorf("MicroShiftConfig missing nodeIP: %s", cfg)
	}
	if !strings.Contains(cfg, `"127.0.0.1"`) {
		t.Errorf("MicroShiftConfig missing 127.0.0.1 SAN: %s", cfg)
	}
	if !strings.Contains(cfg, `"localhost"`) {
		t.Errorf("MicroShiftConfig missing localhost SAN: %s", cfg)
	}
}

func TestMicroShiftProvisionScript(t *testing.T) {
	script := MicroShiftProvisionScript("10.77.5.11", "52:54:00:77:05:0b", 5)
	if !strings.Contains(script, "10.77.5.11") {
		t.Errorf("MicroShiftProvisionScript missing IP: %s", script)
	}
	if !strings.Contains(script, "52:54:00:77:05:0b") {
		t.Errorf("MicroShiftProvisionScript missing MAC: %s", script)
	}
	if !strings.Contains(script, "/var/lib/microshift/resources/kubeadmin/kubeconfig") {
		t.Errorf("MicroShiftProvisionScript missing kubeconfig path check: %s", script)
	}
	if !strings.Contains(script, "microshift") {
		t.Errorf("MicroShiftProvisionScript missing microshift service: %s", script)
	}
}

func TestRewriteMicroShiftKubeconfig(t *testing.T) {
	raw := `apiVersion: v1
clusters:
- cluster:
    certificate-authority-data: LS0t...
    server: https://127.0.0.1:6443
  name: microshift
contexts:
- context:
    cluster: microshift
    user: admin
  name: microshift
current-context: microshift
kind: Config
users:
- name: admin
  user:
    client-certificate-data: LS0t...
`

	rewritten, err := RewriteMicroShiftKubeconfig([]byte(raw), "edge1", 16003)
	if err != nil {
		t.Fatalf("RewriteMicroShiftKubeconfig failed: %v", err)
	}

	if !strings.Contains(rewritten, "https://127.0.0.1:16003") {
		t.Errorf("RewriteMicroShiftKubeconfig did not rewrite API port: %s", rewritten)
	}
	if !strings.Contains(rewritten, "cluster: edge1") {
		t.Errorf("RewriteMicroShiftKubeconfig did not update cluster name: %s", rewritten)
	}
	if !strings.Contains(rewritten, "current-context: edge1") {
		t.Errorf("RewriteMicroShiftKubeconfig did not update current-context: %s", rewritten)
	}
}
