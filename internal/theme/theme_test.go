package theme

import "testing"

func TestPalettes(t *testing.T) {
	if For("light") == For("") || For("dark") != For("") {
		t.Fatal("light must differ from dark; unknown names are dark")
	}
	if SGR(110) != "38;5;110" || C(7) != "7" {
		t.Fatal(SGR(110))
	}
	p := For("")
	for _, n := range []int{p.Accent, p.Muted, p.Good, p.Warn, p.Bad, p.OnAccent} {
		if n < 0 || n > 255 {
			t.Fatalf("%d is not a 256-colour number", n)
		}
	}
}
