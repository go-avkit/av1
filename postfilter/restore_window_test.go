package postfilter

import (
	"math/rand"
	"testing"
)

// TestWindowMatchesSource checks that the row-wise window fill gives exactly
// source(x+c-3, y+r-3), for blocks at every edge of planes as narrow as 1.
func TestWindowMatchesSource(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for _, pw := range []int{1, 2, 5, 17, 70} {
		for _, ph := range []int{1, 3, 40, 90} {
			mk := func() *Plane {
				p := &Plane{Pix: make([]uint16, (pw+3)*ph), Stride: pw + 3, W: pw, H: ph}
				for i := range p.Pix {
					p.Pix[i] = uint16(rng.Intn(4096))
				}
				return p
			}
			b := &lrBlock{cur: mk(), cdef: mk(), planeEndX: pw - 1, planeEndY: ph - 1, bitDepth: 12}
			for trial := 0; trial < 40; trial++ {
				x := rng.Intn(pw)
				w := 1 + rng.Intn(pw-x)
				y := rng.Intn(ph)
				h := 1 + rng.Intn(min(64, ph-y))
				b.stripeStart = rng.Intn(ph+8) - 8
				// A stripe always ends at a row of the plane or below it.
				b.stripeEnd = max(0, b.stripeStart+rng.Intn(64))
				win := make([]uint16, (w+6)*(h+6))
				b.window(win, x, y, w, h)
				for r := 0; r < h+6; r++ {
					for c := 0; c < w+6; c++ {
						if got, want := int(win[r*(w+6)+c]), b.source(x+c-3, y+r-3); got != want {
							t.Fatalf("plane %dx%d block (%d,%d) %dx%d stripe %d..%d: win[%d][%d] = %d, source %d",
								pw, ph, x, y, w, h, b.stripeStart, b.stripeEnd, r, c, got, want)
						}
					}
				}
			}
		}
	}
}
