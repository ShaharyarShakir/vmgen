package box

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)

// Engine detects podman or docker, or returns error if neither is available.
func Engine() (string, error) {
	if e := os.Getenv("VMGEN_CONTAINER_ENGINE"); e != "" {
		if _, err := exec.LookPath(e); err == nil {
			return e, nil
		}
	}
	for _, e := range []string{"podman", "docker"} {
		if _, err := exec.LookPath(e); err == nil {
			return e, nil
		}
	}
	return "", fmt.Errorf("no container engine: install podman (NixOS: virtualisation.podman.enable = true) or docker")
}

// NeedDistrobox verifies that distrobox is installed on host.
func NeedDistrobox() error {
	if _, err := exec.LookPath("distrobox"); err != nil {
		return fmt.Errorf("distrobox not found (NixOS: nix-shell -p distrobox, or add it to your packages)")
	}
	return nil
}

// ValidateName ensures container or box name satisfies naming rules.
func ValidateName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("name '%s': letters, digits, - _ . (max 63)", name)
	}
	return nil
}

// ResolveImage maps short distro names to full container registry image URIs.
func ResolveImage(img string) (string, error) {
	if strings.Contains(img, "/") {
		return img, nil
	}
	name := img
	tag := ""
	if idx := strings.Index(img, ":"); idx >= 0 {
		name = img[:idx]
		tag = img[idx+1:]
	}

	switch name {
	case "ubuntu":
		if tag == "" {
			tag = "24.04"
		}
		return "docker.io/library/ubuntu:" + tag, nil
	case "debian":
		if tag == "" {
			tag = "12"
		}
		return "docker.io/library/debian:" + tag, nil
	case "fedora":
		if tag == "" {
			tag = "latest"
		}
		return "registry.fedoraproject.org/fedora-toolbox:" + tag, nil
	case "arch", "archlinux":
		if tag == "" {
			tag = "latest"
		}
		return "docker.io/library/archlinux:" + tag, nil
	case "alpine":
		if tag == "" {
			tag = "latest"
		}
		return "docker.io/library/alpine:" + tag, nil
	case "rocky":
		if tag == "" {
			tag = "9"
		}
		return "quay.io/rockylinux/rockylinux:" + tag, nil
	case "alma", "almalinux":
		if tag == "" {
			tag = "9"
		}
		return "docker.io/library/almalinux:" + tag, nil
	case "opensuse", "tumbleweed":
		if tag == "" {
			tag = "latest"
		}
		return "registry.opensuse.org/opensuse/distrobox:" + tag, nil
	case "kali":
		if tag == "" {
			tag = "latest"
		}
		return "docker.io/kalilinux/kali-rolling:" + tag, nil
	case "parrot":
		if tag == "" {
			tag = "latest"
		}
		return "docker.io/parrotsec/security:" + tag, nil
	default:
		return "", fmt.Errorf("unknown image '%s': use ubuntu:24.04, debian:12, fedora, arch, alpine, rocky, alma, opensuse, kali, parrot or a full name like quay.io/org/img:tag", img)
	}
}

// NormalizeState standardizes container status strings.
func NormalizeState(st string) string {
	s := strings.ToLower(st)
	if s == "running" || strings.HasPrefix(s, "up") {
		return "running"
	}
	return "stopped"
}

// ContainerRow represents a listed container row.
type ContainerRow struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Image   string `json:"image"`
	Created string `json:"created"`
	Ports   string `json:"ports"`
	Kind    string `json:"kind"`
}

// ListRows lists containers filtered by kind (distrobox or vmgen).
func ListRows(kind string) ([]ContainerRow, error) {
	eng, err := Engine()
	if err != nil {
		return nil, err
	}

	lbl := "vmgen.managed=1"
	outKind := "container"
	if kind == "distrobox" {
		lbl = "manager=distrobox"
		outKind = "box"
	}

	cmd := exec.Command(eng, "ps", "-a", "--filter", "label="+lbl, "--format", "{{.Names}}\t{{.State}}\t{{.Image}}\t{{.CreatedAt}}\t{{.Ports}}")
	out, err := cmd.Output()
	if err != nil {
		return nil, nil // If engine ps fails (e.g. daemon stopped), return empty slice
	}

	var rows []ContainerRow
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) >= 3 {
			name := parts[0]
			st := NormalizeState(parts[1])
			img := parts[2]
			created := ""
			ports := ""
			if len(parts) >= 4 {
				created = parts[3]
			}
			if len(parts) >= 5 {
				ports = parts[4]
			}
			rows = append(rows, ContainerRow{
				Name:    name,
				State:   st,
				Image:   img,
				Created: created,
				Ports:   ports,
				Kind:    outKind,
			})
		}
	}
	return rows, nil
}

// Exists checks if a container or box exists.
func Exists(kind, name string) bool {
	rows, err := ListRows(kind)
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.Name == name {
			return true
		}
	}
	return false
}
