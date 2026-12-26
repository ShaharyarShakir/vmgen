package envs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"

	"vmgen/internal/nixenv"
)

// hostPrograms is what making and starting a machine runs on this computer. mise is not listed: vmgen
// downloads it when it is missing.
var hostPrograms = []string{"qemu-system-x86_64", "qemu-img", "virtiofsd", "passt", "sfdisk", "ssh", "ssh-keygen"}

const kvmDevice = "/dev/kvm"

// CheckHost says what this computer is missing to run machines, and what to do about it.
func CheckHost() error {
	err := checkThisHost()
	if why := nixenv.Failure(); err != nil && why != nil {
		return fmt.Errorf("%w\n%w", err, why)
	}
	return err
}

func checkThisHost() error {
	return checkHost(exec.LookPath,
		func() string {
			b, _ := exec.Command("virtiofsd", "--help").CombinedOutput()
			return string(b)
		},
		func() string {
			b, _ := exec.Command("passt", "--help").CombinedOutput()
			return string(b)
		},
		func() error {
			f, err := os.OpenFile(kvmDevice, os.O_RDWR, 0)
			if err == nil {
				f.Close()
			}
			return err
		}, distro())
}

func checkHost(look func(string) (string, error), virtiofsdHelp, passtHelp func() string, openKVM func() error, distro string) error {
	var missing []string
	for _, p := range hostPrograms {
		if _, err := look(p); err != nil {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing on this computer: %s\n%s", strings.Join(missing, " "), installHint(distro))
	}
	// older ones cannot serve a folder read-only, and machines must not be able to change the shared tools
	if !strings.Contains(virtiofsdHelp(), "--readonly") {
		return errors.New("virtiofsd is too old (vmgen needs --readonly, version 1.11 or later)\n" + nixHint)
	}
	// older ones cannot keep this computer's localhost away from the machine, or cannot use a name server on it
	if h := passtHelp(); !strings.Contains(h, "--map-host-loopback") || !strings.Contains(h, "--dns-host") {
		return errors.New("passt is too old (vmgen needs --dns-host, version 2024_10_30 or later)\n" + nixHint)
	}
	switch err := openKVM(); {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrPermission):
		return errors.New("no permission for /dev/kvm; run: sudo usermod -aG kvm $USER   then log out and in")
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("there is no /dev/kvm: turn virtualization on in the firmware (inside a VM or WSL2: nested virtualization)")
	default:
		return fmt.Errorf("cannot open /dev/kvm: %w", err)
	}
}

const nixHint = "with Nix, vmgen brings its own: in a clone of the repository run: nix profile install ."

// installHint is the command for this distribution. distro is ID and ID_LIKE of /etc/os-release.
func installHint(distro string) string {
	ids := strings.Fields(distro)
	// 24.04's virtiofsd is too old, and the AppArmor profile of 26.04's passt refuses vmgen's socket
	if slices.Contains(ids, "ubuntu") {
		return nixHint + "\n(Ubuntu's own packages do not work with vmgen: https://shaharyarshakir.github.io/vmgen/install/)"
	}
	for _, id := range ids {
		switch id {
		case "debian":
			return "install: sudo apt install qemu-system-x86 qemu-utils virtiofsd passt fdisk openssh-client\nor " + nixHint
		case "fedora":
			return "install: sudo dnf install qemu-system-x86-core qemu-img virtiofsd passt util-linux openssh-clients\nor " + nixHint
		case "arch":
			return "install: sudo pacman -S qemu-system-x86 qemu-img virtiofsd passt util-linux openssh\nor " + nixHint
		}
	}
	return nixHint
}

func distro() string {
	b, _ := os.ReadFile("/etc/os-release")
	var ids []string
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if ok && (k == "ID" || k == "ID_LIKE") {
			ids = append(ids, strings.Trim(v, `"'`))
		}
	}
	return strings.Join(ids, " ")
}
