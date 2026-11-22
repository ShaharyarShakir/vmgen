// Package theme is the one place that decides vmgen's terminal colours (ANSI 256-colour numbers, so they
// work in a plain Linux console as well as in a modern terminal). Calm, low-contrast dark palette
// (soft blue accent, green and amber for status); VMGEN_THEME=light picks darker shades for a light terminal.
package theme

import (
	"os"
	"strconv"
)

// Palette holds the colour numbers.
type Palette struct {
	Accent   int // headings, the selected line, the cursor
	Muted    int // hints, progress lines
	Good     int // success
	Warn     int // warnings
	Bad      int // errors
	OnAccent int // text drawn on an Accent background
}

var dark = Palette{Accent: 110, Muted: 244, Good: 108, Warn: 179, Bad: 167, OnAccent: 234}
var light = Palette{Accent: 25, Muted: 243, Good: 28, Warn: 130, Bad: 124, OnAccent: 255}

// Current is the palette in use.
var Current = For(os.Getenv("VMGEN_THEME"))

// For returns the palette for a theme name ("light", anything else is dark).
func For(name string) Palette {
	if name == "light" {
		return light
	}
	return dark
}

// C returns the colour number as a string, for lipgloss.Color.
func C(n int) string { return strconv.Itoa(n) }

// SGR returns the ANSI foreground escape parameters for a colour number.
func SGR(n int) string { return "38;5;" + strconv.Itoa(n) }
