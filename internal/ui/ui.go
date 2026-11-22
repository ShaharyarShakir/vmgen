// Package ui prints vmgen's messages: the same symbols and streams as the bash version.
package ui

import (
	"fmt"
	"os"

	"vmgen/internal/theme"
)

// Fatal is an error that ends the command with a message and an exit code.
type Fatal struct {
	Msg  string
	Code int
}

func (f *Fatal) Error() string { return f.Msg }

// Die builds a fatal error (the caller returns it; main prints "error: ..." and exits 1).
func Die(format string, a ...any) error { return &Fatal{Msg: fmt.Sprintf(format, a...), Code: 1} }

var colour = isTTY(os.Stdout) && os.Getenv("VMGEN_PLAIN") == "" && os.Getenv("NO_COLOR") == ""

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// IsTerminal reports whether stdin and stdout are both a terminal.
func IsTerminal() bool { return isTTY(os.Stdin) && isTTY(os.Stdout) }

func paint(code, s string) string {
	if !colour {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// OK prints a success line.
func OK(format string, a ...any) {
	fmt.Println(paint(theme.SGR(theme.Current.Good), "✓ "+fmt.Sprintf(format, a...)))
}

// Info prints a quiet progress line.
func Info(format string, a ...any) {
	fmt.Println(paint(theme.SGR(theme.Current.Muted), "· "+fmt.Sprintf(format, a...)))
}

// Warn prints a warning on stderr.
func Warn(format string, a ...any) {
	fmt.Fprintln(os.Stderr, paint(theme.SGR(theme.Current.Warn), "! "+fmt.Sprintf(format, a...)))
}

// Table prints rows aligned in columns separated by two spaces (like `column -t`); the last column is not padded.
func Table(rows [][]string) {
	if len(rows) == 0 {
		return
	}
	w := make([]int, len(rows[0]))
	for _, r := range rows {
		for i, c := range r {
			if n := len([]rune(c)); i < len(w) && n > w[i] {
				w[i] = n
			}
		}
	}
	for _, r := range rows {
		line := ""
		for i, c := range r {
			if i == len(r)-1 {
				line += c
				continue
			}
			line += c + spaces(w[i]-len([]rune(c))+2)
		}
		fmt.Println(line)
	}
}

func spaces(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}
