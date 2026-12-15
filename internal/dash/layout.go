package dash

// Drawing: colours and boxes of an exact size.

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	accent = lipgloss.AdaptiveColor{Light: "#5b3fd9", Dark: "#a48cff"}
	muted  = lipgloss.AdaptiveColor{Light: "#6b6b75", Dark: "#7c7c8a"}
	good   = lipgloss.AdaptiveColor{Light: "#1a7f37", Dark: "#5fd787"}
	warn   = lipgloss.AdaptiveColor{Light: "#b35900", Dark: "#ffb454"}
	bad    = lipgloss.AdaptiveColor{Light: "#c0262d", Dark: "#ff6b6b"}

	cAccent = lipgloss.NewStyle().Foreground(accent)
	cMuted  = lipgloss.NewStyle().Foreground(muted)
	cGood   = lipgloss.NewStyle().Foreground(good)
	cWarn   = lipgloss.NewStyle().Foreground(warn)
	cBad    = lipgloss.NewStyle().Foreground(bad)
	cTitle  = lipgloss.NewStyle().Foreground(accent).Bold(true)
	cSel    = lipgloss.NewStyle().Background(accent).Foreground(lipgloss.AdaptiveColor{Light: "#ffffff", Dark: "#14121c"}).Bold(true)
)

func homeDir() string { h, _ := os.UserHomeDir(); return h }

// tilde writes a folder under the home folder as ~/...
func tilde(p string) string {
	if h := homeDir(); h != "" && strings.HasPrefix(p, h+"/") {
		return "~" + p[len(h):]
	}
	return p
}

// fit makes s exactly w cells wide.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// box draws a rounded panel of exactly w by h cells.
func box(title string, w, h int, lines []string) []string {
	if w < 4 || h < 2 {
		return make([]string, max(h, 0))
	}
	t := ansi.Truncate(title, w-6, "…")
	out := []string{cMuted.Render("╭─ ") + cTitle.Render(t) + cMuted.Render(" "+strings.Repeat("─", max(0, w-5-ansi.StringWidth(t)))+"╮")}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, cMuted.Render("│")+" "+fit(l, w-4)+" "+cMuted.Render("│"))
	}
	return append(out, cMuted.Render("╰"+strings.Repeat("─", w-2)+"╯"))
}

// graph draws the history as vertical bars, w wide and h tall, newest on the right.
func graph(hist []float64, w, h int, style lipgloss.Style) []string {
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	if len(hist) > w {
		hist = hist[len(hist)-w:]
	}
	out := make([]string, h)
	for row := 0; row < h; row++ {
		var b strings.Builder
		b.WriteString(strings.Repeat(" ", max(0, w-len(hist))))
		for _, v := range hist {
			level := int(v*float64(h*8)+0.5) - (h-1-row)*8
			if row == h-1 {
				level = max(level, 1)
			}
			b.WriteRune(blocks[max(0, min(level, 8))])
		}
		out[row] = style.Render(b.String())
	}
	return out
}

func meter(frac float64, w int) string {
	n := int(max(0, min(frac, 1))*float64(w) + 0.5)
	style := cGood
	if frac > 0.9 {
		style = cBad
	} else if frac > 0.75 {
		style = cWarn
	}
	return style.Render(strings.Repeat("━", n)) + cMuted.Render(strings.Repeat("─", w-n))
}

func last(h []float64) float64 {
	if len(h) == 0 {
		return 0
	}
	return h[len(h)-1]
}

func gib(mib uint64) string { return fmt.Sprintf("%.1fG", float64(mib)/1024) }

// window returns the first visible index of a list of n so that cur stays on screen.
func window(cur, scroll, n, visible int) int {
	if cur < scroll {
		scroll = cur
	}
	if cur >= scroll+visible {
		scroll = cur - visible + 1
	}
	return max(0, min(scroll, n-visible))
}
