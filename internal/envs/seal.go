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

	"vmgen/internal/toolchain"
)

// What keeps a machine away from this computer and from the other machines: its network (passt), the sandbox
// around the folder servers, and a cargo and pnpm home of its own.

// passtArgs is the machine's network. passt runs as you, outside QEMU. With QEMU's own user network, 10.0.2.2
// was this computer's localhost, so a program inside reached every database and server here; the three "map"
// options leave no address that means this computer's localhost. The addresses stay those the base disk knows.
func passtArgs(sock string, sshPort int, ports []int) []string {
	args := []string{"--one-off", "--ipv4-only", "--socket", sock,
		"--address", "10.0.2.15", "--netmask", "24", "--gateway", "10.0.2.2", "--dns-forward", "10.0.2.3",
		"--no-map-gw", "--map-host-loopback", "none", "--map-guest-addr", "none",
		"--udp-ports", "none", "--tcp-ports", fmt.Sprintf("127.0.0.1/%d:22", sshPort)}
	for _, p := range ports {
		args = append(args, "--tcp-ports", fmt.Sprintf("127.0.0.1/%d", p))
	}
	return args
}

func passtSock(run string) string { return filepath.Join(run, "net.sock") }

// startNetwork starts passt. It goes to the background once its socket is there and ends with the machine.
func (e *Env) startNetwork(run string, sshPort int, logf *os.File) error {
	_ = os.WriteFile(e.dnsFile(), []byte(hostNameServer()), 0o600)
	c := exec.Command("passt", passtArgs(passtSock(run), sshPort, e.Ports)...)
	c.Stdout, c.Stderr = logf, logf
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Run(); err != nil {
		b, _ := os.ReadFile(logf.Name())
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		return fmt.Errorf("the machine's network (passt) did not start: %v: %s", err, lines[len(lines)-1])
	}
	return nil
}

// FileSandbox is virtiofsd's --sandbox value: "namespace" shows the server only the folder it shares. That
// needs user namespaces; where the system does not let programs make them, why says so.
func FileSandbox() (mode, why string) {
	return fileSandboxFrom(func(p string) string {
		b, _ := os.ReadFile("/proc/sys/" + p)
		return strings.TrimSpace(string(b))
	})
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
