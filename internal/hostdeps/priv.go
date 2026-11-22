package hostdeps

import (
	"fmt"
	"os"

	"vmgen/internal/settings"
)

// Privilege returns the command prefix for the few steps that need root on the host (installing packages, `mvm setup`):
// nil when already root or when the setting says "none", else the tool from the `sudo` setting (VMGEN_SUDO), which by default
// is the first of sudo, doas, run0 that exists.
func Privilege() ([]string, error) {
	if os.Geteuid() == 0 {
		return nil, nil
	}
	want, _ := settings.Get("sudo")
	switch want {
	case "none":
		return nil, nil
	case "", "auto":
		for _, c := range []string{"sudo", "doas", "run0"} {
			if have(c) {
				return []string{c}, nil
			}
		}
		return nil, fmt.Errorf("this step needs root and none of sudo, doas or run0 was found: run it as root, or set the privilege tool with: vmgen config sudo TOOL")
	}
	if !have(want) {
		return nil, fmt.Errorf("the privilege tool '%s' (setting sudo / VMGEN_SUDO) was not found", want)
	}
	return []string{want}, nil
}

// PrivilegeName is the tool Privilege would use, "" when none is needed, and an error text when there is none.
func PrivilegeName() (string, error) {
	p, err := Privilege()
	if err != nil || len(p) == 0 {
		return "", err
	}
	return p[0], nil
}
