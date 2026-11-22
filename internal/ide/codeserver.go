package ide

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"vmgen/internal/space"
)

type CodeServerInstance struct {
	WorkspaceName string `json:"workspace_name"`
	Folder        string `json:"folder"`
	Port          int    `json:"port"`
	URL           string `json:"url"`
	ContainerName string `json:"container_name"`
	Running       bool   `json:"running"`
	StatusText    string `json:"status_text"`
}

func containerEngine() string {
	if _, err := exec.LookPath("podman"); err == nil {
		return "podman"
	}
	if _, err := exec.LookPath("docker"); err == nil {
		return "docker"
	}
	return "podman"
}

// IsPortListening checks if a local port is currently open.
func IsPortListening(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 600*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// CleanContainerName normalizes workspace name for container labels.
func CleanContainerName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "-")
	name = strings.ReplaceAll(name, "_", "-")
	return "vmgen-code-" + name
}

// CheckCodeServer checks if a Code-Server container or process is active for the workspace.
func CheckCodeServer(name string, port int) bool {
	cName := CleanContainerName(name)
	eng := containerEngine()
	out, err := exec.Command(eng, "ps", "--filter", "name="+cName, "--format", "{{.Status}}").CombinedOutput()
	if err == nil && strings.Contains(strings.ToLower(string(out)), "up") {
		return true
	}
	// Direct HTTP health check
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	if err == nil {
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
	return IsPortListening(port)
}

// StartCodeServer launches an in-browser VS Code container bound to the workspace folder.
func StartCodeServer(name, folder string, port int) (*CodeServerInstance, error) {
	if port <= 0 {
		port = 8443
	}
	cName := CleanContainerName(name)
	eng := containerEngine()

	// Check if already active
	if CheckCodeServer(name, port) {
		return &CodeServerInstance{
			WorkspaceName: name,
			Folder:        folder,
			Port:          port,
			URL:           fmt.Sprintf("http://127.0.0.1:%d/?folder=/home/coder/project", port),
			ContainerName: cName,
			Running:       true,
			StatusText:    fmt.Sprintf("Online on :%d", port),
		}, nil
	}

	// Remove stale container if stopped
	_ = exec.Command(eng, "rm", "-f", cName).Run()

	home, _ := os.UserHomeDir()
	configDir := filepath.Join(home, ".vms", ".codeserver")
	_ = os.MkdirAll(configDir, 0755)

	args := []string{
		"run", "-d",
		"--name", cName,
		"-p", fmt.Sprintf("127.0.0.1:%d:8080", port),
		"-v", fmt.Sprintf("%s:/home/coder/project:Z", folder),
		"-v", fmt.Sprintf("%s:/home/coder/.local/share/code-server:Z", configDir),
		"--restart=unless-stopped",
		"docker.io/codercom/code-server:latest",
		"--auth", "none",
		"--disable-telemetry",
		"--disable-update-check",
		"/home/coder/project",
	}

	out, err := exec.Command(eng, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("failed to start code-server container: %s (%w)", string(out), err)
	}

	return &CodeServerInstance{
		WorkspaceName: name,
		Folder:        folder,
		Port:          port,
		URL:           fmt.Sprintf("http://127.0.0.1:%d/?folder=/home/coder/project", port),
		ContainerName: cName,
		Running:       true,
		StatusText:    fmt.Sprintf("Online on :%d", port),
	}, nil
}

// StopCodeServer terminates the code-server container.
func StopCodeServer(name string) error {
	cName := CleanContainerName(name)
	eng := containerEngine()
	out, err := exec.Command(eng, "stop", cName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to stop code-server %s: %s (%w)", name, string(out), err)
	}
	return nil
}

// ListWorkspaceCodeServers discovers all registered workspaces and checks their Code-Server state.
func ListWorkspaceCodeServers(base string) []CodeServerInstance {
	var list []CodeServerInstance
	names := space.Names(base)
	defaultBasePort := 8443

	for i, n := range names {
		sp, err := space.Load(base, n)
		if err != nil {
			continue
		}
		port := sp.PortInt()
		if port <= 0 || port == 8080 {
			port = defaultBasePort + i
		}

		cName := CleanContainerName(n)
		running := CheckCodeServer(n, port)
		statusText := "Stopped"
		if running {
			statusText = fmt.Sprintf("Online on :%d", port)
		}

		list = append(list, CodeServerInstance{
			WorkspaceName: n,
			Folder:        sp.Folder,
			Port:          port,
			URL:           fmt.Sprintf("http://127.0.0.1:%d/?folder=/home/coder/project", port),
			ContainerName: cName,
			Running:       running,
			StatusText:    statusText,
		})
	}

	return list
}
