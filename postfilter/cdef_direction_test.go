package postfilter

import (
	"math/rand"
	"testing"
)

// TestCdefDirectionRoutedEqualsRef holds the kernels routing of the CDEF
// direction search equal to the specification algorithm, for every bit depth
// and for random, flat, extreme and striped blocks.
func TestCdefDirectionRoutedEqualsRef(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, depth := range []int{8, 10, 12} {
		maxV := 1<<uint(depth) - 1
		kinds := map[string]func(y, x int) int{
			"random":  func(y, x int) int { return rng.Intn(maxV + 1) },
			"flat":    func(y, x int) int { return maxV / 3 },
			"extreme": func(y, x int) int { return maxV * ((x*5 + y*3) & 1) },
			"stripes": func(y, x int) int { return (maxV / 4) * (1 + (x>>1)&1) },
			"diag":    func(y, x int) int { return (maxV / 2) * ((x + y) >> 1 & 1) },
		}
		for name, fill := range kinds {
			for rep := 0; rep < 40; rep++ {
				_, f, in, src, _ := cdefSetup(6, 6, fill)
				f.BitDepth = depth
				for r := 0; r+2 <= 6; r += 2 {
					for c := 0; c+2 <= 6; c += 2 {
						wd, wv := cdefDirectionRef(f, in, &src[0], r, c)
						gd, gv := cdefDirection(f, in, &src[0], r, c)
						if gd != wd || gv != wv {
							t.Fatalf("%s depth %d at (%d,%d): got (%d,%d), want (%d,%d)", name, depth, r, c, gd, gv, wd, wv)
						}
					}
				}
			}
		}
	}
}
