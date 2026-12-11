package space

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"vmgen/internal/sh"

	"vmgen/internal/registry"
	"vmgen/internal/vmrun"
)

// Space represents a vmgen workspace environment configuration.
type Space struct {
	Name       string
	Folder     string
	Hub        string
	Machine    string
	Distro     string
	Port       string
	Tools      string
	Packages   string
	Extensions string
	Services   string
	SvcPorts   string
	Ports      string
	Display    string
	DPort      string
	Autostart  string
	Dotfiles   string
	SSHPort    string
	Kube       string
	// Editor is "code-server" when the space runs the browser editor, "" when it does not (VS Code and Zed
	// connect over ssh instead). Records written before this field existed mean "code-server".
	Editor string
	// SSHAgent "1" forwards your ssh-agent into the space while it runs (vmgen space git NAME agent on).
	SSHAgent string
	// KubePort is the API port of the linked cluster on this computer, bridged into the space.
	KubePort string
	// Agents "1": the space has the coding agents and your saved logins for them (vmgen space agents NAME on).
	Agents string
}

func (s *Space) PortInt() int {
	p, _ := strconv.Atoi(s.Port)
	return p
}

func (s *Space) SSHPortInt() int {
	p, _ := strconv.Atoi(s.SSHPort)
	return p
}

func (s *Space) DPortInt() int {
	p, _ := strconv.Atoi(s.DPort)
	return p
}

func (s *Space) DistroFamily() string {
	d := strings.ToLower(s.Distro)
	switch {
	case strings.HasPrefix(d, "debian"), strings.HasPrefix(d, "ubuntu"):
		return "deb"
	case strings.HasPrefix(d, "arch"):
		return "arch"
	default:
		return "rpm"
	}
}

// ErrExists is returned by SaveNew when the space is already registered.
var ErrExists = errors.New("space already exists")

// Save writes the space record, replacing any earlier one.
func (s *Space) Save(base string) error { return s.save(base, false) }

// SaveNew writes the record only if none exists (O_EXCL): of two "space new" runs for one name, exactly one wins,
// and the loser cannot delete the winner's record when it cleans up.
func (s *Space) SaveNew(base string) error { return s.save(base, true) }

func (s *Space) save(base string, exclusive bool) error {
	dir := Dir(base)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, v := range []string{s.Name, s.Folder, s.Hub, s.Machine, s.Distro, s.Port, s.Tools, s.Packages, s.Extensions, s.Services, s.SvcPorts, s.Ports, s.Display, s.DPort, s.Autostart, s.Dotfiles, s.SSHPort, s.Kube, s.Editor, s.SSHAgent, s.KubePort, s.Agents} {
		if strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("space %q: a value contains a line break, which the .env file cannot hold", s.Name)
		}
	}
	if strings.ContainsAny(s.Name, "/\\") || s.Name == "" || strings.HasPrefix(s.Name, ".") {
		return fmt.Errorf("bad space name %q", s.Name)
	}
	content := fmt.Sprintf("folder=%s\nhub=%s\nmachine=%s\ndistro=%s\nport=%s\ntools=%s\npackages=%s\nextensions=%s\nservices=%s\nsvcports=%s\nports=%s\ndisplay=%s\ndport=%s\nautostart=%s\ndotfiles=%s\nsshport=%s\nkube=%s\neditor=%s\nsshagent=%s\nkubeport=%s\nagents=%s\n",
		s.Folder, s.Hub, s.Machine, s.Distro, s.Port, s.Tools, s.Packages, s.Extensions, s.Services, s.SvcPorts, s.Ports, s.Display, s.DPort, s.Autostart, s.Dotfiles, s.SSHPort, s.Kube, s.Editor, s.SSHAgent, s.KubePort, s.Agents)
	path := filepath.Join(dir, s.Name+".env")
	if !exclusive {
		return os.WriteFile(path, []byte(content), 0644)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if errors.Is(err, os.ErrExist) {
		return ErrExists
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

func (s *Space) Remove(base string) error {
	_ = os.Remove(filepath.Join(Dir(base), s.Name+".ctl"))
	return os.Remove(filepath.Join(Dir(base), s.Name+".env"))
}

// Dir returns the directory where space definitions live ($BASE/.spaces).
func Dir(base string) string {
	return filepath.Join(base, ".spaces")
}

// Names lists all registered spaces in base.
func Names(base string) []string {
	dir := Dir(base)
	matches, err := filepath.Glob(filepath.Join(dir, "*.env"))
	if err != nil {
		return nil
	}
	var names []string
	for _, m := range matches {
		name := strings.TrimSuffix(filepath.Base(m), ".env")
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Exists checks if a space exists.
func Exists(base, name string) bool {
	_, err := os.Stat(filepath.Join(Dir(base), name+".env"))
	return err == nil
}

// ByFolder searches for an existing space associated with the given directory.
func ByFolder(base, folder string) *Space {
	cleanFolder := filepath.Clean(folder)
	for _, n := range Names(base) {
		sp, err := Load(base, n)
		if err != nil {
			continue
		}
		if filepath.Clean(sp.Folder) == cleanFolder {
			return sp
		}
	}
	return nil
}

// Load loads a space configuration from $BASE/.spaces/NAME.env.
func Load(base, name string) (*Space, error) {
	path := filepath.Join(Dir(base), name+".env")
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("space '%s' not found: %w", name, err)
	}
	defer f.Close()

	sp := &Space{Name: name, Editor: "code-server"}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		switch key {
		case "folder":
			sp.Folder = val
		case "hub":
			sp.Hub = val
		case "machine":
			sp.Machine = val
		case "distro":
			sp.Distro = val
		case "port":
			sp.Port = val
		case "tools":
			sp.Tools = val
		case "packages":
			sp.Packages = val
		case "extensions":
			sp.Extensions = val
		case "services":
			sp.Services = val
		case "svcports":
			sp.SvcPorts = val
		case "ports":
			sp.Ports = val
		case "display":
			sp.Display = val
		case "dport":
			sp.DPort = val
		case "autostart":
			sp.Autostart = val
		case "kubeport":
			sp.KubePort = val
		case "agents":
			sp.Agents = val
		case "sshagent":
			sp.SSHAgent = val
		case "dotfiles":
			sp.Dotfiles = val
		case "sshport":
			sp.SSHPort = val
		case "kube":
			sp.Kube = val
		case "editor":
			sp.Editor = val
		}
	}
	return sp, sc.Err()
}

// SetKey updates a single key in the space's .env file.
func SetKey(base, name, key, val string) error {
	path := filepath.Join(Dir(base), name+".env")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	found := false
	for i, l := range lines {
		if strings.HasPrefix(l, key+"=") {
			lines[i] = fmt.Sprintf("%s=%s", key, val)
			found = true
			break
		}
	}
	if !found {
		lines = append(lines, fmt.Sprintf("%s=%s", key, val))
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0644)
}

// Default ignored directories for subfolder scanning
var ignoredDirs = map[string]bool{
	".git":         true,
	".github":      true,
	".gitlab":      true,
	".vscode":      true,
	".idea":        true,
	"node_modules": true,
	"target":       true,
	"dist":         true,
	"build":        true,
	"out":          true,
	".cache":       true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	"env":          true,
	".next":        true,
	".nuxt":        true,
	"vendor":       true,
	".turbo":       true,
	".gradle":      true,
}

// ScanSubdirectories recursively discovers all subdirectories under root up to maxDepth.
// It returns "." (root) as the first entry, followed by clean relative paths.
func ScanSubdirectories(root string, maxDepth int) ([]string, error) {
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("workspace directory '%s' not accessible", root)
	}

	root = filepath.Clean(root)
	results := []string{"."}

	var walk func(current string, depth int)
	walk = func(current string, depth int) {
		if depth > maxDepth {
			return
		}
		entries, err := os.ReadDir(current)
		if err != nil {
			return
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || ignoredDirs[name] {
				continue
			}

			fullPath := filepath.Join(current, name)
			rel, err := filepath.Rel(root, fullPath)
			if err == nil && rel != "." && rel != "" {
				results = append(results, filepath.ToSlash(rel))
			}
			walk(fullPath, depth+1)
		}
	}

	walk(root, 1)
	if len(results) > 1 {
		sort.Slice(results[1:], func(i, j int) bool {
			return results[1+i] < results[1+j]
		})
	}
	return results, nil
}

// GitRoot checks if dir is part of a git repository and returns the top-level root.
func GitRoot(dir string) (string, error) {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ResolveSubpath validates that subpath exists under spaceFolder and returns the clean relative path.
func ResolveSubpath(spaceFolder, subpath string) (string, error) {
	subpath = strings.TrimSpace(subpath)
	if subpath == "" || subpath == "." || subpath == "/" {
		return "", nil
	}
	subpath = strings.TrimPrefix(subpath, "/")
	subpath = strings.TrimPrefix(subpath, "workspace/")
	subpath = filepath.Clean(subpath)

	full := filepath.Join(spaceFolder, subpath)
	st, err := os.Stat(full)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("folder '%s' does not exist in workspace (%s)", subpath, spaceFolder)
	}
	return filepath.ToSlash(subpath), nil
}

// TargetWorkspacePath constructs the container path: /workspace or /workspace/<relpath>
func TargetWorkspacePath(subpath string) string {
	subpath = strings.TrimSpace(subpath)
	subpath = strings.TrimPrefix(subpath, "/")
	subpath = strings.TrimPrefix(subpath, "workspace/")
	if subpath == "" || subpath == "." {
		return "/workspace"
	}
	return "/workspace/" + filepath.ToSlash(subpath)
}

// PickSpace prompts the user to choose an existing space if none was provided.
func PickSpace(base, name string) (string, error) {
	if name != "" && Exists(base, name) {
		return name, nil
	}
	names := Names(base)
	if len(names) == 0 {
		return "", fmt.Errorf("no spaces found (create one: vmgen space create [FOLDER])")
	}
	if name != "" {
		return "", fmt.Errorf("no such space: %s (spaces: %s)", name, strings.Join(names, ", "))
	}
	if len(names) == 1 {
		return names[0], nil
	}
	return "", nil
}

// Base helper delegating to registry.Base()
func Base() string {
	return registry.Base()
}

// FreePort finds an unused host port for the space's web editor, starting from 8800.
func FreePort(base string) int {
	used := map[int]bool{}
	for _, n := range Names(base) {
		if sp, err := Load(base, n); err == nil && sp.PortInt() > 0 {
			used[sp.PortInt()] = true
		}
	}
	p := 8800
	for used[p] || registry.Listening(p) {
		p++
	}
	return p
}

// FreeSSHPort finds an unused host port for the space's sshd server, starting from 2900.
func FreeSSHPort(base string) int {
	used := map[int]bool{}
	for _, n := range Names(base) {
		if sp, err := Load(base, n); err == nil && sp.SSHPortInt() > 0 {
			used[sp.SSHPortInt()] = true
		}
	}
	p := 2900
	for used[p] || registry.Listening(p) {
		p++
	}
	return p
}

// HubSSH builds an exec.Cmd running SSH into the hub VM.
func HubSSH(base, hubName string, tty bool, remoteCmd ...string) (*exec.Cmd, error) {
	m, err := registry.Load(base, hubName)
	if err != nil {
		return nil, fmt.Errorf("cannot load hub '%s': %w", hubName, err)
	}
	if !vmrun.Listening(m) {
		if err := vmrun.Start(base, m); err != nil {
			return nil, fmt.Errorf("cannot start hub '%s': %w", hubName, err)
		}
	}
	args := AgentArgs()
	if tty {
		args = append(args, "-t")
	}
	args = append(args, "-p", m.Port, "-i", m.KeyPath())
	args = append(args, vmrun.SSHOpts...)
	if !AgentForwardWanted() { // a shared master connection never forwards the agent
		args = append(args, muxArgs(m)...)
	}
	args = append(args, "-o", "BatchMode=yes", m.VMUser+"@localhost")
	args = append(args, remoteCmd...)
	return exec.Command("ssh", args...), nil
}

// HubSudo builds an exec.Cmd running sudo with quoted arguments inside the hub VM.
func HubSudo(base, hubName string, tty bool, remoteCmd ...string) (*exec.Cmd, error) {
	quoted := make([]string, len(remoteCmd))
	for i, a := range remoteCmd {
		quoted[i] = sh.Quote(a)
	}
	cmdStr := "sudo " + strings.Join(quoted, " ")
	return HubSSH(base, hubName, tty, cmdStr)
}

// MachineState checks whether a container machine in the hub is running or stopped.
func MachineState(base, hubName, machineName string) string {
	// Asking for a state must never boot anything: a hub that is not running has no running machines.
	if hm, err := registry.Load(base, hubName); err != nil || !vmrun.Listening(hm) {
		return "stopped"
	}
	cmd, err := HubSSH(base, hubName, false, "machinectl", "show", machineName, "-p", "State", "--value")
	if err != nil {
		return "stopped"
	}
	out, err := cmd.Output()
	if err != nil {
		return "stopped"
	}
	st := strings.TrimSpace(string(out))
	if st == "running" {
		return "running"
	}
	return "stopped"
}

// EnsureTunnel ensures an SSH local port forward is active from localhost:port to hub:port.
func EnsureTunnel(base, hubName string, port int) error {
	if registry.Listening(port) {
		return nil
	}
	m, err := registry.Load(base, hubName)
	if err != nil {
		return fmt.Errorf("cannot load hub '%s': %w", hubName, err)
	}
	args := []string{
		"-f", "-N",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=30",
		"-o", "BatchMode=yes",
		"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", port, port),
		"-p", m.Port,
		"-i", m.KeyPath(),
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		m.VMUser + "@localhost",
	}
	cmd := exec.Command("ssh", append([]string{"-a"}, args...)...)
	_ = cmd.Run()

	for i := 0; i < 20; i++ {
		if registry.Listening(port) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !registry.Listening(port) {
		return fmt.Errorf("port %d could not be forwarded from hub %s", port, hubName)
	}
	return nil
}

// DetectTools inspects files in dir to suggest toolchains.
func DetectTools(dir string) []string {
	var tools []string
	if fileExists(filepath.Join(dir, "package.json")) ||
		fileExists(filepath.Join(dir, "pnpm-lock.yaml")) ||
		fileExists(filepath.Join(dir, "bun.lockb")) ||
		fileExists(filepath.Join(dir, "bun.lock")) {
		tools = append(tools, "node")
	}
	if fileExists(filepath.Join(dir, "pyproject.toml")) || fileExists(filepath.Join(dir, "requirements.txt")) || fileExists(filepath.Join(dir, "setup.py")) {
		tools = append(tools, "python")
	}
	if fileExists(filepath.Join(dir, "go.mod")) {
		tools = append(tools, "go")
	}
	if fileExists(filepath.Join(dir, "Cargo.toml")) {
		tools = append(tools, "rust")
	}
	if fileExists(filepath.Join(dir, "build.zig")) || fileExists(filepath.Join(dir, "build.zig.zon")) {
		tools = append(tools, "zig")
	}
	if fileExists(filepath.Join(dir, "CMakeLists.txt")) || fileExists(filepath.Join(dir, "Makefile")) || fileExists(filepath.Join(dir, "meson.build")) {
		tools = append(tools, "c")
	}
	if fileExists(filepath.Join(dir, "pom.xml")) || fileExists(filepath.Join(dir, "build.gradle")) || fileExists(filepath.Join(dir, "build.gradle.kts")) {
		tools = append(tools, "java")
	}
	return tools
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// SpaceToolsList contains all supported toolchain presets.
var SpaceToolsList = []string{
	"node", "bun", "pnpm", "rust", "zig", "c/cpp", "golang", "c#", "dotnet", "python", "go", "c", "cpp", "java", "git", "aws", "kube", "terraform",
	"embedded", "systems", "renode", "avr", "zephyr", "android", "flutter", "tauri", "electron", "qt", "talos",
}

// ToolBinaries returns the list of command binaries provided by a tool preset.
func ToolBinaries(tool string) []string {
	tool = strings.ToLower(strings.TrimSpace(tool))
	if idx := strings.Index(tool, "@"); idx != -1 {
		tool = tool[:idx]
	}
	switch tool {
	case "node", "nodejs":
		return []string{"node", "npm", "npx"}
	case "bun":
		return []string{"bun", "bunx"}
	case "pnpm":
		return []string{"pnpm", "pnpx"}
	case "rust":
		return []string{"cargo", "rustc", "rustdoc", "rustfmt", "clippy-driver", "cargo-clippy", "cargo-fmt"}
	case "zig":
		return []string{"zig"}
	case "foundry":
		return []string{"forge", "cast", "anvil", "chisel"}
	case "c", "cpp", "c++", "c/cpp", "clang":
		return []string{"clang", "clang++", "cc", "c++", "gcc", "g++", "clang-cpp", "cmake", "ctest", "lldb"}
	case "go", "golang":
		return []string{"go", "gofmt"}
	case "c#", "csharp", "dotnet":
		return []string{"dotnet"}
	case "python", "py", "uv":
		return []string{"uv", "uvx"}
	case "java":
		return []string{"java", "javac", "jar"}
	default:
		return []string{tool}
	}
}

// ToolPackages returns package names for a given tool preset and package-manager family.
func ToolPackages(family, tool string) string {
	switch tool {
	case "node", "nodejs", "bun", "pnpm", "go", "golang", "rust", "zig", "c#", "dotnet":
		if family == "deb" {
			return "curl tar gzip ca-certificates xz-utils"
		}
		return "curl tar gzip ca-certificates xz"
	case "python":
		switch family {
		case "deb":
			return "python3 python3-pip python3-venv curl ca-certificates"
		case "rpm":
			return "python3 python3-pip curl ca-certificates"
		case "arch":
			return "python python-pip curl ca-certificates"
		}
	case "cc", "c", "cpp", "c++", "c/cpp", "clang":
		switch family {
		case "deb":
			return "build-essential cmake gdb"
		case "rpm":
			return "gcc gcc-c++ make cmake gdb"
		case "arch":
			return "base-devel cmake gdb"
		}
	case "java":
		return "curl tar gzip ca-certificates"
	case "git":
		if family == "arch" {
			return "github-cli"
		}
		return "gh"
	case "aws", "terraform":
		return "unzip"
	case "kube":
		return "tar"
	case "talos":
		return "curl tar"
	case "embedded":
		switch family {
		case "deb":
			return "gcc-arm-none-eabi libnewlib-arm-none-eabi binutils-arm-none-eabi gdb-multiarch openocd cmake ninja-build clang picocom minicom usbutils dfu-util stlink-tools gcc-avr avr-libc avrdude qemu-system-arm python3 python3-venv python3-pip"
		case "rpm":
			return "arm-none-eabi-gcc-cs arm-none-eabi-newlib arm-none-eabi-binutils-cs gdb openocd cmake ninja-build clang picocom minicom usbutils dfu-util stlink avr-gcc avr-libc avrdude qemu-system-arm python3 python3-pip"
		case "arch":
			return "arm-none-eabi-gcc arm-none-eabi-newlib arm-none-eabi-binutils gdb openocd cmake ninja clang picocom minicom usbutils dfu-util stlink avr-gcc avr-libc avrdude qemu-system-arm python python-pip"
		}
	case "systems":
		return "clang lld lldb llvm gdb valgrind strace ltrace cmake ninja-build nasm make bison flex bc"
	case "renode":
		return "curl tar gzip"
	case "avr":
		switch family {
		case "deb", "rpm":
			return "simavr gcc-avr avr-libc avrdude make"
		case "arch":
			return "avr-gcc avr-libc avrdude make"
		}
	case "zephyr":
		switch family {
		case "deb":
			return "git cmake ninja-build gperf ccache device-tree-compiler wget xz-utils unzip python3 python3-venv python3-pip gcc-arm-none-eabi libnewlib-arm-none-eabi qemu-system-arm qemu-system-x86 gcc make"
		case "rpm":
			return "git cmake ninja-build gperf ccache dtc wget xz unzip python3 python3-pip arm-none-eabi-gcc-cs arm-none-eabi-newlib qemu-system-arm qemu-system-x86 gcc make"
		case "arch":
			return "git cmake ninja gperf ccache dtc wget xz unzip python python-pip arm-none-eabi-gcc arm-none-eabi-newlib qemu-system-arm qemu-system-x86 gcc make"
		}
	case "android":
		return "unzip curl tar gzip git ca-certificates"
	case "flutter":
		switch family {
		case "deb":
			return "git curl unzip xz-utils zip libglu1-mesa clang cmake ninja-build pkg-config libgtk-3-dev"
		case "rpm":
			return "git curl unzip xz zip mesa-libGLU clang cmake ninja-build pkgconf-pkg-config gtk3-devel"
		case "arch":
			return "git curl unzip xz zip glu clang cmake ninja pkgconf gtk3"
		}
	case "tauri":
		switch family {
		case "deb":
			return "build-essential curl wget file libwebkit2gtk-4.1-dev libssl-dev libxdo-dev libayatana-appindicator3-dev librsvg2-dev xz-utils"
		case "rpm":
			return "gcc gcc-c++ make curl wget file webkit2gtk4.1-devel openssl-devel libxdo-devel libappindicator-gtk3-devel librsvg2-devel xz"
		case "arch":
			return "base-devel curl wget file webkit2gtk-4.1 openssl xdotool libappindicator-gtk3 librsvg xz"
		}
	case "electron":
		switch family {
		case "deb":
			return "xz-utils xvfb libgtk-3-0 libnss3 libxss1 libasound2 libgbm1"
		case "rpm":
			return "xz xorg-x11-server-Xvfb gtk3 nss libXScrnSaver alsa-lib mesa-libgbm"
		case "arch":
			return "xz xorg-server-xvfb gtk3 nss libxss alsa-lib mesa"
		}
	case "qt":
		switch family {
		case "deb":
			return "qt6-base-dev qt6-declarative-dev qt6-tools-dev cmake ninja-build build-essential"
		case "rpm":
			return "qt6-qtbase-devel qt6-qtdeclarative-devel qt6-qttools-devel cmake ninja-build gcc-c++ make"
		case "arch":
			return "qt6-base qt6-declarative qt6-tools cmake ninja base-devel"
		}
	}
	return ""
}

// StopTunnels ends the ssh port forwards (EnsureTunnel) of a space: its editor port and the extra ports.
// Without it they keep running after the space is gone and hold the ports.
func StopTunnels(port int, extra string) {
	ports := []int{port}
	for _, f := range strings.Fields(extra) {
		if n, err := strconv.Atoi(f); err == nil {
			ports = append(ports, n)
		}
	}
	for _, p := range ports {
		if p > 0 && p < 65536 {
			_ = exec.Command("pkill", "-f", fmt.Sprintf("ssh .*-L 127\\.0\\.0\\.1:%d:127\\.0\\.0\\.1:%d ", p, p)).Run()
		}
	}
}

// HasEditor reports whether the space runs the browser editor (code-server).
func (s *Space) HasEditor() bool { return s.Editor == "code-server" }
