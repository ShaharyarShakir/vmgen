package envs

import (
	"slices"
	"strings"
	"testing"
)

// These check what is decided here. Neither records nor reaches a machine; the sound path was tried by hand.
func TestMic(t *testing.T) {
	all, err := expand([]string{"mic"})
	pkgs := all.Packages
	if err != nil {
		t.Fatal(err)
	}
	if !(&Env{Packages: pkgs}).Mic() || (&Env{}).Mic() {
		t.Error("only a machine with the mic set may record")
	}
	if v := withSoundVars(map[string]string{}); v["PULSE_SERVER"] != guestPulse {
		t.Error("programs inside must use the machine's sound server")
	}
	if a := recordArgs(""); slices.Contains(a, "--target") || a[len(a)-1] != "-" {
		t.Error("default microphone, to stdout:", a)
	}
	if !strings.Contains(strings.Join(recordArgs("x"), " "), "--target x -") {
		t.Error("VMGEN_MIC picks the source")
	}
}
