package recon

import (
	"math/rand"
	"testing"
)

// bilinear is Subpel_Filters[ 3 ] of the specification (7.11.3.4).
var bilinear = func() (f [16][8]int) {
	for k := range f {
		f[k][3], f[k][4] = 128-8*k, 8*k
	}
	return
}()

// blockCopyOracle is a literal transcription of 7.11.3.3 and 7.11.3.4 for a
// non-compound block predicted from its own frame: scaling with xScale =
// yScale = 1 << 14, then the two 8-tap passes with the clamped reference.
func blockCopyOracle(ref func(y, x int) int, x, y, w, h, mvRow, mvCol, subX, subY, lastX, lastY, bitDepth int) [][]int {
	const refScaleShift, subpelBits, scaleSubpelBits = 14, 4, 10
	xScale, yScale := 1<<refScaleShift, 1<<refScaleShift
	halfSample := 1 << (subpelBits - 1)
	origX := (x << subpelBits) + ((2 * mvCol) >> subX) + halfSample
	origY := (y << subpelBits) + ((2 * mvRow) >> subY) + halfSample
	baseX := origX*xScale - halfSample<<refScaleShift
	baseY := origY*yScale - halfSample<<refScaleShift
	off := (1 << (scaleSubpelBits - subpelBits)) / 2
	r2s := func(v int, n uint) int {
		if v < 0 {
			return -((-v + 1<<(n-1)) >> n)
		}
		return (v + 1<<(n-1)) >> n
	}
	startX := r2s(baseX, refScaleShift+subpelBits-scaleSubpelBits) + off
	startY := r2s(baseY, refScaleShift+subpelBits-scaleSubpelBits) + off
	stepX, stepY := r2s(xScale, refScaleShift-scaleSubpelBits), r2s(yScale, refScaleShift-scaleSubpelBits)
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	round2 := func(v int, n uint) int { return (v + 1<<n>>1) >> n }
	ih := (((h-1)*stepY + 1<<scaleSubpelBits - 1) >> scaleSubpelBits) + 8
	inter := make([][]int, ih)
	for r := range inter {
		inter[r] = make([]int, w)
		for c := 0; c < w; c++ {
			s, p := 0, startX+stepX*c
			for t := 0; t < 8; t++ {
				s += bilinear[(p>>6)&15][t] * ref(clip3(0, lastY, (startY>>10)+r-3), clip3(0, lastX, (p>>10)+t-3))
			}
			inter[r][c] = round2(s, 3)
		}
	}
	pred := make([][]int, h)
	for r := range pred {
		pred[r] = make([]int, w)
		for c := 0; c < w; c++ {
			s, p := 0, (startY&1023)+stepY*r
			for t := 0; t < 8; t++ {
				s += bilinear[(p>>6)&15][t] * inter[(p>>10)+t][c]
			}
			pred[r][c] = clip3(0, 1<<bitDepth-1, round2(s, 11))
		}
	}
	return pred
}

func TestPredictBlockCopyOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var tmp BlockCopyScratch
	for iter := 0; iter < 3000; iter++ {
		bitDepth := 8 + 2*rng.Intn(2)
		subX, subY := rng.Intn(2), rng.Intn(2)
		w, h := 4<<rng.Intn(4), 4<<rng.Intn(4)
		fw, fh := 16+rng.Intn(100), 16+rng.Intn(100)
		stride := fw + 64
		pix := make([]uint16, stride*(fh+64))
		for i := range pix {
			pix[i] = uint16(rng.Intn(1 << bitDepth))
		}
		x, y := rng.Intn(fw), rng.Intn(fh)
		// Whole luma samples, as intra block copy vectors are, plus a few
		// odd ones: in a subsampled plane they land on a half sample.
		mvRow, mvCol := 8*(rng.Intn(120)-60), 8*(rng.Intn(120)-60)
		lastX, lastY := fw-1, fh-1
		orig := append([]uint16(nil), pix...)
		ref := func(yy, xx int) int { return int(orig[yy*stride+xx]) }
		want := blockCopyOracle(ref, x, y, w, h, mvRow, mvCol, subX, subY, lastX, lastY, bitDepth)
		PredictBlockCopy(pix, stride, BlockCopyParams{
			X: x, Y: y, W: w, H: h, MvRow: mvRow, MvCol: mvCol, SubX: subX, SubY: subY,
			LastX: lastX, LastY: lastY, OutW: w, OutH: h, BitDepth: bitDepth,
		}, tmp[:])
		for r := 0; r < h; r++ {
			for c := 0; c < w; c++ {
				if got := int(pix[(y+r)*stride+x+c]); got != want[r][c] {
					t.Fatalf("iter %d (%dx%d at %d,%d mv %d,%d sub %d,%d): [%d][%d] = %d, want %d",
						iter, w, h, x, y, mvRow, mvCol, subX, subY, r, c, got, want[r][c])
				}
			}
		}
	}
}

func TestPredictBlockCopyOutputWindow(t *testing.T) {
	var tmp BlockCopyScratch
	const stride = 16
	pix := make([]uint16, stride*16)
	for i := range pix {
		pix[i] = uint16(i % 251)
	}
	snap := append([]uint16(nil), pix...)
	PredictBlockCopy(pix, stride, BlockCopyParams{
		X: 4, Y: 4, W: 8, H: 8, MvRow: -32, MvCol: -32, LastX: 15, LastY: 15, OutW: 5, OutH: 3, BitDepth: 8,
	}, tmp[:])
	for i := range pix {
		x, y := i%stride, i/stride
		inside := x >= 4 && x < 9 && y >= 4 && y < 7
		if inside {
			if want := snap[(y-4)*stride+x-4]; pix[i] != want {
				t.Errorf("(%d,%d) = %d, want %d", x, y, pix[i], want)
			}
		} else if pix[i] != snap[i] {
			t.Errorf("(%d,%d) outside the window changed", x, y)
		}
	}
}

func TestBlockCopyStart(t *testing.T) {
	// A whole-sample vector lands on a whole sample: startX is x*1024 plus the
	// +32 rounding offset of the specification, whose filter index is 0.
	for _, c := range []struct{ x, y, mvRow, mvCol, subX, subY, wantX, wantY int }{
		{8, 8, 0, 0, 0, 0, 8*1024 + 32, 8*1024 + 32},
		{8, 8, -64, 16, 0, 0, 8*1024 + 2*1024 + 32, 0*1024 + 32},
		{4, 4, 8, 8, 1, 1, 4*1024 + 512 + 32, 4*1024 + 512 + 32}, // half a chroma sample
	} {
		x, y := BlockCopyStart(c.x, c.y, c.mvRow, c.mvCol, c.subX, c.subY)
		if x != c.wantX || y != c.wantY {
			t.Errorf("%+v: got %d,%d", c, x, y)
		}
	}
	if round2Signed(-5, 1) != -3 || round2Signed(5, 1) != 3 || round2Signed(-4, 2) != -1 {
		t.Error("round2Signed")
	}
}
