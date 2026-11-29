package block

import "testing"

// TestPredictIntrabc checks the plane loop of compute_prediction for an intra
// block copy block: sizes, positions, the chroma plane of a 4:2:0 frame and
// the clipping to the padded plane.
func TestPredictIntrabc(t *testing.T) {
	const miCols, miRows = 16, 16
	f := &Frame{}
	for p := 0; p < 3; p++ {
		sx := 0
		if p > 0 {
			sx = 1
		}
		f.pstride[p] = (miCols*4)>>sx + planePad
		f.pheight[p] = (miRows*4)>>sx + planePad
		f.planes[p] = make([]uint16, f.pstride[p]*f.pheight[p])
		for i := range f.planes[p] {
			f.planes[p][i] = uint16(i*7+p) % 255
		}
	}
	snap := [3][]uint16{}
	for p := range snap {
		snap[p] = append([]uint16(nil), f.planes[p]...)
	}
	tl := &tile{f: f, numPlanes: 3, miCols: miCols, miRows: miRows, subX: 1, subY: 1, bitDepth: 8}
	b := &tl.b
	b.size, b.r, b.c, b.hasChroma, b.useIntrabc, b.isInter = BLOCK_16X16, 8, 8, true, true, true
	// 16 samples up and 16 to the left: a whole luma and chroma sample.
	b.mv[0] = Mv{-16 * 8, -16 * 8}
	tl.predictIntrabc()
	for p, w := range [3]int{16, 8, 8} {
		x0 := 8 * 4 >> min(p, 1)
		dx := 16 >> min(p, 1)
		for y := 0; y < w; y++ {
			for x := 0; x < w; x++ {
				got := f.planes[p][(x0+y)*f.pstride[p]+x0+x]
				want := snap[p][(x0+y-dx)*f.pstride[p]+x0+x-dx]
				if got != want {
					t.Fatalf("plane %d (%d,%d) = %d, want %d", p, x, y, got, want)
				}
			}
		}
	}
	// A block overhanging the bottom-right corner of the frame stays inside the padding.
	b.size, b.r, b.c = BLOCK_64X64, miRows-1, miCols-1
	b.mv[0] = Mv{}
	tl.predictIntrabc()
	// No frame: nothing to do.
	tl.f = nil
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("predictIntrabc without a frame panicked: %v", r)
			}
		}()
		tl.predictIntrabc()
	}()
}
