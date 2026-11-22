package registry

import (
	"strings"
	"testing"
)

func TestNicArgs(t *testing.T) {
	tests := []struct {
		name    string
		nic     string
		vmName  string
		wantSub string
		wantMac bool
	}{
		{
			name:    "empty",
			nic:     "",
			vmName:  "test-1",
			wantSub: "",
		},
		{
			name:    "path and valid mac",
			nic:     "/home/user/.vms/.k8s/demo/sw.sock,52:54:00:77:01:0b",
			vmName:  "demo-s1",
			wantSub: "-netdev stream,id=vmnic,server=off,addr.type=unix,addr.path=/home/user/.vms/.k8s/demo/sw.sock -device virtio-net-pci,netdev=vmnic,mac=52:54:00:77:01:0b",
		},
		{
			name:    "path without mac generates valid mac",
			nic:     "/home/user/.vms/.k8s/demo/sw.sock",
			vmName:  "demoshift-s1",
			wantSub: "-netdev stream,id=vmnic,server=off,addr.type=unix,addr.path=/home/user/.vms/.k8s/demo/sw.sock -device virtio-net-pci,netdev=vmnic,mac=52:54:00:",
		},
		{
			name:    "path with addr.path prefix",
			nic:     "addr.path=/home/user/.vms/.k8s/demo/sw.sock",
			vmName:  "demoshift-s1",
			wantSub: "-netdev stream,id=vmnic,server=off,addr.type=unix,addr.path=/home/user/.vms/.k8s/demo/sw.sock -device virtio-net-pci,netdev=vmnic,mac=52:54:00:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Meta{Name: tt.vmName, NIC: tt.nic}
			got := nicArgs(m)
			if tt.wantSub == "" {
				if got != "" {
					t.Fatalf("expected empty, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tt.wantSub) {
				t.Fatalf("expected output to contain %q, got %q", tt.wantSub, got)
			}
			// Verify that mac= never contains addr.path
			if strings.Contains(got, "mac=addr.path") {
				t.Fatalf("fatal bug: mac= contains addr.path in %q", got)
			}
		})
	}
}
