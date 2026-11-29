package postfilter

import (
	"testing"

	"github.com/go-avkit/av1/header"
)

func TestHelpers(t *testing.T) {
	if clip3(0, 5, -1) != 0 || clip3(0, 5, 9) != 5 || clip3(0, 5, 3) != 3 {
		t.Error("clip3")
	}
	if abs(-3) != 3 || abs(3) != 3 || abs(0) != 0 {
		t.Error("abs")
	}
	if round2(5, 0) != 5 || round2(5, 1) != 3 || round2(4, 1) != 2 || round2(-3, 1) != -1 {
		t.Error("round2")
	}
	for x, want := range map[int]int{1: 0, 2: 1, 3: 1, 4: 2, 255: 7, 256: 8} {
		if floorLog2(x) != want {
			t.Errorf("floorLog2(%d)", x)
		}
	}
	if TxWidth(0) != 4 || TxHeight(5) != 8 || TxWidth(18) != 64 || TxHeight(18) != 16 {
		t.Error("tx dims")
	}
}

func TestNewInfo(t *testing.T) {
	in := NewInfo(33, 17)
	if len(in.Skip) != 33*17 || len(in.DeltaLF) != 33*17 || len(in.TxSize[2]) != 33*17 || len(in.BlockH4[1]) != 33*17 {
		t.Fatal("per-mi sizes")
	}
	if in.CdefStride != 2 || len(in.CdefIdx) != 2*3 {
		t.Fatalf("cdef grid %d x %d", in.CdefStride, len(in.CdefIdx))
	}
	for _, v := range in.CdefIdx {
		if v != -1 {
			t.Fatal("cdef_idx not initialised to -1")
		}
	}
	in = NewInfo(16, 16)
	if in.CdefStride != 1 || len(in.CdefIdx) != 1 {
		t.Fatal("exact 64x64 grid")
	}
	in = NewInfo(17, 16)
	if len(in.CdefIdx) != 2 {
		t.Fatal("rows round up")
	}
}

func TestSegFeature(t *testing.T) {
	var fh header.FrameHeader
	fh.Seg.FeatureEnabled[2][3] = true
	if seg(&fh, 2, 3) {
		t.Error("disabled segmentation reports a feature")
	}
	fh.Seg.Enabled = true
	if !seg(&fh, 2, 3) || seg(&fh, 2, 4) || seg(&fh, 1, 3) {
		t.Error("feature lookup")
	}
}

// testFrame builds an 8-bit luma-only frame of 2x1 4x4 units... generally
// miRows x miCols, filled by fill(y, x).
func testFrame(miRows, miCols int, fill func(y, x int) int) (*Info, *[3]Plane, *header.FrameHeader, Format) {
	in := NewInfo(miRows, miCols)
	for i := range in.Skip {
		in.BlockW4[0][i], in.BlockH4[0][i] = 1, 1
		in.BlockW4[1][i], in.BlockH4[1][i] = 1, 1
		in.Intra[i] = true
	}
	w, h := miCols*4, miRows*4
	pl := &[3]Plane{{Pix: make([]uint16, (w+64)*(h+64)), Stride: w + 64, W: w, H: h}}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pl[0].Pix[y*pl[0].Stride+x] = uint16(fill(y, x))
		}
	}
	fh := &header.FrameHeader{FrameWidth: w, FrameHeight: h, MiRows: miRows, MiCols: miCols}
	return in, pl, fh, Format{NumPlanes: 1, BitDepth: 8}
}

func row(p *Plane, y, x0, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = int(p.Pix[y*p.Stride+x0+i])
	}
	return out
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDeblockNarrow(t *testing.T) {
	// Two 4x4 columns, left 100, right 108; filterSize 4.
	in, pl, fh, f := testFrame(2, 2, func(y, x int) int {
		if x < 4 {
			return 100
		}
		return 108
	})
	fh.LF.Level[0], fh.LF.Level[1] = 32, 32
	Deblock(fh, f, in, pl)
	// limit=max(1,32)=32, no hev (thresh 2): filter=3*8=24; f1=(28)>>3=3,
	// f2=(27)>>3=3; q0=108-3=105, p0=100+3=103; filter=round2(3,1)=2;
	// q1=108-2=106, p1=100+2=102.
	want := []int{100, 100, 102, 103, 105, 106, 108, 108}
	if got := row(&pl[0], 0, 0, 8); !equal(got, want) {
		t.Errorf("vertical edge: %v want %v", got, want)
	}
}

func TestDeblockHorizontalAndHev(t *testing.T) {
	in, pl, fh, f := testFrame(2, 2, func(y, x int) int {
		if y < 4 {
			return 100
		}
		return 140
	})
	fh.LF.Level[0], fh.LF.Level[1] = 63, 63
	Deblock(fh, f, in, pl)
	// no hev (p1 == p0): filter=3*40=120; f1=124>>3=15, f2=123>>3=15;
	// q0=125, p0=115; filter=round2(15,1)=8; q1=132, p1=108.
	got := []int{int(pl[0].Pix[0]), int(pl[0].Pix[1*pl[0].Stride]), int(pl[0].Pix[2*pl[0].Stride]),
		int(pl[0].Pix[3*pl[0].Stride]), int(pl[0].Pix[4*pl[0].Stride]), int(pl[0].Pix[5*pl[0].Stride]),
		int(pl[0].Pix[6*pl[0].Stride]), int(pl[0].Pix[7*pl[0].Stride])}
	want := []int{100, 100, 108, 115, 125, 132, 140, 140}
	if !equal(got, want) {
		t.Errorf("horizontal edge: %v want %v", got, want)
	}
}

func TestDeblockHev(t *testing.T) {
	vals := []int{100, 100, 90, 100, 108, 108, 108, 108}
	in, pl, fh, f := testFrame(2, 2, func(y, x int) int { return vals[x] })
	fh.LF.Level[0], fh.LF.Level[1] = 32, 32
	Deblock(fh, f, in, pl)
	// hev: filter=clamp(-18)+3*8=6; f1=1, f2=1; only p0 and q0 move.
	want := []int{100, 100, 90, 101, 107, 108, 108, 108}
	if got := row(&pl[0], 0, 0, 8); !equal(got, want) {
		t.Errorf("hev: %v want %v", got, want)
	}
}

func TestWideFilter(t *testing.T) {
	pix := []uint16{0, 0, 0, 0, 16, 16, 16, 16}
	wideFilter(pix, 4, 1, 0, 3)
	want := []uint16{0, 2, 4, 6, 10, 12, 14, 16}
	for i := range want {
		if pix[i] != want[i] {
			t.Fatalf("8-tap luma: %v want %v", pix, want)
		}
	}
	// chroma 6-tap: n=2, n2=1
	pix = []uint16{0, 0, 0, 16, 16, 16}
	wideFilter(pix, 3, 1, 1, 3)
	if pix[0] != 0 || pix[5] != 16 || pix[2] == 0 || pix[3] == 16 {
		t.Errorf("6-tap chroma: %v", pix)
	}
	// 13-tap: a constant stays constant, a step is smoothed monotonically
	pix = make([]uint16, 14)
	for i := 7; i < 14; i++ {
		pix[i] = 64
	}
	wideFilter(pix, 7, 1, 0, 4)
	if pix[0] != 0 || pix[13] != 64 {
		t.Errorf("13-tap outer samples moved: %v", pix)
	}
	for i := 1; i < 14; i++ {
		if pix[i] < pix[i-1] {
			t.Errorf("13-tap not monotone: %v", pix)
		}
	}
}

func TestDeblockMaskRefuses(t *testing.T) {
	in, pl, fh, f := testFrame(2, 2, func(y, x int) int {
		if x < 4 {
			return 0
		}
		return 255
	})
	fh.LF.Level[0], fh.LF.Level[1] = 4, 4
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 3, 2); !equal(got, []int{0, 255}) {
		t.Errorf("strong edge filtered: %v", got)
	}
}

func TestDeblockLevelZeroAndSkip(t *testing.T) {
	step := func(y, x int) int {
		if x < 4 {
			return 100
		}
		return 108
	}
	in, pl, fh, f := testFrame(2, 2, step)
	Deblock(fh, f, in, pl) // level 0
	if got := row(&pl[0], 0, 3, 2); !equal(got, []int{100, 108}) {
		t.Errorf("level 0 filtered: %v", got)
	}
	// With level 0 even a tiny step (inside limit 1 / blimit 5) must stay.
	in, pl, fh, f = testFrame(2, 2, func(y, x int) int { return 100 + 2*(x/4) })
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 3, 2); !equal(got, []int{100, 102}) {
		t.Errorf("level 0 small step filtered: %v", got)
	}
	// previous block supplies the level when the current one is 0 (segment
	// feature gives the left block a level).
	in, pl, fh, f = testFrame(2, 2, step)
	fh.Seg.Enabled = true
	fh.Seg.FeatureEnabled[1][segLvlAltLfYV] = true
	fh.Seg.FeatureData[1][segLvlAltLfYV] = 20
	in.SegID[0], in.SegID[2] = 1, 1 // left column of both mi rows
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 3, 2); equal(got, []int{100, 108}) {
		t.Error("previous block level not used")
	}
	// An edge that is not a block edge of a skipped inter block is not filtered.
	in, pl, fh, f = testFrame(2, 2, step)
	fh.LF.Level[0] = 32
	for i := range in.Skip {
		in.Skip[i], in.Intra[i] = true, false
		in.BlockW4[0][i] = 2
		in.BlockH4[0][i] = 2
	}
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 3, 2); !equal(got, []int{100, 108}) {
		t.Errorf("skipped inter interior edge filtered: %v", got)
	}
	// A transform size larger than the position is not a tx edge.
	in, pl, fh, f = testFrame(2, 2, step)
	fh.LF.Level[0] = 32
	for i := range in.TxSize[0] {
		in.TxSize[0][i] = 1 // 8x8
	}
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 3, 2); !equal(got, []int{100, 108}) {
		t.Errorf("non-tx edge filtered: %v", got)
	}
	// the frame edge itself is never filtered
	if got := row(&pl[0], 0, 0, 1); got[0] != 100 {
		t.Error("left frame edge touched")
	}
}

func TestFilterStrength(t *testing.T) {
	in := NewInfo(1, 1)
	var fh header.FrameHeader
	fh.LF.Level = [4]int{20, 30, 40, 50}
	lvl, limit, blimit, thresh := filterStrength(&fh, in, 0, 0, 0, 1)
	if lvl != 30 || limit != 30 || blimit != 2*32+30 || thresh != 1 {
		t.Errorf("luma pass 1: %d %d %d %d", lvl, limit, blimit, thresh)
	}
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 1, 0); lvl != 40 {
		t.Error("U level")
	}
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 2, 0); lvl != 50 {
		t.Error("V level")
	}
	// delta_lf: single vs multi
	in.DeltaLF[0] = [4]int8{5, 6, 7, 8}
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 0, 1); lvl != 35 {
		t.Errorf("single deltaLF: %d", lvl)
	}
	fh.DeltaLF.Multi = true
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 0, 1); lvl != 36 {
		t.Errorf("multi deltaLF: %d", lvl)
	}
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 2, 0); lvl != 58 {
		t.Errorf("multi deltaLF V: %d", lvl)
	}
	in.DeltaLF[0] = [4]int8{100, 0, 0, 0}
	fh.DeltaLF.Multi = false
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 0, 0); lvl != 63 {
		t.Error("clamp to 63")
	}
	in.DeltaLF[0] = [4]int8{}
	// sharpness
	fh.LF.Sharpness = 3
	_, limit, _, _ = filterStrength(&fh, in, 0, 0, 0, 0) // lvl 20 >> 1 = 10 -> min 6
	if limit != 6 {
		t.Errorf("sharpness 3 limit %d", limit)
	}
	fh.LF.Sharpness = 5
	_, limit, _, _ = filterStrength(&fh, in, 0, 0, 0, 0) // 20>>2 = 5, max 4
	if limit != 4 {
		t.Errorf("sharpness 5 limit %d", limit)
	}
	fh.LF.Sharpness = 0
	fh.LF.Level[0] = 0
	if _, limit, _, _ = filterStrength(&fh, in, 0, 0, 0, 0); limit != 1 {
		t.Error("limit floor")
	}
	// segment feature (clamped) and reference/mode deltas
	fh.LF.Level[0] = 40
	fh.Seg.Enabled = true
	fh.Seg.FeatureEnabled[3][segLvlAltLfYV] = true
	fh.Seg.FeatureData[3][segLvlAltLfYV] = -50
	in.SegID[0] = 3
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 0, 0); lvl != 0 {
		t.Errorf("segment feature: %d", lvl)
	}
	fh.Seg.Enabled = false
	fh.LF.DeltaEnabled = true
	fh.LF.RefDeltas[0] = 1
	fh.LF.RefDeltas[2] = -2
	fh.LF.ModeDeltas[1] = 4
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 0, 0); lvl != 42 {
		t.Errorf("intra delta: %d", lvl) // 40 + (1<<1)
	}
	in.RefFrame[0], in.ModeType[0] = 2, 1
	if lvl, _, _, _ = filterStrength(&fh, in, 0, 0, 0, 0); lvl != 44 {
		t.Errorf("inter delta: %d", lvl) // 40 + (-2<<1) + (4<<1)
	}
}

func TestDeblockWideFilters(t *testing.T) {
	// 16-wide transforms on both sides of a small step: 13-tap filter.
	in, pl, fh, f := testFrame(4, 8, func(y, x int) int {
		if x < 16 {
			return 100
		}
		return 101
	})
	for i := range in.TxSize[0] {
		in.TxSize[0][i] = 2
		in.BlockW4[0][i], in.BlockH4[0][i] = 4, 4
	}
	fh.LF.Level[0] = 63
	Deblock(fh, f, in, pl)
	got := row(&pl[0], 0, 10, 12)
	want := []int{100, 100, 100, 100, 100, 101, 101, 101, 101, 101, 101, 101}
	if equal(got, want) {
		t.Error("wide filter not applied")
	}
	for i := 1; i < len(got); i++ {
		if got[i] < got[i-1] {
			t.Errorf("not monotone: %v", got)
		}
	}
	// 8-tap on luma, 6-tap on chroma
	in, pl, fh, f = testFrame(4, 8, func(y, x int) int {
		if x < 8 {
			return 100
		}
		return 101
	})
	for i := range in.TxSize[0] {
		in.TxSize[0][i] = 1
		in.BlockW4[0][i], in.BlockH4[0][i] = 2, 2
	}
	fh.LF.Level[0] = 63
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 4, 8); got[3] != 100 || got[4] != 101 {
		t.Errorf("flat 1-step edge must round back to itself: %v", got)
	}
}

func TestDeblockChromaAndHighBitDepth(t *testing.T) {
	const miRows, miCols = 4, 4
	in := NewInfo(miRows, miCols)
	for i := range in.Skip {
		in.Intra[i] = true
		in.BlockW4[0][i], in.BlockH4[0][i] = 1, 1
		in.BlockW4[1][i], in.BlockH4[1][i] = 1, 1
	}
	w := miCols * 4 >> 1
	h := miRows * 4 >> 1
	mk := func() Plane { return Plane{Pix: make([]uint16, (w+64)*(h+64)), Stride: w + 64, W: w, H: h} }
	pl := &[3]Plane{{Pix: make([]uint16, 80*80), Stride: 80, W: 16, H: 16}, mk(), mk()}
	for p := 1; p < 3; p++ {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				v := 400
				if x >= 4 {
					v = 432
				}
				pl[p].Pix[y*pl[p].Stride+x] = uint16(v)
			}
		}
	}
	for i := range in.TxSize[1] {
		in.TxSize[1][i], in.TxSize[2][i] = 0, 0
	}
	fh := &header.FrameHeader{FrameWidth: 16, FrameHeight: 16, MiRows: miRows, MiCols: miCols}
	fh.LF.Level = [4]int{0, 0, 40, 0} // U filtered, V not
	Deblock(fh, Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 10}, in, pl)
	if pl[1].Pix[3] == 400 && pl[1].Pix[4] == 432 {
		t.Error("U plane not filtered")
	}
	if pl[2].Pix[3] != 400 || pl[2].Pix[4] != 432 {
		t.Error("V plane filtered despite level 0")
	}
}

func TestDeblockClipsToVisibleArea(t *testing.T) {
	in, pl, fh, f := testFrame(2, 4, func(y, x int) int {
		if x < 4 {
			return 100
		}
		return 108
	})
	fh.FrameWidth = 8 // columns at x >= 8 are off screen
	fh.LF.Level[0] = 32
	for x := 8; x < 16; x++ {
		pl[0].Pix[x] = uint16(x * 10)
	}
	Deblock(fh, f, in, pl)
	if got := row(&pl[0], 0, 8, 8); got[0] != 80 || got[7] != 150 {
		t.Errorf("off-screen filtered: %v", got)
	}
	fh.FrameHeight = 4
	in, pl, fh2, f := testFrame(2, 2, func(y, x int) int {
		if y < 4 {
			return 100
		}
		return 108
	})
	fh2.FrameHeight = 4
	fh2.LF.Level[0] = 32
	Deblock(fh2, f, in, pl)
	if pl[0].Pix[3*pl[0].Stride] != 100 || pl[0].Pix[4*pl[0].Stride] != 108 {
		t.Error("row off screen filtered")
	}
}
