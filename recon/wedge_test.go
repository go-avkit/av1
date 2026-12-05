package recon

import "testing"

// wedgeOrPanic calls WedgeMask and turns a panic into a returned flag, so that
// a missing guard fails an assertion.
func wedgeOrPanic(bw, bh, sign, index int) (m []uint8, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return WedgeMask(bw, bh, sign, index), false
}

func TestWedgeMaskRefusals(t *testing.T) {
	for _, c := range [][4]int{
		{8, 8, -1, 0}, {8, 8, 2, 0}, {8, 8, 0, -1}, {8, 8, 0, wedgeTypes},
		{4, 4, 0, 0}, {64, 64, 0, 0}, {8, 4, 1, 3},
	} {
		if m, p := wedgeOrPanic(c[0], c[1], c[2], c[3]); m != nil || p {
			t.Errorf("%v: mask %v, panicked %v", c, m != nil, p)
		}
	}
}

func TestWedgeMaskValues(t *testing.T) {
	for _, sz := range [][2]int{{8, 8}, {8, 16}, {16, 8}, {16, 16}, {16, 32}, {32, 16}, {8, 32}, {32, 8}} {
		bw, bh := sz[0], sz[1]
		for idx := 0; idx < wedgeTypes; idx++ {
			a, p0 := wedgeOrPanic(bw, bh, 0, idx)
			b, p1 := wedgeOrPanic(bw, bh, 1, idx)
			if p0 || p1 || len(a) != bw*bh || len(b) != bw*bh {
				t.Fatalf("%dx%d wedge %d: %d %d %v %v", bw, bh, idx, len(a), len(b), p0, p1)
			}
			zeroOrFull := false
			for i := range a {
				if a[i] > 64 || int(a[i])+int(b[i]) != 64 {
					t.Fatalf("%dx%d wedge %d sample %d: %d + %d", bw, bh, idx, i, a[i], b[i])
				}
				if a[i] == 0 || a[i] == 64 {
					zeroOrFull = true
				}
			}
			if !zeroOrFull {
				t.Errorf("%dx%d wedge %d has no pure side", bw, bh, idx)
			}
		}
	}
}
