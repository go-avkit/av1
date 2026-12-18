package recon

import (
	"math/rand"
	"testing"

	"github.com/go-videodsp/kernels/mc"
)

func interTestPlane(r *rand.Rand, w, h, bd int) RefPlane {
	pix := make([]uint16, w*h)
	for i := range pix {
		switch r.Intn(8) {
		case 0:
			pix[i] = 0
		case 1:
			pix[i] = uint16(1<<bd - 1)
		default:
			pix[i] = uint16(r.Intn(1 << bd))
		}
	}
	return RefPlane{Pix: pix, Stride: w, LastX: w - 1, LastY: h - 1}
}

// lastInterSS is the source stride of the latest counted kernel call: the
// reference's own for a block read in place, w+7 for an edge block's copy.
var lastInterSS int

// countInter swaps the kernels' entry point for a counting one.
func countInter(t *testing.T) *int {
	n := new(int)
	old := kernelInter
	kernelInter = func(dst []int32, w, h int, src []uint16, ss int, fh, fv *[8]int16, r0, r1 uint, bd int, scratch []int16) {
		*n++
		lastInterSS = ss
		old(dst, w, h, src, ss, fh, fv, r0, r1, bd, scratch)
	}
	t.Cleanup(func() { kernelInter = old })
	return n
}

// BlockInter on the kernels equals the portable transcription for every
// interior unscaled block, every filter pair and sub-sample position, at all
// bit depths; the calls that reach the kernels are the interior unscaled ones.
func TestBlockInterKernelsEqualPortable(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	calls := countInter(t)
	sizes := []int{2, 4, 8, 16, 32, 64, 128}
	for _, bd := range []int{8, 10, 12} {
		round0, round1 := uint(3), uint(11)
		if bd == 12 {
			round0, round1 = 5, 9
		}
		ref := interTestPlane(r, 320, 300, bd)
		for _, w := range sizes {
			for _, h := range sizes {
				for it := 0; it < 6; it++ {
					fx, fy := r.Intn(5), r.Intn(5)
					x := (4+r.Intn(150))<<ScaleSubpelBits + r.Intn(1<<ScaleSubpelBits)
					y := (4+r.Intn(150))<<ScaleSubpelBits + r.Intn(1<<ScaleSubpelBits)
					want := make([]int32, w*h)
					got := make([]int32, w*h)
					buf := make([]int32, InterBufLen(w, h))
					blockInterPortable(want, buf, &ref, x, y, 1024, 1024, w, h, fx, fy, round0, round1)
					before := *calls
					BlockInter(got, buf, &ref, x, y, 1024, 1024, w, h, fx, fy, round0, round1, bd)
					if reached := *calls == before+1; reached != kernelWidthOK(w) {
						t.Fatalf("bd=%d %dx%d: reached the kernels = %v, want %v", bd, w, h, reached, kernelWidthOK(w))
					}
					for i := range want {
						if got[i] != want[i] {
							t.Fatalf("bd=%d %dx%d filt %d,%d pos %d,%d: pred[%d]=%d, portable %d", bd, w, h, fx, fy, x, y, i, got[i], want[i])
						}
					}
				}
			}
		}
	}
}

// Edge blocks (the footprint outside the reference, in every direction and
// corner, far out and straddling) take the clamped copy, reach the kernels for
// their widths with the scratch BlockInter documents, and equal the portable
// loops.
func TestBlockInterEdgeBlocks(t *testing.T) {
	r := rand.New(rand.NewSource(21))
	calls := countInter(t)
	for _, bd := range []int{8, 10, 12} {
		round0, round1 := uint(3), uint(11)
		if bd == 12 {
			round0, round1 = 5, 9
		}
		const pw, ph = 100, 90
		ref := interTestPlane(r, pw, ph, bd)
		// A padded plane: the stride is larger than the width read.
		padded := interTestPlane(r, pw+13, ph, bd)
		padded.LastX = pw - 1
		for _, rp := range []*RefPlane{&ref, &padded} {
			for _, w := range []int{2, 4, 8, 16, 32, 64, 128} {
				for _, h := range []int{2, 4, 8, 16, 64, 128} {
					for it := 0; it < 12; it++ {
						x := (r.Intn(pw+80)-40)<<ScaleSubpelBits + r.Intn(1<<ScaleSubpelBits)
						y := (r.Intn(ph+80)-40)<<ScaleSubpelBits + r.Intn(1<<ScaleSubpelBits)
						fx, fy := r.Intn(5), r.Intn(5)
						want := make([]int32, w*h)
						got := make([]int32, w*h)
						buf := make([]int32, InterBufLen(w, h))
						blockInterPortable(want, buf, rp, x, y, 1024, 1024, w, h, fx, fy, round0, round1)
						before := *calls
						BlockInter(got, buf, rp, x, y, 1024, 1024, w, h, fx, fy, round0, round1, bd)
						x0, y0 := (x>>ScaleSubpelBits)-3, (y>>ScaleSubpelBits)-3
						edge := !(x0 >= 0 && y0 >= 0 && x0+w+6 <= rp.LastX && y0+h+6 <= rp.LastY)
						if reached := *calls == before+1; reached != kernelWidthOK(w) {
							t.Fatalf("bd=%d %dx%d edge=%v at %d,%d: reached the kernels = %v, want %v", bd, w, h, edge, x, y, reached, kernelWidthOK(w))
						}
						if *calls == before+1 {
							if direct := lastInterSS == rp.Stride; direct == edge {
								t.Fatalf("bd=%d %dx%d at %d,%d: edge=%v but the kernel read in place = %v", bd, w, h, x, y, edge, direct)
							}
						}
						for i := range want {
							if got[i] != want[i] {
								t.Fatalf("bd=%d %dx%d pos %d,%d: pred[%d]=%d, portable %d", bd, w, h, x, y, i, got[i], want[i])
							}
						}
					}
				}
			}
		}
	}
}

// Scaled blocks and the disabled toggle never reach the kernels, and edge
// blocks do; every one answers like the portable loops.
func TestBlockInterRouting(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	calls := countInter(t)
	ref := interTestPlane(r, 96, 96, 10)
	for _, tc := range []struct {
		name         string
		x, y, sx, sy int
		off          bool
		reach        bool
	}{
		{"interior", 20 << 10, 20 << 10, 1024, 1024, false, true},
		{"left edge", 2 << 10, 20 << 10, 1024, 1024, false, true},
		{"top edge", 20 << 10, 2 << 10, 1024, 1024, false, true},
		{"right edge", 77 << 10, 20 << 10, 1024, 1024, false, true},
		{"bottom edge", 20 << 10, 77 << 10, 1024, 1024, false, true},
		{"far outside", -60 << 10, 200 << 10, 1024, 1024, false, true},
		{"just inside right", 76 << 10, 20 << 10, 1024, 1024, false, true},
		{"just inside bottom", 20 << 10, 76 << 10, 1024, 1024, false, true},
		{"scaled x", 20 << 10, 20 << 10, 1536, 1024, false, false},
		{"scaled y", 20 << 10, 20 << 10, 1024, 2048, false, false},
		{"toggle off", 20 << 10, 20 << 10, 1024, 1024, true, false},
	} {
		useInterKernels = !tc.off
		w, h := 16, 16
		want := make([]int32, w*h)
		got := make([]int32, w*h)
		buf := make([]int32, InterBufLen(w, h))
		blockInterPortable(want, buf, &ref, tc.x, tc.y, tc.sx, tc.sy, w, h, 0, 2, 3, 11)
		before := *calls
		BlockInter(got, buf, &ref, tc.x, tc.y, tc.sx, tc.sy, w, h, 0, 2, 3, 11, 10)
		useInterKernels = true
		if reached := *calls == before+1; reached != (tc.reach && kernelWidthOK(w)) {
			t.Fatalf("%s: reached the kernels = %v, want %v", tc.name, reached, tc.reach)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: pred[%d]=%d, portable %d", tc.name, i, got[i], want[i])
			}
		}
	}
}

// BlockInter never allocates, whichever path a width takes: the kernels' own
// scalar fallback allocates, so the widths without a SIMD routine must stay on
// the portable loops.
func TestBlockInterAllocFree(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	ref := interTestPlane(r, 320, 300, 10)
	for _, w := range []int{2, 4, 8, 16, 32} {
		pred := make([]int32, w*8)
		buf := make([]int32, InterBufLen(w, 8))
		for _, pos := range [][2]int{{40<<10 + 300, 40<<10 + 700}, {-2<<10 + 300, 295<<10 + 5}} {
			n := testing.AllocsPerRun(20, func() {
				BlockInter(pred, buf, &ref, pos[0], pos[1], 1024, 1024, w, 8, 0, 2, 3, 11, 10)
			})
			if n != 0 {
				t.Fatalf("w=%d at %v: %v allocations per call, want 0", w, pos, n)
			}
		}
	}
}

// The kernels' scratch is the caller's int32 buffer seen as int16: the buffer
// InterBufLen asks for is more than AV1InterScratchLen needs, for every size.
func TestInterBufHoldsKernelScratch(t *testing.T) {
	for _, w := range []int{1, 2, 4, 8, 16, 32, 64, 128} {
		for _, h := range []int{1, 2, 4, 8, 16, 32, 64, 128} {
			if 2*InterBufLen(w, h) < mc.AV1InterScratchLen(w, h) {
				t.Fatalf("%dx%d: buffer too short for the kernels", w, h)
			}
		}
	}
}
