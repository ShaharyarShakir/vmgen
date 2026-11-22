package cli

// verLess orders strings like GNU sort -V.
func verLess(a, b string) bool { return verCompare(a, b) < 0 }

func verOrder(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return 0
	case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		return int(c)
	case c == '~':
		return -1
	}
	return int(c) + 256
}

func verCompare(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !vIsDigit(a[i])) || (j < len(b) && !vIsDigit(b[j])) {
			var ac, bc int
			if i < len(a) && !vIsDigit(a[i]) {
				ac = verOrder(a[i])
			}
			if j < len(b) && !vIsDigit(b[j]) {
				bc = verOrder(b[j])
			}
			if ac != bc {
				return ac - bc
			}
			if i < len(a) && !vIsDigit(a[i]) {
				i++
			}
			if j < len(b) && !vIsDigit(b[j]) {
				j++
			}
		}
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}
		first := 0
		for i < len(a) && vIsDigit(a[i]) && j < len(b) && vIsDigit(b[j]) {
			if first == 0 {
				first = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if i < len(a) && vIsDigit(a[i]) {
			return 1
		}
		if j < len(b) && vIsDigit(b[j]) {
			return -1
		}
		if first != 0 {
			return first
		}
	}
	return 0
}

func vIsDigit(c byte) bool { return c >= '0' && c <= '9' }
