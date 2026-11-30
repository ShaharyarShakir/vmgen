package vmrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"vmgen/internal/registry"
)

// A fake sudo: this does not prove how a real guest's virtiofs mounts behave when unmounted.
func TestDropStaleShares(t *testing.T) {
	d := t.TempDir()
	fstab, log := filepath.Join(d, "fstab"), filepath.Join(d, "log")
	os.WriteFile(fstab, []byte("LABEL=x / ext4 defaults 0 0\nhost /mnt/host virtiofs defaults,nofail 0 0 # vmgen-share\nvmgen-cache /var/cache/vmgen virtiofs defaults,nofail 0 0 # vmgen-share\n"), 0o644)
	os.WriteFile(filepath.Join(d, "sudo"), []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755)
	script := dropStaleShares(fstab, []registry.Share{
		{Tag: "host", GuestPath: "/mnt/host/code"},
		{Tag: "vmgen-cache", GuestPath: "/var/cache/vmgen"},
	})
	c := exec.Command("bash", "-c", script)
	c.Env = append(os.Environ(), "PATH="+d+":"+os.Getenv("PATH"))
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, _ := os.ReadFile(log)
	if string(b) != "umount -l /mnt/host\n" {
		t.Fatalf("unmounted: %q", b)
	}
}
