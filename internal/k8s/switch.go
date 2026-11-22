package k8s

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// RunSwitch implements the userspace Layer-2 broadcast switch for QEMU stream netdevs.
func RunSwitch(sockPath string) error {
	_ = os.Remove(sockPath)
	l, err := net.Listen("unix", sockPath)
	if err != nil {
		return err
	}
	defer l.Close()
	_ = os.Chmod(sockPath, 0600)

	var mu sync.Mutex
	clients := make(map[net.Conn]bool)

	broadcast := func(src net.Conn, packet []byte) {
		mu.Lock()
		defer mu.Unlock()
		for c := range clients {
			if c == src {
				continue
			}
			_ = c.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
			if _, err := c.Write(packet); err != nil {
				c.Close()
				delete(clients, c)
			}
		}
	}

	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		mu.Lock()
		clients[conn] = true
		mu.Unlock()

		go func(c net.Conn) {
			defer func() {
				mu.Lock()
				delete(clients, c)
				mu.Unlock()
				c.Close()
			}()

			lenBuf := make([]byte, 4)
			for {
				if _, err := io.ReadFull(c, lenBuf); err != nil {
					return
				}
				n := binary.BigEndian.Uint32(lenBuf)
				if n > 65535 {
					return
				}
				packet := make([]byte, 4+n)
				copy(packet[:4], lenBuf)
				if _, err := io.ReadFull(c, packet[4:]); err != nil {
					return
				}
				broadcast(c, packet)
			}
		}(conn)
	}
}

// EnsureSwitch ensures the background L2 switch process is running for the given cluster directory.
func EnsureSwitch(clusterDir string) error {
	pidPath := filepath.Join(clusterDir, "switch.pid")
	sockPath := filepath.Join(clusterDir, "sw.sock")

	if b, err := os.ReadFile(pidPath); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
			if err := syscall.Kill(pid, 0); err == nil {
				if st, err := os.Stat(sockPath); err == nil && st.Mode()&os.ModeSocket != 0 {
					return nil // Already running
				}
			}
		}
	}

	_ = os.Remove(sockPath)
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot get vmgen executable: %w", err)
	}

	logFile, err := os.OpenFile(filepath.Join(clusterDir, "switch.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}

	cmd := exec.Command(exe, "_switch", sockPath)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("failed to start cluster switch: %w", err)
	}
	logFile.Close()

	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0644)

	// Wait up to 5s for socket
	for i := 0; i < 50; i++ {
		if st, err := os.Stat(sockPath); err == nil && st.Mode()&os.ModeSocket != 0 {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("the cluster switch did not start (see %s/switch.log)", clusterDir)
}

// StopSwitch kills the switch process for a cluster directory.
func StopSwitch(clusterDir string) {
	pidPath := filepath.Join(clusterDir, "switch.pid")
	sockPath := filepath.Join(clusterDir, "sw.sock")
	if b, err := os.ReadFile(pidPath); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	_ = os.Remove(pidPath)
	_ = os.Remove(sockPath)
}
