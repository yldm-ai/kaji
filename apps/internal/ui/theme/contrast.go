package theme

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// readable is the least contrast WCAG AA asks of text as small as the app's, and quiet what faint text keeps.
const (
	readable = 4.5
	quiet    = 3.5
)

// Contrast is the WCAG contrast ratio of two opaque colors.
func Contrast(a, b core.Color) float64 {
	luminance := func(c core.Color) float64 {
		channel := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*channel(uint8(c>>24)) + 0.7152*channel(uint8(c>>16)) + 0.0722*channel(uint8(c>>8))
	}
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// Over is what c looks like on the opaque color under it.
func Over(c, under core.Color) core.Color { return mix(under, c, float64(c&0xff)/255) }

// mix is the opaque color share of the way from a to b.
func mix(a, b core.Color, share float64) core.Color {
	channel := func(shift int) uint32 {
		return uint32(math.Round(float64(uint8(b>>shift))*share + float64(uint8(a>>shift))*(1-share)))
	}
	return core.RGB(channel(24)<<16 | channel(16)<<8 | channel(8))
}

// legible is c, moved toward to in small steps until it has the contrast least on each of on.
func legible(c, to core.Color, least float64, on ...core.Color) core.Color {
	const steps = 20
	moved := c
	for i := range steps + 1 {
		moved = mix(c, to, float64(i)/steps)
		enough := true
		for _, under := range on {
			enough = enough && Contrast(moved, under) >= least
		}
		if enough {
			break
		}
	}
	return moved
}
