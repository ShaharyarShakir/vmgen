package tray

import "math"

type rgb [3]uint8

// iconColors are the two parts of the icon: the big shape (this computer) and the small square (a machine).
type iconColors struct{ body, machine rgb }

// Icon colors: nothing running, something running, something paused.
var (
	colorIdle    = iconColors{rgb{0x6a, 0x6e, 0x96}, rgb{0xa9, 0xad, 0xd0}}
	colorRunning = iconColors{rgb{0x4b, 0x51, 0xd6}, rgb{0xff, 0xc0, 0x2e}}
	colorPaused  = iconColors{rgb{0x4b, 0x51, 0xd6}, rgb{0xff, 0x6f, 0x4d}}
)

// pixmap draws the icon at size x size as ARGB32, the byte order the tray protocol wants: the shapes of
// docs/icon.svg. It is drawn here so the tray needs no icon theme.
func pixmap(size int, c iconColors) []byte {
	const n = 8 // n x n samples in each pixel make the edges smooth
	out := make([]byte, 0, size*size*4)
	step := 100 / float64(size*n)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			body, machine := 0, 0
			for i := 0; i < n*n; i++ {
				px, py := (float64(x*n+i%n)+0.5)*step, (float64(y*n+i/n)+0.5)*step
				if inMachine(px, py) {
					machine++
				} else if inBody(px, py) {
					body++
				}
			}
			all := body + machine
			out = append(out, uint8(all*255/(n*n)))
			for k := range c.body {
				v := 0
				if all > 0 {
					v = (int(c.body[k])*body + int(c.machine[k])*machine) / all
				}
				out = append(out, uint8(v))
			}
		}
	}
	return out
}

// inMachine and inBody say whether a point is in a part of the icon, in the 100 x 100 units of docs/icon.svg.
func inMachine(x, y float64) bool { return inRounded(x, y, 52, 96, 13) }

func inBody(x, y float64) bool {
	if !inRounded(x, y, 4, 96, 22) {
		return false
	}
	if x > 41 && y > 41 { // the space cut out for the machine, with a round inner corner
		return x < 65 && y < 65 && math.Hypot(x-65, y-65) > 24
	}
	// the two ends beside that space are round too
	return !(x > 85 && y > 30 && math.Hypot(x-85, y-30) > 11) && !(y > 85 && x > 30 && math.Hypot(x-30, y-85) > 11)
}

// inRounded is a square from lo to hi on both axes, with corners of radius r.
func inRounded(x, y, lo, hi, r float64) bool {
	mid, half := (lo+hi)/2, (hi-lo)/2
	qx, qy := math.Abs(x-mid)-(half-r), math.Abs(y-mid)-(half-r)
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0))+math.Min(math.Max(qx, qy), 0) <= r
}
