package envs

// Windows travel through waypipe, one end inside the machine and one here. The two ends must be close in
// version: Debian 13 has 0.9.2, and 0.11 here broke every Vulkan program. So vmgen wants 0.9 here, and on Nix
// builds exactly Debian's version once (a few hundred KB).

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const waypipeNix = `with import <nixpkgs> { };
stdenv.mkDerivation {
  pname = "waypipe";
  version = "0.9.2";
  src = fetchurl {
    url = "https://gitlab.freedesktop.org/mstoeckl/waypipe/-/archive/v0.9.2/waypipe-v0.9.2.tar.gz";
    hash = "sha256-dtezTO0R3KVqbbh47IT3jR7vH5OzOxrXM28HlLc5VcI=";
  };
  nativeBuildInputs = [ meson ninja pkg-config wayland-scanner python3 ];
  buildInputs = [ lz4 zstd wayland wayland-protocols ];
  mesonFlags = [ "-Dwith_video=disabled" "-Dwith_dmabuf=disabled" "-Dwith_vaapi=disabled" "-Dman-pages=disabled" ];
}
`

var waypipeVersion = regexp.MustCompile(`waypipe 0\.9\.`)

func rightWaypipe(path string) bool {
	b, err := exec.Command(path, "--version").CombinedOutput()
	return err == nil && waypipeVersion.Match(b)
}

// hostWaypipe returns this computer's waypipe, building it the first time where Nix is there.
// It lives outside the caches, which machines can write.
func hostWaypipe(base string, out io.Writer) (string, error) {
	link := filepath.Join(base, ".host", "waypipe") // also keeps Nix from collecting it
	if p := filepath.Join(link, "bin", "waypipe"); rightWaypipe(p) {
		return p, nil
	}
	if p, err := exec.LookPath("waypipe"); err == nil && rightWaypipe(p) {
		return p, nil
	}
	if _, err := exec.LookPath("nix-build"); err != nil {
		return "", fmt.Errorf("this computer needs waypipe 0.9 (as in Debian 13: sudo apt install waypipe)")
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return "", err
	}
	fmt.Fprintln(out, "building waypipe 0.9.2 for this computer (once)")
	c := exec.Command("nix-build", "--expr", waypipeNix, "--out-link", link)
	if b, err := c.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		return "", fmt.Errorf("nix-build waypipe: %v: %s", err, strings.Join(lines[max(0, len(lines)-5):], "\n"))
	}
	return filepath.Join(link, "bin", "waypipe"), nil
}

// hostDisplay is this computer's Wayland display, or "" without one. A helper started outside the desktop
// session (over ssh, by a service) has no WAYLAND_DISPLAY, so the socket is looked for.
func hostDisplay() string {
	if d := os.Getenv("WAYLAND_DISPLAY"); d != "" {
		return d
	}
	m, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "wayland-[0-9]*"))
	for _, p := range m {
		if !strings.HasSuffix(p, ".lock") && os.Getenv("XDG_RUNTIME_DIR") != "" {
			return p
		}
	}
	return ""
}
