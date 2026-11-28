package vmrun

import (
	"bufio"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

// A fake monitor. It does not prove QEMU's real replies; that was checked on a host.
func fakeMonitor(t *testing.T, obeys bool) (string, *[]string) {
	sock := filepath.Join(t.TempDir(), "m.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var got []string
	src := "*"
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.Write([]byte("QEMU monitor\r\n(qemu) "))
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			got = append(got, sc.Text())
			if obeys && strings.HasPrefix(sc.Text(), "hostfwd_add") {
				src = "127.0.0.1"
			}
			out := ""
			if sc.Text() == "info usernet" {
				out = "Hub -1 (nic):\r\n  Protocol[State] FD Source Address Port Dest. Address Port\r\n  TCP[HOST_FORWARD] 28 " + src + " 2610 10.0.2.15 22 0 0\r\n  UDP[3 sec] 9 10.0.2.15 38428 1.2.3.4 123 0 0\r\n"
			}
			c.Write([]byte(out + "(qemu) "))
		}
	}()
	return sock, &got
}

func TestRestrictForwards(t *testing.T) {
	sock, got := fakeMonitor(t, true)
	if err := restrictForwards(sock); err != nil {
		t.Fatal(err)
	}
	want := "info usernet|hostfwd_remove nic tcp::2610|hostfwd_add nic tcp:127.0.0.1:2610-:22|info usernet"
	if g := strings.Join(*got, "|"); g != want {
		t.Fatalf("%s", g)
	}
}

func TestRestrictForwardsFailsClosed(t *testing.T) {
	sock, _ := fakeMonitor(t, false)
	if restrictForwards(sock) == nil {
		t.Error("an open port must be an error")
	}
	if restrictForwards(filepath.Join(t.TempDir(), "none")) == nil {
		t.Error("no monitor must be an error")
	}
}
