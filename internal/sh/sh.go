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

var (
	pkgWordRe = regexp.MustCompile(`^[A-Za-z0-9+._][A-Za-z0-9+._-]*$`)
	pkgListRe = regexp.MustCompile(`^[A-Za-z0-9+._ -]+$`)
	extWordRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*\.[A-Za-z0-9._-]+$`)
)

// PkgWord reports whether s is one package name. It cannot start with "-", so a name can never be taken
// for an option by apt, dnf or pacman.
func PkgWord(s string) bool { return pkgWordRe.MatchString(s) }

// PkgList reports whether s is a space-separated list of package names (letters, digits and + . _ - only).
func PkgList(s string) bool {
	if !pkgListRe.MatchString(s) {
		return false
	}
	for _, w := range strings.Fields(s) {
		if !PkgWord(w) {
			return false
		}
	}
	return len(strings.Fields(s)) > 0
}

// ExtID reports whether s is an editor extension id like ms-python.python (not starting with "-").
func ExtID(s string) bool { return extWordRe.MatchString(s) }

// QuoteAll quotes each word and joins them with spaces.
func QuoteAll(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = Quote(w)
	}
	return strings.Join(q, " ")
}
