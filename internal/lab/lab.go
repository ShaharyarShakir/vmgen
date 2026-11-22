// Package lab describes practice labs: a ready-made set of machines for learning one subject. The first kind is a cybersecurity
// lab (an attacker machine plus optional, deliberately vulnerable targets). This file is pure data and logic; the commands that
// build the machines live in the cli package.
package lab

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind is one sort of lab.
type Kind struct {
	ID, Title, Note string
	Ready           bool // false: shown as "coming soon"
}

// Kinds lists the labs; cybersecurity is first, the others are announced.
var Kinds = []Kind{
	{"cyber", "Cybersecurity", "An attacker machine and practice targets you are allowed to break.", true},
	{"ansible", "Ansible", "A control node and a few servers to automate.", false},
	{"kubernetes", "Kubernetes", "Use Kubernetes in the Kubernetes area for now.", false},
	{"docker", "Docker and containers", "Coming soon.", false},
	{"mlops", "MLOps", "Coming soon.", false},
}

// Attacker is a machine you work from.
type Attacker struct {
	ID, Title, Note string
	Image           string // id in the image catalog
	RAM, Size       string
	Installer       bool // true: you click through the installer once, in the browser console
}

// Attackers are the three distributions offered.
var Attackers = []Attacker{
	{ID: "kali", Title: "Kali Linux", Image: "kali", RAM: "4G", Size: "40G", Installer: true,
		Note: "The best-known security distribution. Most courses and books use it. You run its installer once."},
	{ID: "parrot", Title: "Parrot Security", Image: "parrot-security", RAM: "4G", Size: "40G", Installer: true,
		Note: "Similar tools to Kali, a little lighter and with more privacy tools. You run its installer once."},
	{ID: "fedora-security", Title: "Fedora Security Lab", Image: "fedora:latest", RAM: "3G", Size: "30G",
		Note: "Fedora with the Security Lab tool set, installed for you automatically. Nothing to click through."},
}

// Port is one published port of a target.
type Port struct {
	Container int
	Note      string
	Web       bool // open it as a web page
}

// Target is something to practise against.
type Target struct {
	ID, Title string
	Level     string // "beginner", "intermediate", "advanced"
	Note      string // what it is, for someone new
	Start     string // what to try first
	Image     string // container image, or catalog id when VM is true
	VM        bool
	Ports     []Port
	Run       []string // extra engine run flags
	Cmd       []string // command to run in the container
	MemMB     int
	Warn      string // shown next to the option
}

// Targets is the catalog. Web apps are small containers on this computer; they are published on 127.0.0.1 only.
var Targets = []Target{
	{ID: "juice-shop", Title: "OWASP Juice Shop", Level: "beginner", Image: "docker.io/bkimminich/juice-shop", MemMB: 768,
		Note:  "A modern online shop with about a hundred hidden security flaws, and a scoreboard that tracks what you found.",
		Start: "Open it, then look for the scoreboard page. Try the challenges marked with one star.",
		Ports: []Port{{3000, "web", true}}},
	{ID: "dvwa", Title: "DVWA (Damn Vulnerable Web App)", Level: "beginner", Image: "docker.io/vulnerables/web-dvwa", MemMB: 512,
		Note:  "A small, old-style web site with the classic flaws (SQL injection, XSS, file upload) and a difficulty switch.",
		Start: "Log in as admin / password, press Create / Reset Database, then pick Security Level: Low.",
		Ports: []Port{{80, "web", true}}},
	{ID: "webgoat", Title: "OWASP WebGoat", Level: "beginner", Image: "docker.io/webgoat/webgoat", MemMB: 1024,
		Note:  "A guided course: each lesson explains one flaw and lets you exploit it.",
		Start: "Open /WebGoat, register any user name, and follow the lessons in order.",
		Ports: []Port{{8080, "web (add /WebGoat)", true}, {9090, "WebWolf", true}}},
	{ID: "bwapp", Title: "bWAPP", Level: "intermediate", Image: "docker.io/raesene/bwapp", MemMB: 512,
		Note:  "Over a hundred web flaws in one app, a good second step after DVWA.",
		Start: "Open /install.php once, then log in as bee / bug.",
		Ports: []Port{{80, "web", true}}},
	{ID: "metasploitable2", Title: "Metasploitable 2 (Linux server)", Level: "intermediate", Image: "docker.io/tleemcjr/metasploitable2", MemMB: 1024,
		Run: []string{"-it"}, Cmd: []string{"sh", "-c", "/bin/services.sh && tail -f /dev/null"},
		Note:  "A deliberately weak Linux server with many old services (FTP, SSH, Telnet, Samba, web). The classic place to learn scanning with nmap and exploiting with Metasploit.",
		Start: "From your attacker machine run: nmap -sV on the address shown, then look up what you find.",
		Warn:  "Community-made container image (about 1 GB).",
		Ports: []Port{{21, "FTP", false}, {22, "SSH", false}, {23, "Telnet", false}, {80, "web", true}, {445, "Samba", false}}},
	{ID: "windows", Title: "Windows target (virtual machine)", Level: "advanced", Image: "windows-10", VM: true, MemMB: 4096,
		Note:  "A real Windows machine to practise Windows attacks against.",
		Start: "Install Windows once in the browser console. It needs a licence to activate.",
		Warn:  "Needs 4 GB more memory and a download of several GB. Not recommended on an 8 GB computer."},
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,24}$`)

// ValidName reports whether s can name a lab (it becomes part of machine and container names).
func ValidName(s string) bool { return nameRE.MatchString(s) }

// KindByID finds a lab kind.
func KindByID(id string) (Kind, bool) {
	for _, k := range Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

// AttackerByID finds an attacker distribution.
func AttackerByID(id string) (Attacker, bool) {
	for _, a := range Attackers {
		if a.ID == id {
			return a, true
		}
	}
	return Attacker{}, false
}

// TargetByID finds a target.
func TargetByID(id string) (Target, bool) {
	for _, t := range Targets {
		if t.ID == id {
			return t, true
		}
	}
	return Target{}, false
}

// ParseTargets splits "a,b" into known target ids; it rejects unknown or repeated ones.
func ParseTargets(s string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, id := range strings.Split(s, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := TargetByID(id); !ok {
			return nil, fmt.Errorf("unknown target '%s'", id)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// Lab is a lab on disk.
type Lab struct {
	Name     string
	Kind     string
	Attacker string            // attacker id
	Targets  []string          // target ids
	Ports    map[string]string // "target/containerPort" -> host port
	Created  string
	Net      string // "private" (own network, targets in one VM) or "simple" (containers on this computer)
	Idx      int    // numbers the private network 10.88.IDX.0/24
}

// Private says whether the lab has its own virtual network.
func (l *Lab) Private() bool { return l.Net == "private" }

// AttackerIP is the attacker's address on the private network.
func (l *Lab) AttackerIP() string { return fmt.Sprintf("10.88.%d.10", l.Idx) }

// AttackerMAC is the attacker's card on the private network.
func (l *Lab) AttackerMAC() string { return fmt.Sprintf("52:54:00:88:%02x:0a", l.Idx) }

// TargetsVM is the machine that runs every container target of a private lab.
func (l *Lab) TargetsVM() string { return l.Name + "-targets" }

// TargetsMAC is that machine's card on the private network.
func (l *Lab) TargetsMAC() string { return fmt.Sprintf("52:54:00:88:%02x:14", l.Idx) }

// TargetIP is the private address of a target: containers are .21 and up (each has its own), VM targets .41 and up.
func (l *Lab) TargetIP(id string) string {
	c, v := 0, 0
	for _, x := range l.Targets {
		t, _ := TargetByID(x)
		n := 0
		if t.VM {
			v++
			n = 40 + v
		} else {
			c++
			n = 20 + c
		}
		if x == id {
			return fmt.Sprintf("10.88.%d.%d", l.Idx, n)
		}
	}
	return ""
}

// VMTargetMAC is the private-network card of a VM target (its last number matches its address).
func (l *Lab) VMTargetMAC(id string) string {
	var n int
	fmt.Sscanf(l.TargetIP(id), "10.88.%d.%d", new(int), &n)
	return fmt.Sprintf("52:54:00:88:%02x:%02x", l.Idx, n)
}

// HasContainers says whether any target runs as a container.
func (l *Lab) HasContainers() bool {
	for _, x := range l.Targets {
		if t, _ := TargetByID(x); !t.VM {
			return true
		}
	}
	return false
}

// AttackerVM is the machine name of the attacker.
func (l *Lab) AttackerVM() string { return l.Name + "-attacker" }

// TargetVM is the machine name of a VM target.
func (l *Lab) TargetVM(id string) string { return l.Name + "-" + id }

// Container is the container name of a target.
func (l *Lab) Container(id string) string { return "vmgen-lab-" + l.Name + "-" + id }

// HostPort is the port on this computer that reaches a container port, or 0.
func (l *Lab) HostPort(target string, container int) int {
	n, _ := strconv.Atoi(l.Ports[fmt.Sprintf("%s/%d", target, container)])
	return n
}

// Dir is where a lab's record lives.
func Dir(base, name string) string { return filepath.Join(base, ".labs", name) }

// Names lists the labs, sorted.
func Names(base string) []string {
	ents, _ := os.ReadDir(filepath.Join(base, ".labs"))
	var out []string
	for _, e := range ents {
		if _, err := os.Stat(filepath.Join(base, ".labs", e.Name(), "lab.env")); err == nil {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// Exists reports whether a lab by that name is recorded.
func Exists(base, name string) bool {
	_, err := os.Stat(filepath.Join(Dir(base, name), "lab.env"))
	return err == nil
}

// Load reads a lab record.
func Load(base, name string) (*Lab, error) {
	b, err := os.ReadFile(filepath.Join(Dir(base, name), "lab.env"))
	if err != nil {
		return nil, fmt.Errorf("no lab called '%s' (vmgen lab ls)", name)
	}
	l := &Lab{Name: name, Ports: map[string]string{}, Net: "simple"}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch {
		case k == "kind":
			l.Kind = v
		case k == "attacker":
			l.Attacker = v
		case k == "targets":
			l.Targets, _ = ParseTargets(v)
		case k == "created":
			l.Created = v
		case k == "net":
			l.Net = v
		case k == "idx":
			l.Idx, _ = strconv.Atoi(v)
		case strings.HasPrefix(k, "port."):
			l.Ports[strings.TrimPrefix(k, "port.")] = v
		}
	}
	return l, nil
}

// Save writes a lab record.
func (l *Lab) Save(base string) error {
	if err := os.MkdirAll(Dir(base, l.Name), 0o755); err != nil {
		return err
	}
	if l.Created == "" {
		l.Created = time.Now().Format("2006-01-02")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "kind=%s\nattacker=%s\ntargets=%s\ncreated=%s\nnet=%s\nidx=%d\n", l.Kind, l.Attacker, strings.Join(l.Targets, ","), l.Created, l.Net, l.Idx)
	keys := make([]string, 0, len(l.Ports))
	for k := range l.Ports {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "port.%s=%s\n", k, l.Ports[k])
	}
	return os.WriteFile(filepath.Join(Dir(base, l.Name), "lab.env"), []byte(b.String()), 0o644)
}

// FreeIndex picks the lowest number no lab uses for its private network.
func FreeIndex(base string) (int, error) {
	used := map[int]bool{}
	for _, n := range Names(base) {
		if l, err := Load(base, n); err == nil {
			used[l.Idx] = true
		}
	}
	for i := 1; i < 250; i++ {
		if !used[i] {
			return i, nil
		}
	}
	return 0, fmt.Errorf("too many labs")
}

// usedPorts is every host port some lab already owns.
func usedPorts(base string) map[int]bool {
	used := map[int]bool{}
	for _, n := range Names(base) {
		if l, err := Load(base, n); err == nil {
			for _, p := range l.Ports {
				if v, e := strconv.Atoi(p); e == nil {
					used[v] = true
				}
			}
		}
	}
	return used
}

// AllocPorts picks a free host port (18000 and up, on 127.0.0.1) for every container port of the chosen targets.
func AllocPorts(base string, targets []string, webOnly bool) (map[string]string, error) {
	used := usedPorts(base)
	out := map[string]string{}
	next := 18000
	for _, id := range targets {
		t, _ := TargetByID(id)
		if t.VM {
			continue
		}
		for _, p := range t.Ports {
			if webOnly && !p.Web {
				continue
			}
			for ; next < 19000; next++ {
				if used[next] {
					continue
				}
				if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", next)); err == nil {
					ln.Close()
					break
				}
			}
			if next >= 19000 {
				return nil, fmt.Errorf("no free port between 18000 and 19000")
			}
			out[fmt.Sprintf("%s/%d", id, p.Container)] = strconv.Itoa(next)
			used[next] = true
			next++
		}
	}
	return out, nil
}

// RunArgs is the container engine command that starts one container target. Ports are published on 127.0.0.1 only, so nothing
// in a lab is reachable from outside this computer.
func (l *Lab) RunArgs(t Target) []string {
	a := []string{"run", "-d", "--name", l.Container(t.ID), "--label", "vmgen.lab=" + l.Name}
	if t.MemMB > 0 {
		a = append(a, "--memory", fmt.Sprintf("%dm", t.MemMB))
	}
	for _, p := range t.Ports {
		a = append(a, "-p", fmt.Sprintf("127.0.0.1:%d:%d", l.HostPort(t.ID, p.Container), p.Container))
	}
	a = append(a, t.Run...)
	a = append(a, t.Image)
	return append(a, t.Cmd...)
}

// FromAttacker is the address a target's port has when seen from a VM on this computer (10.0.2.2 is the computer itself).
func FromAttacker(hostPort int) string { return fmt.Sprintf("10.0.2.2:%d", hostPort) }

// FromHost is the address of a target's port on this computer.
func FromHost(hostPort int) string { return fmt.Sprintf("127.0.0.1:%d", hostPort) }

// RAMNeededMB estimates what the whole lab asks of the computer (attacker plus targets).
func RAMNeededMB(attacker string, targets []string, private bool) int {
	mb := 0
	if a, ok := AttackerByID(attacker); ok {
		n, _ := strconv.Atoi(strings.TrimSuffix(a.RAM, "G"))
		mb += n * 1024
	}
	cont := 0
	for _, id := range targets {
		if t, ok := TargetByID(id); ok {
			if t.VM || !private {
				mb += t.MemMB
			} else {
				cont += t.MemMB
			}
		}
	}
	if cont > 0 {
		mb += TargetsVMRAMGB(cont) * 1024
	}
	return mb
}

// TargetsVMRAMGB is the memory (whole GB) the targets machine of a private lab gets: 1 GB for its system plus the containers.
func TargetsVMRAMGB(containersMB int) int { return (1024 + containersMB + 1023) / 1024 }

// ParseContainerStates reads "name|state" lines from `engine ps -a --format '{{.Names}}|{{.State}}'`.
func ParseContainerStates(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if n, s, ok := strings.Cut(strings.TrimSpace(line), "|"); ok {
			m[n] = strings.ToLower(s)
		}
	}
	return m
}

// FedoraScript is run once on a new Fedora attacker: it installs the Security Lab tool set.
const FedoraScript = `#!/bin/bash
# vmgen lab: Fedora Security Lab tools
dnf -y group install security-lab || dnf -y install nmap wireshark-cli john hydra sqlmap nikto aircrack-ng
dnf -y install nmap curl git python3-pip 2>/dev/null || true
`

// AttackerNetCmd is the line that gives an attacker the lab address (NetworkManager, used by Kali, Parrot and Fedora).
func (l *Lab) AttackerNetCmd() string {
	return fmt.Sprintf(`sudo nmcli con add type ethernet con-name lab ifname "$(ip -o link | awk -F': ' '/%s/{print $2}')" ip4 %s/24 && sudo nmcli con up lab`, l.AttackerMAC(), l.AttackerIP())
}

// FedoraScriptPrivate is FedoraScript plus the lab address.
func (l *Lab) FedoraScriptPrivate() string {
	return FedoraScript + "\n# the private lab network\n" + l.AttackerNetCmd() + "\n"
}

// TargetsScript sets up the targets machine of a private lab: one address per target on the private network, docker, and every
// container published on its own address (and, for web pages, also on a port this computer can reach).
func (l *Lab) TargetsScript() string {
	var b strings.Builder
	addrs := []string{fmt.Sprintf("10.88.%d.20/24", l.Idx)}
	for _, id := range l.Targets {
		if t, _ := TargetByID(id); !t.VM {
			addrs = append(addrs, l.TargetIP(id)+"/24")
		}
	}
	b.WriteString("#!/bin/bash\n# vmgen lab: the machine that runs the practice targets\nset -e\n")
	fmt.Fprintf(&b, "sudo tee /etc/netplan/60-lab.yaml >/dev/null <<'Y'\nnetwork:\n  version: 2\n  ethernets:\n    lab0:\n      match:\n        macaddress: %q\n      set-name: lab0\n      dhcp4: false\n      addresses:\n", l.TargetsMAC())
	for _, a := range addrs {
		fmt.Fprintf(&b, "        - %s\n", a)
	}
	b.WriteString("Y\nsudo chmod 600 /etc/netplan/60-lab.yaml\nsudo netplan apply\n")
	b.WriteString("sudo apt-get update -y && sudo DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io\nsudo systemctl enable --now docker\n")
	b.WriteString("USERIP=$(ip -4 -o addr show scope global | awk '$2!=\"lab0\"{split($4,a,\"/\");print a[1];exit}')\n")
	for _, id := range l.Targets {
		t, _ := TargetByID(id)
		if t.VM {
			continue
		}
		name := l.Container(id)
		fmt.Fprintf(&b, "sudo docker rm -f %s >/dev/null 2>&1 || true\nsudo docker run -d --restart unless-stopped --name %s --memory %dm", name, name, t.MemMB)
		for _, p := range t.Ports {
			fmt.Fprintf(&b, " -p %s:%d:%d", l.TargetIP(id), p.Container, p.Container)
			if hp := l.HostPort(id, p.Container); hp > 0 {
				fmt.Fprintf(&b, " -p $USERIP:%d:%d", hp, p.Container)
			}
		}
		for _, r := range t.Run {
			fmt.Fprintf(&b, " %s", r)
		}
		fmt.Fprintf(&b, " %s", t.Image)
		for _, c := range t.Cmd {
			fmt.Fprintf(&b, " %q", c)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Forwards are the "host:guest" port forwards the targets machine needs so this computer can open the web targets.
func (l *Lab) Forwards() []string {
	var out []string
	for _, id := range l.Targets {
		t, _ := TargetByID(id)
		if t.VM {
			continue
		}
		for _, p := range t.Ports {
			if hp := l.HostPort(id, p.Container); hp > 0 {
				out = append(out, fmt.Sprintf("%d:%d", hp, hp))
			}
		}
	}
	return out
}
