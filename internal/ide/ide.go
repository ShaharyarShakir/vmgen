package ide

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// FindZed locates the Zed editor binary on the host.
func FindZed() string {
	if z := os.Getenv("VMGEN_ZED"); z != "" {
		if p, err := exec.LookPath(z); err == nil {
			return p
		}
	}
	for _, c := range []string{"zeditor", "zed-editor"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("zed"); err == nil {
		out, err := exec.Command("zed", "--version").CombinedOutput()
		if err == nil && strings.HasPrefix(strings.ToLower(string(out)), "zed") {
			return p
		}
	}
	return ""
}

// FindCode locates the VS Code binary on the host.
func FindCode() string {
	if c := os.Getenv("VMGEN_CODE"); c != "" {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	for _, bin := range []string{"code", "codium", "code-insiders"} {
		if p, err := exec.LookPath(bin); err == nil {
			return p
		}
	}
	return ""
}

// ZedVMURI returns the SSH URI for opening a VM in Zed.
func ZedVMURI(name, user, port, subpath string) string {
	if subpath == "" {
		subpath = "/home/" + user
	}
	if !strings.HasPrefix(subpath, "/") {
		subpath = "/home/" + user + "/" + subpath
	}
	if port != "" {
		return fmt.Sprintf("ssh://localhost:%s%s", port, subpath)
	}
	return fmt.Sprintf("ssh://%s%s", name, subpath)
}

// ZedSpaceURI returns the SSH URI for opening a space in Zed.
func ZedSpaceURI(name, user string, port int, subpath string) string {
	if subpath == "" {
		subpath = "/home/" + user
	}
	if !strings.HasPrefix(subpath, "/") {
		subpath = "/home/" + user + "/" + subpath
	}
	if port > 0 {
		return fmt.Sprintf("ssh://localhost:%d%s", port, subpath)
	}
	return fmt.Sprintf("ssh://space-%s%s", name, subpath)
}

// ZedProtocolURL returns a clickable zed:// protocol URL for browsers and desktop links.
func ZedProtocolURL(name, user, port, subpath string) string {
	if subpath == "" {
		subpath = "/home/" + user
	}
	if !strings.HasPrefix(subpath, "/") {
		subpath = "/home/" + user + "/" + subpath
	}
	if port != "" {
		return fmt.Sprintf("zed://ssh/%s@localhost:%s%s", user, port, subpath)
	}
	return fmt.Sprintf("zed://ssh/%s%s", name, subpath)
}

// VSCodeProtocolURL returns a clickable vscode:// protocol URL for browsers and desktop links.
func VSCodeProtocolURL(hostAlias, subpath string) string {
	if !strings.HasPrefix(subpath, "/") {
		subpath = "/" + subpath
	}
	return fmt.Sprintf("vscode://vscode-remote/ssh-remote+%s%s", hostAlias, subpath)
}

// LaunchZed launches the local Zed binary on the host desktop.
func LaunchZed(targetURI string) error {
	zedBin := FindZed()
	if zedBin == "" {
		return fmt.Errorf("Zed editor not found in PATH or VMGEN_ZED")
	}
	cmd := exec.Command(zedBin, targetURI)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// LaunchCode launches the local VS Code binary on the host desktop.
func LaunchCode(remoteTarget, targetPath string) error {
	codeBin := FindCode()
	if codeBin == "" {
		return fmt.Errorf("VS Code (code/codium) not found in PATH or VMGEN_CODE")
	}
	cmd := exec.Command(codeBin, "--remote", remoteTarget, targetPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// LaunchHostPath launches Zed or VS Code on a local filesystem directory on the host desktop.
func LaunchHostPath(editor, targetPath string) error {
	switch editor {
	case "zed":
		zedBin := FindZed()
		if zedBin == "" {
			return fmt.Errorf("Zed editor not found in PATH or VMGEN_ZED")
		}
		cmd := exec.Command(zedBin, targetPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.Start()
	case "vscode", "code":
		codeBin := FindCode()
		if codeBin == "" {
			return fmt.Errorf("VS Code not found in PATH or VMGEN_CODE")
		}
		cmd := exec.Command(codeBin, targetPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.Start()
	default:
		return fmt.Errorf("unknown editor %s", editor)
	}
}
