package registry

import (
	"fmt"
	"strings"
)

func safeRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("_-./+,:=@%", r)
}

// Quote returns s quoted the way bash's printf %q does, so the .meta files stay sourceable by the bash version.
func Quote(s string) string {
	if s == "" {
		return "''"
	}
	ctrl := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			ctrl = true
		}
	}
	if ctrl {
		var b strings.Builder
		b.WriteString("$'")
		for _, r := range s {
			switch {
			case r == '\n':
				b.WriteString(`\n`)
			case r == '\t':
				b.WriteString(`\t`)
			case r == '\r':
				b.WriteString(`\r`)
			case r == '\'':
				b.WriteString(`\'`)
			case r == '\\':
				b.WriteString(`\\`)
			case r < 0x20 || r == 0x7f:
				fmt.Fprintf(&b, `\%03o`, r)
			default:
				b.WriteRune(r)
			}
		}
		b.WriteString("'")
		return b.String()
	}
	var b strings.Builder
	for i, r := range []rune(s) {
		if safeRune(r) && !(i == 0 && r == '~') {
			b.WriteRune(r)
		} else {
			b.WriteRune('\\')
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Unquote parses one shell word as printf %q writes it: backslash escapes, '...' and $'...' (and "..." for hand edits).
func Unquote(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs):
			i++
			b.WriteRune(rs[i])
		case c == '\'':
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				b.WriteRune(rs[i])
			}
		case c == '"':
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] == '\\' && i+1 < len(rs) && strings.ContainsRune(`"\$`+"`", rs[i+1]) {
					i++
				}
				b.WriteRune(rs[i])
			}
		case c == '$' && i+1 < len(rs) && rs[i+1] == '\'':
			i += 2
			for ; i < len(rs) && rs[i] != '\''; i++ {
				if rs[i] != '\\' || i+1 >= len(rs) {
					b.WriteRune(rs[i])
					continue
				}
				i++
				switch rs[i] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				case 'r':
					b.WriteByte('\r')
				case 'e', 'E':
					b.WriteByte(0x1b)
				case 'a':
					b.WriteByte(7)
				case '0', '1', '2', '3', '4', '5', '6', '7':
					n, j := 0, 0
					for ; j < 3 && i+j < len(rs) && rs[i+j] >= '0' && rs[i+j] <= '7'; j++ {
						n = n*8 + int(rs[i+j]-'0')
					}
					b.WriteByte(byte(n))
					i += j - 1
				case 'x':
					n, j := 0, 0
					for ; j < 2 && i+1+j < len(rs) && strings.ContainsRune("0123456789abcdefABCDEF", rs[i+1+j]); j++ {
						var d int
						fmt.Sscanf(string(rs[i+1+j]), "%x", &d)
						n = n*16 + d
					}
					b.WriteByte(byte(n))
					i += j
				default:
					b.WriteRune(rs[i])
				}
			}
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
