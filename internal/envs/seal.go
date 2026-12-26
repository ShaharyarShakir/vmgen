package envs

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/toolchain"
)

// What keeps a machine away from this computer and from the other machines: its network (passt), the sandbox
// around the folder servers, and a cargo and pnpm home of its own.

// passtArgs is the machine's network. passt runs as you, outside QEMU. With QEMU's own user network, 10.0.2.2
// was this computer's localhost, so a program inside reached every database and server here; the three "map"
// options leave no address that means this computer's localhost. The addresses stay those the base disk knows.
func passtArgs(sock string, sshPort int, ports []int, inNamespace bool) []string {
	args := []string{"--one-off", "--ipv4-only", "--socket", sock,
		"--address", "10.0.2.15", "--netmask", "24", "--gateway", "10.0.2.2", "--dns-forward", "10.0.2.3",
		"--map-guest-addr", "none", "--udp-ports", "none"}
	if inNamespace {
		// The namespace's "host" is the namespace: its loopback holds only these forwarded ports, and pasta, which
		// sets it up, maps nothing of this computer into it. passt needs the mapping on: a connection pasta forwards
		// in comes from the namespace's own address, and with the mapping off passt drops it.
		args = append(args, "--foreground", "--tcp-ports", fmt.Sprintf("%d:22", sshPort))
		for _, p := range ports {
			args = append(args, "--tcp-ports", fmt.Sprint(p))
		}
		return args
	}
	args = append(args, "--no-map-gw", "--map-host-loopback", "none", "--tcp-ports", fmt.Sprintf("127.0.0.1/%d:22", sshPort))
	for _, p := range ports {
		args = append(args, "--tcp-ports", fmt.Sprintf("127.0.0.1/%d", p))
	}
	return args
}

func passtSock(run string) string { return filepath.Join(run, "net.sock") }

// HostAddrs are this computer's own IPv4 addresses except loopback: its LAN, Docker, VPN and bridge addresses.
// A server that listens on all addresses answers on every one of them.
func HostAddrs() []string {
	var out []string
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

// netRules is the nftables table that runs inside the network's own namespace: nothing goes to one of this
// computer's own addresses, except name lookups to its name server (which may be one of them) and the ports pasta
// forwards in (it connects to the namespace's own address, which is this computer's). Everything else, the
// internet and other computers on the LAN, is as before. addrs and dns come from net, ports from validated options.
func netRules(addrs []string, dns string, ports []int) string {
	var b strings.Builder
	b.WriteString("table ip vmgen {\n chain out {\n  type filter hook output priority 0; policy accept;\n")
	b.WriteString("  ct state established,related accept\n")
	if dns != "" {
		fmt.Fprintf(&b, "  ip daddr %s udp dport 53 accept\n  ip daddr %s tcp dport 53 accept\n", dns, dns)
	}
	if len(addrs) > 0 {
		var ps []string
		for _, p := range ports {
			ps = append(ps, strconv.Itoa(p))
		}
		fmt.Fprintf(&b, "  ip daddr { %s } tcp dport { %s } accept\n", strings.Join(addrs, ", "), strings.Join(ps, ", "))
		fmt.Fprintf(&b, "  ip daddr { %s } drop\n", strings.Join(addrs, ", "))
	}
	b.WriteString(" }\n}\n")
	return b.String()
}

// pastaArgs puts passt in a network namespace of its own, joined to this computer's network by pasta (the same
// program family), so that netRules can stop it reaching this computer's own addresses. The host side of ssh and
// the -p ports is forwarded in by pasta; passt inside listens on the namespace's addresses, which nothing else
// can reach.
func pastaArgs(sshPort int, ports []int) []string {
	args := []string{"--config-net", "--quiet", "--ipv4-only", "--no-map-gw", "--map-host-loopback", "none",
		"--tcp-ns", "none", "--udp-ports", "none", "--udp-ns", "none", "--tcp-ports", fmt.Sprintf("127.0.0.1/%d", sshPort)}
	for _, p := range ports {
		args = append(args, "--tcp-ports", fmt.Sprintf("127.0.0.1/%d", p))
	}
	return args
}

// nsNameServer is where passt inside the namespace asks when this computer's name server is on its own loopback, as
// with systemd-resolved (127.0.0.53, the default on Ubuntu and Fedora): the namespace has a loopback of its own with
// nothing on it. pasta takes lookups to this address, port 53 only, to the real one.
const nsNameServer = "169.254.1.1"

// nameServerInside is the address passt inside the namespace asks instead of dns, and what pasta and passt must be
// told for it: nothing when dns is not on the loopback.
func nameServerInside(dns string) (addr string, pasta, passt []string) {
	if ip := net.ParseIP(dns); ip == nil || !ip.IsLoopback() {
		return dns, nil, nil
	}
	return nsNameServer, []string{"--dns-forward", nsNameServer, "--dns-host", dns}, []string{"--dns-host", nsNameServer}
}

// canIsolate says whether the network can run in a namespace: pasta and nft are there and the system lets
// programs make user namespaces. Otherwise passt runs on its own and a server here that listens on all
// addresses stays reachable from inside.
func canIsolate() (ok bool, why string) {
	for _, c := range []string{"pasta", "nft"} {
		if _, err := exec.LookPath(c); err != nil {
			return false, c + " is not installed"
		}
	}
	if mode, why := FileSandbox(); mode != "namespace" {
		return false, why
	}
	return true, ""
}

func (e *Env) rulesFile() string { return filepath.Join(e.runDir(), "net.nft") }

// startNetwork starts passt, in its own namespace where the system allows it (see canIsolate). It is ready once
// its socket is there and ends with the machine.
func (e *Env) startNetwork(run string, sshPort int, logf *os.File) error {
	ns := hostNameServer()
	_ = os.WriteFile(e.dnsFile(), []byte(ns), 0o600)
	var c *exec.Cmd
	if ok, why := canIsolate(); ok {
		dns, pastaDNS, passtDNS := nameServerInside(ns)
		if err := os.WriteFile(e.rulesFile(), []byte(netRules(HostAddrs(), dns, append([]int{sshPort}, e.Ports...))), 0o600); err != nil {
			return err
		}
		args := append(pastaArgs(sshPort, e.Ports), pastaDNS...)
		args = append(args, "--", "sh", "-c", `nft -f "$1" && shift && exec passt "$@"`, "sh", e.rulesFile())
		args = append(args, passtArgs(passtSock(run), sshPort, e.Ports, true)...)
		c = exec.Command("pasta", append(args, passtDNS...)...)
	} else {
		fmt.Fprintf(logf, "vmgen: the network is not isolated from this computer's addresses (%s)\n", why)
		c = exec.Command("passt", passtArgs(passtSock(run), sshPort, e.Ports, false)...)
	}
	c.Stdout, c.Stderr = logf, logf
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return fmt.Errorf("the machine's network did not start: %v", err)
	}
	died := make(chan error, 1)
	go func() { died <- c.Wait() }()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		select {
		case err := <-died:
			b, _ := os.ReadFile(logf.Name())
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			last := lines[len(lines)-1]
			_, why := FileSandbox()
			return fmt.Errorf("the machine's network (passt) did not start: %v: %s%s", err, last, namespaceHint(last, why))
		case <-time.After(20 * time.Millisecond):
		}
		if _, err := os.Stat(passtSock(run)); err == nil {
			return nil
		}
	}
	return fmt.Errorf("the machine's network (passt) did not start in 5 s; see %s", logf.Name())
}

// The downloads are shared between machines for reading only. A machine sees the shared cache with a layer of its
// own on top (overlayfs, mounted by the folder's server inside a user namespace, so without root): what it
// downloads goes into envs/NAME/cache-layer and stays there. Before, every machine wrote into the one folder, and a
// project could have changed a package, or a program such as Solana's platform-tools, for all the others.

func (e *Env) cacheLayer(base string) (upper, work, merged string) {
	d := e.dir(base)
	return filepath.Join(d, "cache-layer"), filepath.Join(d, "cache-work"), filepath.Join(d, "cache-merged")
}

// CacheLayer is the folder that holds what this machine downloaded into the shared cache.
func (e *Env) CacheLayer(base string) string { u, _, _ := e.cacheLayer(base); return u }

// canLayer says whether the layer can be made here: user namespaces are allowed and unshare is installed.
func canLayer() (ok bool, why string) {
	if _, err := exec.LookPath("unshare"); err != nil {
		return false, "unshare is not installed"
	}
	if mode, why := FileSandbox(); mode != "namespace" {
		return false, why
	}
	return true, ""
}

// layeredServer is the command that mounts the machine's layer over the shared cache and serves the result with
// virtiofsd, whose arguments (the --shared-dir among them) are args with the folder replaced. The folders are
// ours, not user values; they go in as arguments, not into the script.
func (e *Env) layeredServer(base string, args []string) (*exec.Cmd, error) {
	upper, work, merged := e.cacheLayer(base)
	for _, d := range []string{upper, work, merged} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// overlayfs wants an empty work folder, and it is only scratch space
	_ = os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return nil, err
	}
	var rest []string
	for _, a := range args {
		if strings.HasPrefix(a, "--shared-dir=") {
			a = "--shared-dir=" + merged
		}
		rest = append(rest, a)
	}
	script := `mount -t overlay overlay -o "lowerdir=$1,upperdir=$2,workdir=$3" "$4" && shift 4 && exec unshare --user --map-user="$UID_" --map-group="$GID_" virtiofsd "$@"`
	a := []string{"--user", "--map-root-user", "--mount", "--", "sh", "-c", script, "sh", toolchain.CacheDir(base), upper, work, merged}
	c := exec.Command("unshare", append(a, rest...)...)
	// the second namespace shows files that are yours as yours again (the first made them root's, to be allowed to mount)
	c.Env = append(os.Environ(), fmt.Sprintf("UID_=%d", os.Getuid()), fmt.Sprintf("GID_=%d", os.Getgid()))
	return c, nil
}

// FileSandbox is virtiofsd's --sandbox value: "namespace" shows the server only the folder it shares. That
// needs user namespaces; where the system does not let programs make them, why says so.
func FileSandbox() (mode, why string) {
	return fileSandboxFrom(func(p string) string {
		b, _ := os.ReadFile("/proc/sys/" + p)
		return strings.TrimSpace(string(b))
	})
}

// namespaceHint is what to do when passt could not sandbox itself (said is its last line) because the system refuses
// user namespaces (why, from FileSandbox). Ubuntu lets only programs it has an AppArmor profile for make them, and
// passt from Nix has none.
func namespaceHint(said, why string) string {
	if why == "" || !strings.Contains(said, "Failed to sandbox") {
		return ""
	}
	name, value, _ := strings.Cut(why, "=")
	hint := "\nthis system does not let programs make user namespaces (" + why + "), which passt and vmgen's isolation need"
	if value == "1" {
		hint += "; to allow them until the next boot: sudo sysctl -w " + name + "=0\nhttps://shaharyarshakir.github.io/vmgen/install/ says what that means"
	}
	return hint
}

func fileSandboxFrom(sysctl func(string) string) (mode, why string) {
	for _, off := range []struct{ name, value string }{
		{"kernel/apparmor_restrict_unprivileged_userns", "1"},
		{"kernel/unprivileged_userns_clone", "0"},
		{"user/max_user_namespaces", "0"},
	} {
		if sysctl(off.name) == off.value {
			return "none", strings.ReplaceAll(off.name, "/", ".") + "=" + off.value
		}
	}
	return "namespace", ""
}

// homeLinks shares downloads between machines, but not programs or settings: cargo's and pnpm's own folders
// are in the machine's home, and only their package folders are links into the shared cache. They were in the
// cache whole, where a program one project installed came first in the PATH of every other.
// Solana's platform-tools (1 GB) are there for the same reason, so they are downloaded once.
const homeLinks = `# vmgen: downloads shared between machines
for p in .cargo/registry:cargo/registry .cargo/git:cargo/git .local/share/pnpm/store:pnpm/store .cache/solana:solana; do
  if [ ! -e "$HOME/${p%%:*}" ] && [ ! -L "$HOME/${p%%:*}" ] && [ -w ` + toolchain.CacheMount + ` ]; then
    mkdir -p "$HOME/$(dirname "${p%%:*}")" "` + toolchain.CacheMount + `/${p#*:}" && ln -sT "` + toolchain.CacheMount + `/${p#*:}" "$HOME/${p%%:*}" 2>/dev/null || true
  fi
done
`

// waitShares is for machines whose base disk is from before vmgen-boot mounted everything itself: a login in the
// first half second waits until the tools and the cache are there.
const waitShares = `for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do
  [ -d ` + ToolsMount + `/installs ] && [ -d ` + toolchain.CacheMount + `/cargo/registry ] && break; sleep 0.1
done
`

const profileHead = "# written by vmgen\n"

// ownHomes moves the settings of a machine made before homeLinks to a cargo and pnpm home of its own.
func ownHomes(text, home string) string {
	for _, r := range [][2]string{
		{toolchain.CacheMount + "/cargo/bin:", home + "/.cargo/bin:"},
		{toolchain.CacheMount + "/pnpm:", home + "/.local/share/pnpm:"},
		{`CARGO_HOME="` + toolchain.CacheMount + `/cargo"`, `CARGO_HOME="` + home + `/.cargo"`},
		{`PNPM_HOME="` + toolchain.CacheMount + `/pnpm"`, `PNPM_HOME="` + home + `/.local/share/pnpm"`},
	} {
		text = strings.ReplaceAll(text, r[0], r[1])
	}
	return text
}

// sealGuestFiles brings the files the machine reads at boot up to date. It writes only what changes.
func (e *Env) sealGuestFiles(base string) error {
	u, err := currentUser()
	if err != nil {
		return err
	}
	for _, n := range []string{"environment", "profile.sh"} {
		p := filepath.Join(e.guestDir(base), n)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text := ownHomes(string(b), "/home/"+u.Name)
		if n == "profile.sh" && !strings.Contains(text, homeLinks) {
			text += homeLinks
		}
		if n == "profile.sh" && !strings.Contains(text, waitShares) {
			text = profileHead + waitShares + strings.TrimPrefix(text, profileHead)
		}
		if text == string(b) {
			continue
		}
		if err := writeAtomic(p, []byte(text)); err != nil {
			return err
		}
		if err := os.Chmod(p, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Allowed ports: a server on this computer's localhost that programs inside reach as their own localhost.
// They go through the helper's ssh connection, so only these ports exist inside.

func checkAllowed(ports []int) error {
	for _, p := range ports {
		if p < 1024 || p > 65535 {
			return fmt.Errorf("port %d: use 1024 to 65535", p)
		}
	}
	return nil
}

// Allow changes which of this computer's ports the machine may reach. A running machine gets them within
// about two seconds (AllowedNow).
func Allow(base string, e *Env, add, remove []int, out io.Writer) error {
	if err := checkAllowed(add); err != nil {
		return err
	}
	if e.Try && len(add) > 0 {
		return fmt.Errorf("a try machine does not get ports of this computer")
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return err
	}
	defer unlock()
	for _, p := range remove {
		if !slices.Contains(e.Allow, p) {
			return fmt.Errorf("%s is not allowed port %d", e.Name, p)
		}
	}
	for _, p := range add {
		if slices.Contains(e.Ports, p) {
			return fmt.Errorf("port %d goes the other way already: -p forwards it from %s to this computer", p, e.Name)
		}
		if !slices.Contains(e.Allow, p) {
			e.Allow = append(e.Allow, p)
		}
	}
	e.Allow = slices.DeleteFunc(e.Allow, func(p int) bool { return slices.Contains(remove, p) })
	slices.Sort(e.Allow)
	return e.save(base)
}

func (e *Env) allowedFile() string { return filepath.Join(e.runDir(), "allowed") }

// AllowedNow is the allowed ports that work inside at this moment.
func (e *Env) AllowedNow() []int {
	b, _ := os.ReadFile(e.allowedFile())
	var out []int
	for _, f := range strings.Fields(string(b)) {
		if p, err := strconv.Atoi(f); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// opener keeps the ports that are open inside in step with the allowed ones.
type opener struct {
	open   []int
	failed []int // said once, tried again each time: the port may be in use inside
	do     func(op string, port int) error
	say    func(error)
}

func (o *opener) update(want []int) (changed bool) {
	for _, p := range slices.Clone(o.open) {
		if !slices.Contains(want, p) {
			_ = o.do("cancel", p)
			o.open = slices.DeleteFunc(slices.Clone(o.open), func(x int) bool { return x == p })
			changed = true
		}
	}
	for _, p := range want {
		if slices.Contains(o.open, p) {
			continue
		}
		if err := o.do("forward", p); err != nil {
			if !slices.Contains(o.failed, p) {
				o.failed = append(o.failed, p)
				o.say(err)
			}
			continue
		}
		o.failed = slices.DeleteFunc(o.failed, func(x int) bool { return x == p })
		o.open = append(o.open, p)
		changed = true
	}
	return changed
}

// passt reads this computer's name server once, when it starts, so a laptop that moves to another network
// needs the new one passed in. nameServer is the first IPv4 one in a resolv.conf.
func nameServer(resolvConf string) string {
	for _, l := range strings.Split(resolvConf, "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "nameserver" {
			if ip := net.ParseIP(f[1]); ip != nil && ip.To4() != nil {
				return ip.String()
			}
		}
	}
	return ""
}

func hostNameServer() string {
	b, _ := os.ReadFile("/etc/resolv.conf")
	return nameServer(string(b))
}

func (e *Env) dnsFile() string { return filepath.Join(e.runDir(), "dns") }

// guestNameServer is what the machine must ask: passt's address while the server passt knows is still the one
// here, else the new one itself. "" is no change: none here now, or one only this computer can reach.
func guestNameServer(atStart, now string) string {
	switch ip := net.ParseIP(now); {
	case ip == nil:
		return ""
	case now == atStart:
		return "10.0.2.3"
	case ip.IsLoopback():
		return ""
	}
	return now
}

// setNameServer runs inside. The file it mounts over resolv.conf is gone after a restart, when passt has read
// the current server again. ip comes from net.ParseIP.
func setNameServer(ip string) string {
	return "sudo sh -c 'echo nameserver " + ip + " > /run/vmgen-resolv.conf; " +
		"mountpoint -q /etc/resolv.conf || mount --bind /run/vmgen-resolv.conf /etc/resolv.conf'"
}

// AllowSites changes which sites a try machine reaches beyond TrySites. It applies at once.
func AllowSites(base string, e *Env, add, remove []string, out io.Writer) error {
	if !e.Try {
		return fmt.Errorf("%s is not a try machine: it reaches every site already", e.Name)
	}
	for _, s := range add {
		if err := CheckSite(s); err != nil {
			return err
		}
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return err
	}
	defer unlock()
	for _, s := range remove {
		if !slices.Contains(e.Sites, s) {
			return fmt.Errorf("%s was not added to %s", s, e.Name)
		}
	}
	e.Sites = slices.DeleteFunc(union(e.Sites, add), func(s string) bool { return slices.Contains(remove, s) })
	return e.save(base)
}
