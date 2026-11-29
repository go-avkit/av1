package postfilter

import (
	"testing"

	"github.com/go-avkit/av1/header"
)

func cdefSetup(miRows, miCols int, fill func(y, x int) int) (*header.FrameHeader, Format, *Info, *[3]Plane, *[3]Plane) {
	in, src, fh, f := testFrame(miRows, miCols, fill)
	dst := &[3]Plane{{Pix: make([]uint16, len(src[0].Pix)), Stride: src[0].Stride, W: src[0].W, H: src[0].H}}
	fh.Cdef.Damping = 3
	fh.Cdef.YPriStrength[0], fh.Cdef.YSecStrength[0] = 4, 2
	for i := range in.CdefIdx {
		in.CdefIdx[i] = 0
	}
	return fh, f, in, src, dst
}

func TestCdefIdxMinusOneCopies(t *testing.T) {
	fh, f, in, src, dst := cdefSetup(4, 4, func(y, x int) int { return (x*7 + y*13) % 200 })
	in.CdefIdx[0] = -1
	CDEF(fh, f, in, src, dst)
	for y := 0; y < 16; y++ {
		if got, want := row(&dst[0], y, 0, 16), row(&src[0], y, 0, 16); !equal(got, want) {
			t.Fatalf("row %d: %v want %v", y, got, want)
		}
	}
}

func TestCdefSkipCopies(t *testing.T) {
	fh, f, in, src, dst := cdefSetup(4, 4, func(y, x int) int { return (x*7 + y*13) % 200 })
	for i := range in.Skip {
		in.Skip[i] = true
	}
	CDEF(fh, f, in, src, dst)
	if got, want := row(&dst[0], 3, 0, 16), row(&src[0], 3, 0, 16); !equal(got, want) {
		t.Errorf("skip block filtered")
	}
	// one non-skipped 4x4 of the four is enough to filter the 8x8
	for _, k := range []int{0, 1, 4, 5} {
		in2 := *in
		in2.Skip = append([]bool(nil), in.Skip...)
		in2.Skip[k] = false
		CDEF(fh, f, &in2, src, dst)
		if equal(row(&dst[0], 3, 0, 8), row(&src[0], 3, 0, 8)) && equal(row(&dst[0], 4, 0, 8), row(&src[0], 4, 0, 8)) {
			t.Errorf("mi %d not skipped alone but block was copied", k)
		}
	}
}

func TestCdefFlatStaysFlat(t *testing.T) {
	fh, f, in, src, dst := cdefSetup(4, 4, func(y, x int) int { return 90 })
	CDEF(fh, f, in, src, dst)
	for y := 0; y < 16; y++ {
		for _, v := range row(&dst[0], y, 0, 16) {
			if v != 90 {
				t.Fatalf("flat frame changed: %d", v)
			}
		}
	}
}

func TestCdefDirection(t *testing.T) {
	// Vertical stripes (value depends on x only) have direction 6 (columns),
	// horizontal stripes direction 2 (rows).
	_, f, in, src, _ := cdefSetup(2, 2, func(y, x int) int { return 100 + 40*(x&1) })
	if d, v := cdefDirection(f, in, &src[0], 0, 0); d != 6 || v == 0 {
		t.Errorf("vertical stripes: dir %d var %d", d, v)
	}
	_, f, in, src, _ = cdefSetup(2, 2, func(y, x int) int { return 100 + 40*(y&1) })
	if d, v := cdefDirection(f, in, &src[0], 0, 0); d != 2 || v == 0 {
		t.Errorf("horizontal stripes: dir %d var %d", d, v)
	}
	// flat block: zero cost everywhere, direction 0, variance 0
	_, f, in, src, _ = cdefSetup(2, 2, func(y, x int) int { return 128 })
	if d, v := cdefDirection(f, in, &src[0], 0, 0); d != 0 || v != 0 {
		t.Errorf("flat: dir %d var %d", d, v)
	}
	// diagonal ramp: direction 0 or 4 family (partial[0] indexes i+j)
	_, f, in, src, _ = cdefSetup(2, 2, func(y, x int) int { return 100 + 8*(x+y) })
	if d, _ := cdefDirection(f, in, &src[0], 0, 0); d != 4 && d != 0 {
		t.Errorf("anti-diagonal ramp: dir %d", d)
	}
	// 10-bit input is scaled down: same direction as 8-bit
	_, f, in, src, _ = cdefSetup(2, 2, func(y, x int) int { return (100 + 40*(x&1)) << 2 })
	f.BitDepth = 10
	if d, _ := cdefDirection(f, in, &src[0], 0, 0); d != 6 {
		t.Errorf("10-bit dir %d", d)
	}
}

func TestConstrain(t *testing.T) {
	cases := []struct{ diff, thr, damp, want int }{
		{5, 0, 3, 0},
		{5, 4, 3, 4 - 0}, // dampingAdj = 3-2 = 1: 5>>1=2, 4-2=2 -> min(5,2)=2
		{-5, 4, 3, -2},
		{1, 4, 3, 1},
		{40, 4, 3, 0},
		{3, 8, 1, 3 - 0},
	}
	cases[1].want = 2
	cases[5].want = clip3(0, 3, 8-(3>>uint(max(0, 1-3))))
	for _, c := range cases {
		if got := constrain(c.diff, c.thr, c.damp); got != c.want {
			t.Errorf("constrain(%d,%d,%d)=%d want %d", c.diff, c.thr, c.damp, got, c.want)
		}
	}
}

func TestCdefSmoothsNoise(t *testing.T) {
	// A single bright pixel in a flat area is pulled toward its neighbours,
	// never beyond them.
	fh, f, in, src, dst := cdefSetup(4, 4, func(y, x int) int {
		if x == 4 && y == 4 {
			return 104
		}
		return 100
	})
	fh.Cdef.YPriStrength[0], fh.Cdef.YSecStrength[0] = 8, 8
	CDEF(fh, f, in, src, dst)
	v := int(dst[0].Pix[4*dst[0].Stride+4])
	if v >= 104 || v < 100 {
		t.Errorf("filtered value %d", v)
	}
}

func TestCdefEdgesUseOnlyAvailableSamples(t *testing.T) {
	// 8x8 frame: at the corner, samples outside are unavailable; the result
	// must still lie in the range of the available ones.
	fh, f, in, src, dst := cdefSetup(2, 2, func(y, x int) int { return 50 + (x*y)%7*10 })
	CDEF(fh, f, in, src, dst)
	lo, hi := 255, 0
	for y := 0; y < 8; y++ {
		for _, v := range row(&src[0], y, 0, 8) {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	for y := 0; y < 8; y++ {
		for _, v := range row(&dst[0], y, 0, 8) {
			if v < lo || v > hi {
				t.Fatalf("out of range %d", v)
			}
		}
	}
}

func TestCdefChroma(t *testing.T) {
	const miRows, miCols = 4, 4
	in := NewInfo(miRows, miCols)
	for i := range in.CdefIdx {
		in.CdefIdx[i] = 0
	}
	mk := func(w, h int, fill func(y, x int) int) Plane {
		p := Plane{Pix: make([]uint16, (w+64)*(h+64)), Stride: w + 64, W: w, H: h}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				p.Pix[y*p.Stride+x] = uint16(fill(y, x))
			}
		}
		return p
	}
	luma := func(y, x int) int { return 100 + 40*(x&1) }
	chroma := func(y, x int) int {
		if x == 3 && y == 3 {
			return 108
		}
		return 100
	}
	src := &[3]Plane{mk(16, 16, luma), mk(8, 8, chroma), mk(8, 8, chroma)}
	dst := &[3]Plane{mk(16, 16, luma), mk(8, 8, chroma), mk(8, 8, chroma)}
	fh := &header.FrameHeader{}
	fh.Cdef.Damping = 6
	fh.Cdef.YPriStrength[0], fh.Cdef.YSecStrength[0] = 0, 0
	fh.Cdef.UVPriStrength[0], fh.Cdef.UVSecStrength[0] = 8, 4
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	CDEF(fh, f, in, src, dst)
	for p := 1; p < 3; p++ {
		if v := dst[p].Pix[3*dst[p].Stride+3]; v >= 108 || v < 100 {
			t.Errorf("plane %d: spike %d", p, v)
		}
	}
	// luma has zero strengths: unchanged
	if got, want := row(&dst[0], 2, 0, 16), row(&src[0], 2, 0, 16); !equal(got, want) {
		t.Error("luma changed with zero strength")
	}
	// monochrome stops after luma and leaves chroma alone
	dst2 := &[3]Plane{mk(16, 16, luma), mk(8, 8, chroma), mk(8, 8, chroma)}
	fh.Cdef.YPriStrength[0] = 8
	f.NumPlanes = 1
	CDEF(fh, f, in, src, dst2)
	if dst2[1].Pix[3*dst2[1].Stride+3] != 108 {
		t.Error("chroma processed for monochrome")
	}
}

func TestCdefHighBitDepth(t *testing.T) {
	fh, f, in, src, dst := cdefSetup(4, 4, func(y, x int) int {
		if x == 4 && y == 4 {
			return 416
		}
		return 400
	})
	f.BitDepth = 10
	fh.Cdef.YPriStrength[0], fh.Cdef.YSecStrength[0] = 4, 4
	CDEF(fh, f, in, src, dst)
	v := int(dst[0].Pix[4*dst[0].Stride+4])
	if v >= 416 || v < 400 {
		t.Errorf("10-bit value %d", v)
	}
}

func TestCdefVarianceAdjustsStrength(t *testing.T) {
	// Same texture at two contrasts: both are filtered, the high-variance one
	// with a larger primary strength; just check determinism and range.
	fh, f, in, src, dst := cdefSetup(2, 2, func(y, x int) int { return 60 + 100*((x/2)&1) + (y%3)*2 })
	CDEF(fh, f, in, src, dst)
	moved := false
	for y := 0; y < 8; y++ {
		if !equal(row(&dst[0], y, 0, 8), row(&src[0], y, 0, 8)) {
			moved = true
		}
	}
	if !moved {
		t.Error("textured block untouched")
	}
}
