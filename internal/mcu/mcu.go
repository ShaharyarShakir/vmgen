// Package mcu connects vmgen spaces to Ghostboard (a local microcontroller simulator, an external project that
// vmgen never edits) and PlatformIO. Ghostboard comes from a built checkout (GHOSTBOARD_DIR or the
// ghostboard_dir setting); vmgen copies it once, version-stamped, into the shared tool store, which every
// space sees read-only at /opt/vmgen-tools. PlatformIO lives in the shared cache, so its toolchains are
// downloaded once for all spaces. vmgen never proxies Ghostboard's port: the existing port-forward code carries it.
package mcu

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vmgen/internal/settings"
	"vmgen/internal/sh"
)

// Where things are inside a machine.
const (
	GuestRoot    = "/opt/vmgen-tools/ghostboard"
	GuestCurrent = GuestRoot + "/current"
	PIOCore      = "/var/cache/vmgen/platformio"
)

// Dir returns the Ghostboard checkout to use: GHOSTBOARD_DIR, else the ghostboard_dir setting, else "".
func Dir() string {
	if d := strings.TrimSpace(os.Getenv("GHOSTBOARD_DIR")); d != "" {
		return d
	}
	v, _ := settings.Get("ghostboard_dir")
	return strings.TrimSpace(v)
}

// CheckTree says whether dir is a built Ghostboard checkout (it only reads).
func CheckTree(dir string) error {
	if dir == "" {
		return errors.New("Ghostboard is not set up: set GHOSTBOARD_DIR (or: vmgen config ghostboard_dir /path/to/ghostboard) to a built checkout")
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("GHOSTBOARD_DIR must be an absolute path, not %q", dir)
	}
	for _, f := range []string{"package.json", "bin/ghostboard"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("%s is not a Ghostboard checkout (missing %s)", dir, f)
		}
	}
	for _, f := range []string{"packages/cli/dist/index.js", "apps/web/dist/index.html", "node_modules"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("Ghostboard in %s is not built (missing %s): run 'pnpm install && pnpm build' there first", dir, f)
		}
	}
	return nil
}

// Stamp identifies this build of Ghostboard: its version, its git commit when there is one, and a hash of the CLI build.
func Stamp(dir string) string {
	ver := "0"
	if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		if i := strings.Index(string(b), `"version"`); i >= 0 {
			rest := string(b)[i+len(`"version"`):]
			if q := strings.Index(rest, `"`); q >= 0 {
				if e := strings.Index(rest[q+1:], `"`); e >= 0 {
					ver = rest[q+1 : q+1+e]
				}
			}
		}
	}
	rev := ""
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "--short", "HEAD").Output(); err == nil {
		rev = strings.TrimSpace(string(out))
	}
	h := sha256.New()
	if b, err := os.ReadFile(filepath.Join(dir, "packages/cli/dist/index.js")); err == nil {
		h.Write(b)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "apps/web/dist/index.html")); err == nil {
		h.Write(b)
	}
	s := ver + "-" + hex.EncodeToString(h.Sum(nil))[:8]
	if rev != "" {
		s = ver + "-" + rev + "-" + hex.EncodeToString(h.Sum(nil))[:6]
	}
	return s
}

// ToolDir is the host folder (inside the shared tool store) that holds the copies.
func ToolDir(base string) string { return filepath.Join(base, ".tools", "ghostboard") }

// Install copies the checkout into the tool store as <stamp> (once; a copy of an unchanged build is reused)
// and points "current" at it. The copy is read-only for the machines, which mount the store read-only.
func Install(base, dir string) (string, error) {
	if err := CheckTree(dir); err != nil {
		return "", err
	}
	stamp := Stamp(dir)
	root := ToolDir(base)
	dest := filepath.Join(root, stamp)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(dest, ".vmgen-ok")); err != nil {
		tmp, err := os.MkdirTemp(root, ".tmp-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(tmp)
		// .git and the editor/test leftovers are not needed to run it; symlinks (pnpm's) are kept as they are
		cp := exec.Command("sh", "-c", `cd "$1" && tar --exclude=.git --exclude=blink-test -cf - . | tar -C "$2" -xf -`, "sh", dir, tmp)
		if out, err := cp.CombinedOutput(); err != nil {
			return "", fmt.Errorf("copying Ghostboard failed: %v: %s", err, strings.TrimSpace(string(out)))
		}
		if err := os.WriteFile(filepath.Join(tmp, ".vmgen-ok"), []byte(stamp+"\n"), 0o644); err != nil {
			return "", err
		}
		_ = os.RemoveAll(dest)
		if err := os.Rename(tmp, dest); err != nil {
			return "", err
		}
	}
	link := filepath.Join(root, "current")
	tmpl := link + ".new"
	_ = os.Remove(tmpl)
	if err := os.Symlink(stamp, tmpl); err != nil { // relative: it must resolve inside the machine too
		return "", err
	}
	if err := os.Rename(tmpl, link); err != nil {
		return "", err
	}
	return stamp, nil
}

// ValidPort reports whether s is a TCP port number.
func ValidPort(s string) bool {
	n := 0
	if s == "" || len(s) > 5 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n >= 1 && n <= 65535
}

// SetupScript runs as root inside the machine: a "ghostboard" wrapper, a "pio" wrapper (PlatformIO is
// installed once into the shared cache by its official installer), and a systemd unit for "ghostboard serve".
func SetupScript(user string) string {
	return fmt.Sprintf(`set -e
mkdir -p /usr/local/bin %[3]s
cat > /usr/local/bin/ghostboard <<'WRAP'
#!/bin/sh
exec %[2]s/bin/ghostboard "$@"
WRAP
chmod 755 /usr/local/bin/ghostboard
export PLATFORMIO_CORE_DIR=%[3]s
if [ ! -x %[3]s/penv/bin/pio ]; then
  runuser -l %[1]s -c 'export PLATFORMIO_CORE_DIR=%[3]s; f=$(mktemp) && curl -fsSL -o "$f" https://raw.githubusercontent.com/platformio/platformio-core-installer/master/get-platformio.py && python3 "$f"; s=$?; rm -f "$f"; exit $s'
fi
ln -sf %[3]s/penv/bin/pio /usr/local/bin/pio
ln -sf %[3]s/penv/bin/platformio /usr/local/bin/platformio
cat > /etc/systemd/system/ghostboard.service <<UNIT
[Unit]
Description=Ghostboard (vmgen space)
After=network.target
[Service]
User=%[1]s
Environment=HOME=/home/%[1]s
Environment=PLATFORMIO_CORE_DIR=%[3]s
Environment="PATH=/usr/local/bin:/etc/vmgen/shims:/opt/vmgen-tools/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin"
WorkingDirectory=/workspace
ExecStart=/usr/local/bin/ghostboard serve --project /workspace
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
mkdir -p /etc/systemd/system/multi-user.target.wants
ln -sf ../ghostboard.service /etc/systemd/system/multi-user.target.wants/ghostboard.service
systemctl daemon-reload 2>/dev/null || true
`, user, GuestCurrent, PIOCore)
}

// PortScript prints the TCP port the ghostboard service listens on (empty line when it is not up yet). It reads
// the port of the service's own process (or a child of it) from /proc, because a minimal space has neither
// "ss" nor "pgrep", and it does not depend on how Ghostboard picks its port.
const PortScript = `pid=$(systemctl show -p MainPID --value ghostboard.service 2>/dev/null)
[ -n "$pid" ] && [ "$pid" != 0 ] || exit 0
for p in $(cat /proc/"$pid"/task/*/children 2>/dev/null) "$pid"; do
  for i in $(ls -l /proc/"$p"/fd 2>/dev/null | sed -n 's/.*socket:\[\([0-9]*\)\]$/\1/p'); do
    hex=$(awk -v i="$i" '$4=="0A" && $10==i {n=split($2,a,":"); print a[n]; exit}' /proc/net/tcp /proc/net/tcp6 2>/dev/null)
    if [ -n "$hex" ]; then echo "$((16#$hex))"; exit 0; fi
  done
done
`

// RunScript builds the firmware with PlatformIO, then runs it in Ghostboard (watching the firmware file).
// env is a PlatformIO environment name ("" for the default).
func RunScript(env string) string {
	pio, gb := "pio run", "ghostboard run --watch"
	if env != "" {
		pio = "pio run -e " + sh.Quote(env)
		gb = "ghostboard run --env " + sh.Quote(env) + " --watch"
	}
	return "set -e\ncd /workspace\nexport PLATFORMIO_CORE_DIR=" + PIOCore + "\n" + pio + "\nexec " + gb + "\n"
}

// ValidEnv reports whether s can be a PlatformIO environment name.
func ValidEnv(s string) bool {
	if s == "" || len(s) > 60 {
		return false
	}
	for i, c := range s {
		ok := c == '_' || c == '-' || c == '.' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !ok || (i == 0 && (c == '-' || c == '.')) {
			return false
		}
	}
	return true
}
