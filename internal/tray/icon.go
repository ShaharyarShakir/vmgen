package tray

import "math"

// Icon colors: nothing running, something running, something paused.
var (
	colorIdle    = [3]uint8{0x7f, 0x86, 0x92}
	colorRunning = [3]uint8{0x2f, 0xb3, 0x6b}
	colorPaused  = [3]uint8{0xe0, 0x8a, 0x1e}
)

// pixmap draws the icon at size x size as ARGB32, the byte order the tray protocol wants: a rounded square
// with a white "V". It is drawn here so the tray needs no icon theme.
func pixmap(size int, c [3]uint8) []byte {
	out := make([]byte, 0, size*size*4)
	s := float64(size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px, py := (float64(x)+0.5)/s, (float64(y)+0.5)/s
			// rounded square: signed distance to a box of half-size 0.42 with corner radius 0.2
			qx, qy := math.Abs(px-0.5)-(0.42-0.2), math.Abs(py-0.5)-(0.42-0.2)
			d := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - 0.2
			bg := clamp(0.5 - d*s)
			v := math.Min(segDist(px, py, 0.27, 0.3, 0.5, 0.7), segDist(px, py, 0.5, 0.7, 0.73, 0.3))
			fg := clamp(0.5 - (v-0.055)*s)
			mix := func(b, f uint8) uint8 { return uint8(float64(b)*(1-fg) + float64(f)*fg + 0.5) }
			out = append(out, uint8(bg*255+0.5), mix(c[0], 255), mix(c[1], 255), mix(c[2], 255))
		}
	}
	return out
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// segDist is the distance from (px,py) to the segment (ax,ay)-(bx,by).
func segDist(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := clamp(((px-ax)*dx + (py-ay)*dy) / (dx*dx + dy*dy))
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}
