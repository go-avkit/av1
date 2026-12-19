package recon

import (
	"math/rand"
	"testing"
)

// PredictIntra equals the oracle when the frame edge (MaxX, MaxY) cuts the
// block, at 8, 10 and 12 bits, on 16-bit and on 8-bit planes: the cases
// TestPredictIntraAgainstOracle does not draw.
func TestPredictIntraFrameEdgeAgainstOracle(t *testing.T) {
	if testing.Short() {
		t.Skip("20000 random blocks, about 15 s: skipped with -short")
	}
	rng := rand.New(rand.NewSource(77))
	const W, H = 320, 320
	for it := 0; it < 20000; it++ {
		bd := []int{8, 10, 12}[rng.Intn(3)]
		pl := make([]uint16, W*H)
		smooth := rng.Intn(3) == 0
		for i := range pl {
			if smooth {
				pl[i] = uint16((i%W + i/W) * 3 % (1 << bd))
			} else {
				pl[i] = uint16(rng.Intn(1 << bd))
			}
		}
		l2w, l2h := 2+rng.Intn(5), 2+rng.Intn(5)
		if l2w-l2h > 2 || l2h-l2w > 2 {
			l2h = l2w
		}
		w, h := 1<<l2w, 1<<l2h
		p := IntraParams{
			X: 1 + rng.Intn(W-2*w-1), Y: 1 + rng.Intn(H-2*h-1), Log2W: l2w, Log2H: l2h,
			Mode: rng.Intn(13), BitDepth: bd, EnableEdgeFilter: rng.Intn(4) != 0,
			FilterType: rng.Intn(2), HaveLeft: rng.Intn(4) != 0, HaveAbove: rng.Intn(4) != 0,
			HaveAboveRight: rng.Intn(2) == 0, HaveBelowLeft: rng.Intn(2) == 0,
			AngleDelta: rng.Intn(7) - 3, FilterIntraMode: rng.Intn(5),
		}
		p.MaxX, p.MaxY = p.X+rng.Intn(2*w), p.Y+rng.Intn(2*h)
		p.UseFilterIntra = p.Mode == DC_PRED && rng.Intn(2) == 0
		frame := func(r, c int) int { return int(pl[r*W+c]) }
		want := runOracle(frame, p)
		var pl8 []uint8
		if bd == 8 {
			pl8 = make([]uint8, len(pl))
			for i, v := range pl {
				pl8[i] = uint8(v)
			}
			PredictIntra(pl8, W, p)
		}
		PredictIntra(pl, W, p)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				if got := int(pl[(p.Y+i)*W+p.X+j]); got != want[[2]int{i, j}] {
					t.Fatalf("iter %d %+v: pred[%d][%d] = %d, oracle %d", it, p, i, j, got, want[[2]int{i, j}])
				}
				if pl8 != nil {
					if got := int(pl8[(p.Y+i)*W+p.X+j]); got != want[[2]int{i, j}] {
						t.Fatalf("u8 iter %d %+v: pred[%d][%d] = %d, oracle %d", it, p, i, j, got, want[[2]int{i, j}])
					}
				}
			}
		}
	}
}
