// Package sh holds the one shell-quoting helper vmgen uses whenever it builds a command line for ssh or sh -c.
package sh

import (
	"os"
	"regexp"
	"strings"
)

// Quote returns s as a single POSIX shell word: foo'bar becomes 'foo'\”bar'. The empty string becomes ”.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// EnvUser returns $USER when it is a plain Linux user name and "" otherwise, so a hostile or odd
// value never reaches a script; callers already have a fallback for "".
func EnvUser() string {
	if u := os.Getenv("USER"); userRe.MatchString(u) {
		return u
	}
	return ""
}
