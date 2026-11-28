package cli

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"vmgen/internal/agent"
	"vmgen/internal/hub"
	"vmgen/internal/registry"
	"vmgen/internal/sh"
	"vmgen/internal/space"
)

// overlayDir holds a sandbox's layers on the hub's btrfs. The ID is eight hex digits (agent.Load).
func overlayDir(id string) string { return "/var/lib/machines/.vmgen/agents/" + id }

// overlayScript mounts a copy-on-write view of lower. The options keep the upper layer self-contained
// (no redirects or metadata-only copies), and its top folder gets lower's owner so the agent can write.
func overlayScript(id, lower string) (string, error) {
	if strings.ContainsAny(lower, ",:\\\n") { // these separate mount options and layers
		return "", fmt.Errorf("--sandbox cannot use a folder with , : or \\ in its path: %s", lower)
	}
	return fmt.Sprintf(`set -eu
L=%s
B=%s
mkdir -p "$B/upper" "$B/work" "$B/merged"
chmod 700 "$B"
chown --reference="$L" "$B/upper"
chmod --reference="$L" "$B/upper"
mount -t overlay overlay -o "lowerdir=$L,upperdir=$B/upper,workdir=$B/work,redirect_dir=off,metacopy=off,index=off" "$B/merged"
`, sh.Quote(lower), sh.Quote(overlayDir(id))), nil
}

func unmountScript(id string) string {
	m := sh.Quote(overlayDir(id) + "/merged")
	return "if mountpoint -q " + m + "; then umount " + m + " || umount -l " + m + "; fi\n"
}

// exportPy writes the upper layer as a tar stream: ops.json, then every regular file. It follows no links.
// Folders that tools fill with downloads or builds are left out when the folder did not have them.
const exportPy = `
import io, json, os, stat, sys, tarfile
upper, lower = sys.argv[1], sys.argv[2]
junk = {"node_modules", "__pycache__", ".venv", "target", ".cache", ".pytest_cache"}
ops, files, skipped = [], [], {}
def count(path):
    n = 0
    for _, dirs, names in os.walk(path):
        n += len(names)
    return n
def walk(rel):
    with os.scandir(os.path.join(upper, rel)) as it:
        entries = sorted(it, key=lambda e: e.name)
    for e in entries:
        p = rel + e.name
        st = e.stat(follow_symlinks=False)
        try:
            p.encode("utf-8")
        except UnicodeError:
            skipped["names that are not UTF-8"] = skipped.get("names that are not UTF-8", 0) + 1
            continue
        if e.name == ".git" or (e.name in junk and stat.S_ISDIR(st.st_mode) and not os.path.lexists(os.path.join(lower, p))):
            skipped[p] = count(e.path) if stat.S_ISDIR(st.st_mode) else 1
            continue
        if stat.S_ISCHR(st.st_mode) and st.st_rdev == 0:
            ops.append({"kind": "delete", "path": p})
        elif stat.S_ISDIR(st.st_mode):
            try:
                opaque = os.getxattr(e.path, "trusted.overlay.opaque", follow_symlinks=False) == b"y"
            except OSError:
                opaque = False
            if opaque:
                ops.append({"kind": "opaque", "path": p})
            walk(p + "/")
        elif stat.S_ISLNK(st.st_mode):
            ops.append({"kind": "link", "path": p, "link": os.readlink(e.path)})
        elif stat.S_ISREG(st.st_mode):
            ops.append({"kind": "file", "path": p, "mode": stat.S_IMODE(st.st_mode) & 0o777})
            files.append(p)
        if len(ops) > 20000:
            sys.exit("the sandbox changed more than 20000 files")
walk("")
out = tarfile.open(fileobj=sys.stdout.buffer, mode="w|", format=tarfile.PAX_FORMAT)
head = json.dumps({"ops": ops, "skipped": skipped}).encode()
info = tarfile.TarInfo("ops.json")
info.size = len(head)
out.addfile(info, io.BytesIO(head))
total = 0
for p in files:
    fd = os.open(os.path.join(upper, p), os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, "rb") as f:
        data = f.read((1 << 30) - total + 1)
    total += len(data)
    if total > 1 << 30:
        sys.exit("the changes are larger than 1 GB")
    info = tarfile.TarInfo("u/" + p)
    info.size = len(data)
    out.addfile(info, io.BytesIO(data))
out.close()
`

func (t localTarget) Export(r *agent.Run, w io.Writer) error {
	lower, ok := hub.HubPath(registry.Shares(t.base, r.Hub), r.Folder)
	if !ok {
		return fmt.Errorf("hub %s does not see %s", r.Hub, r.Folder)
	}
	// reading needs the hub; HubSudo boots it if it is stopped
	c, err := space.HubSudo(t.base, r.Hub, false, "python3", "-I", "-c", exportPy, overlayDir(r.ID)+"/upper", lower)
	if err != nil {
		return err
	}
	var errOut bytes.Buffer
	c.Stdout, c.Stderr = w, &errOut
	if err := c.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(errOut.String()))
	}
	return nil
}
