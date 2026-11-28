package vmrun

import (
	"bytes"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// quickemu forwards ports on every network interface. Right after a VM starts, vmgen moves each forward to
// 127.0.0.1 through the QEMU monitor, so nothing on the network can reach a VM.

type forward struct {
	netdev, proto string
	host, guest   int
}

// openForwards reads "info usernet" and returns the forwards that listen on all addresses.
func openForwards(info string) []forward {
	var out []forward
	netdev := ""
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Hub ") {
			if i, j := strings.LastIndex(line, "("), strings.LastIndex(line, ")"); i >= 0 && j > i {
				netdev = line[i+1 : j]
			}
			continue
		}
		f := strings.Fields(line) // PROTO[HOST_FORWARD] FD SOURCE PORT DEST PORT RECVQ SENDQ
		if len(f) < 6 || !strings.HasSuffix(f[0], "[HOST_FORWARD]") || (f[2] != "*" && f[2] != "0.0.0.0") {
			continue
		}
		host, e1 := strconv.Atoi(f[3])
		guest, e2 := strconv.Atoi(f[5])
		if e1 == nil && e2 == nil && netdev != "" {
			out = append(out, forward{netdev, strings.ToLower(strings.TrimSuffix(f[0], "[HOST_FORWARD]")), host, guest})
		}
	}
	return out
}

// monitorRun sends one command and returns what the monitor printed up to its next prompt.
func monitorRun(c net.Conn, cmd string) (string, error) {
	if cmd != "" {
		if _, err := c.Write([]byte(cmd + "\n")); err != nil {
			return "", err
		}
	}
	var got []byte
	buf := make([]byte, 4096)
	for !bytes.HasSuffix(got, []byte("(qemu) ")) {
		n, err := c.Read(buf)
		if err != nil {
			return "", err
		}
		got = append(got, buf[:n]...)
	}
	return string(got), nil
}

// restrictForwards moves every forward of a running VM to 127.0.0.1 and checks that none is left open.
func restrictForwards(sock string) error {
	c, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return fmt.Errorf("QEMU monitor: %w", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := monitorRun(c, ""); err != nil { // the greeting
		return fmt.Errorf("QEMU monitor: %w", err)
	}
	info, err := monitorRun(c, "info usernet")
	if err != nil {
		return fmt.Errorf("QEMU monitor: %w", err)
	}
	for _, f := range openForwards(info) {
		for _, cmd := range []string{
			fmt.Sprintf("hostfwd_remove %s %s::%d", f.netdev, f.proto, f.host),
			fmt.Sprintf("hostfwd_add %s %s:127.0.0.1:%d-:%d", f.netdev, f.proto, f.host, f.guest),
		} {
			if _, err := monitorRun(c, cmd); err != nil {
				return fmt.Errorf("QEMU monitor: %w", err)
			}
		}
	}
	after, err := monitorRun(c, "info usernet")
	if err != nil {
		return fmt.Errorf("QEMU monitor: %w", err)
	}
	if left := openForwards(after); len(left) > 0 {
		return fmt.Errorf("port %d still listens on every interface", left[0].host)
	}
	// every forward that was there must be back, on loopback
	for _, f := range openForwards(info) {
		found := false
		for _, line := range strings.Split(after, "\n") {
			w := strings.Fields(line)
			found = found || (len(w) >= 4 && w[2] == "127.0.0.1" && w[3] == strconv.Itoa(f.host))
		}
		if !found {
			return fmt.Errorf("port %d could not be forwarded on 127.0.0.1", f.host)
		}
	}
	return nil
}
