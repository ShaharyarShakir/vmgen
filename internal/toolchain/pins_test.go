package toolchain

import (
	"os"
	"strings"
	"testing"
)

func TestWritePinsKeepsOthersAndUpdates(t *testing.T) {
	base := t.TempDir()
	if err := WritePins(base, "sp-a", []string{"uv", "node@22"}); err != nil {
		t.Fatal(err)
	}
	if err := WritePins(base, "sp-a", []string{"uv@0.12"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(PinPath(base, "sp-a"))
	got := ParsePins(string(b))
	if got["uv"] != "0.12" || got["node"] != "22" || len(got) != 2 {
		t.Fatalf("pins = %v\n%s", got, b)
	}
	if !strings.HasPrefix(string(b), "[tools]\n") {
		t.Fatalf("bad header: %s", b)
	}
}

func TestPinsAreSeparatePerMachine(t *testing.T) {
	base := t.TempDir()
	_ = WritePins(base, "sp-a", []string{"uv@0.12"})
	_ = WritePins(base, "sp-b", []string{"uv@0.13"})
	a, _ := os.ReadFile(PinPath(base, "sp-a"))
	if ParsePins(string(a))["uv"] != "0.12" {
		t.Fatalf("sp-a changed: %s", a)
	}
}
