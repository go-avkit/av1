package block

import (
	"testing"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
)

// interTile builds a tile of an inter frame of 16x16 mi units, ready for a
// block to be placed in it. data feeds the symbol decoder.
func interTile(t *testing.T, v byte, data []byte) *tile {
	t.Helper()
	seq, fh, slots := synthInter(v, 16, 16, data)
	fr, err := NewFrame(seq, fh, slots)
	if err != nil {
		t.Fatal(err)
	}
	var cdf entropy.CDFs
	cdf.InitDefaults(fh.Quant.BaseQIdx)
	cdf.ResetTile()
	tl, err := newTile(seq, fh, 0, data, &cdf)
	if err != nil {
		t.Fatal(err)
	}
	tl.f = fr
	return tl
}

func zeros(n int) []byte { return make([]byte, n) }

func place(tl *tile, r, c, size int) {
	tl.b = blk{r: r, c: c, size: size, availU: tl.inside(r-1, c), availL: tl.inside(r, c-1)}
	tl.b.refFrame = [2]int{header.IntraFrame, refNone}
}

func TestInterSegmentID(t *testing.T) {
	setup := func() *tile {
		tl := interTile(t, 0, zeros(64))
		for i := range tl.f.prevSeg {
			tl.f.prevSeg[i] = 5
		}
		// The 2x2 block at (4,4) sees 5, 3, 6, 7 below.
		tl.f.prevSeg[4*16+5] = 3
		tl.f.prevSeg[5*16+4] = 6
		tl.f.prevSeg[5*16+5] = 7
		place(tl, 4, 4, BLOCK_8X8)
		tl.b.segID = 4
		return tl
	}
	t.Run("disabled", func(t *testing.T) {
		tl := setup()
		tl.fh.Seg.Enabled = false
		tl.interSegmentID(true)
		if tl.b.segID != 0 {
			t.Errorf("segID %d, want 0", tl.b.segID)
		}
	})
	t.Run("no map update takes the minimum of the previous map", func(t *testing.T) {
		tl := setup()
		tl.fh.Seg.Enabled = true
		tl.fh.Seg.UpdateMap = false
		tl.fh.Seg.SegIDPreSkip = false
		tl.interSegmentID(true)
		if tl.b.segID != 3 || tl.d.Symbols() != 0 {
			t.Errorf("segID %d symbols %d, want 3 and 0", tl.b.segID, tl.d.Symbols())
		}
	})
	t.Run("pre skip pass without SegIdPreSkip", func(t *testing.T) {
		tl := setup()
		tl.fh.Seg.Enabled = true
		tl.fh.Seg.UpdateMap = true
		tl.fh.Seg.SegIDPreSkip = false
		tl.interSegmentID(true)
		if tl.b.segID != 0 || tl.d.Symbols() != 0 {
			t.Errorf("segID %d symbols %d, want 0 and 0", tl.b.segID, tl.d.Symbols())
		}
	})
	t.Run("skipped block clears the prediction contexts", func(t *testing.T) {
		tl := setup()
		tl.fh.Seg.Enabled = true
		tl.fh.Seg.UpdateMap = true
		tl.fh.Seg.TemporalUpdate = true
		tl.fh.Seg.SegIDPreSkip = false
		for i := range tl.aboveSegPred {
			tl.aboveSegPred[i] = 1
		}
		for i := range tl.leftSegPred {
			tl.leftSegPred[i] = 1
		}
		tl.b.skip = true
		tl.interSegmentID(false)
		if tl.d.Symbols() != 0 {
			t.Errorf("a skipped block read %d symbols", tl.d.Symbols())
		}
		for i := 0; i < 16; i++ {
			wantA, wantL := uint8(1), uint8(1)
			if i == 4 || i == 5 {
				wantA, wantL = 0, 0
			}
			if tl.aboveSegPred[i] != wantA || tl.leftSegPred[i] != wantL {
				t.Errorf("context %d: above %d left %d, want %d %d", i, tl.aboveSegPred[i], tl.leftSegPred[i], wantA, wantL)
			}
		}
	})
	t.Run("temporal update", func(t *testing.T) {
		seen := [2]bool{}
		for fill := 0; fill < 256 && !(seen[0] && seen[1]); fill++ {
			tl := interTile(t, 0, append(zeros(0), byte(fill), byte(fill*7), byte(fill*13), 1, 2, 3, 4, 5))
			for i := range tl.f.prevSeg {
				tl.f.prevSeg[i] = 5
			}
			place(tl, 4, 4, BLOCK_8X8)
			tl.fh.Seg.Enabled = true
			tl.fh.Seg.UpdateMap = true
			tl.fh.Seg.TemporalUpdate = true
			tl.fh.Seg.SegIDPreSkip = true
			tl.fh.Seg.LastActiveSegID = 7
			tl.interSegmentID(true)
			p := tl.aboveSegPred[4]
			if tl.aboveSegPred[5] != p || tl.leftSegPred[4] != p || tl.leftSegPred[5] != p || p > 1 {
				t.Fatalf("fill %d: contexts %d %d %d %d", fill, tl.aboveSegPred[4], tl.aboveSegPred[5], tl.leftSegPred[4], tl.leftSegPred[5])
			}
			seen[p] = true
			if p == 1 && tl.b.segID != 5 {
				t.Errorf("fill %d: predicted flag set but segID %d, want 5", fill, tl.b.segID)
			}
		}
		if !seen[0] || !seen[1] {
			t.Errorf("both values of seg_id_predicted must be exercised, saw %v", seen)
		}
	})
}

func TestReadSkipModeGuards(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(tl *tile)
		read bool
	}{
		{"allowed", func(tl *tile) {}, true},
		{"not present", func(tl *tile) { tl.fh.SkipModePresent = false }, false},
		{"narrow", func(tl *tile) { tl.b.size = BLOCK_4X16 }, false},
		{"short", func(tl *tile) { tl.b.size = BLOCK_16X4 }, false},
		{"skip feature", func(tl *tile) { tl.fh.Seg.FeatureEnabled[0][segLvlSkip] = true }, false},
		{"ref feature", func(tl *tile) { tl.fh.Seg.FeatureEnabled[0][segLvlRefFrame] = true }, false},
		{"global feature", func(tl *tile) { tl.fh.Seg.FeatureEnabled[0][segLvlGlobalMv] = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic %v", r)
				}
			}()
			tl := interTile(t, 0, zeros(64))
			tl.fh.SkipModePresent = true
			tl.fh.Seg.Enabled = true
			place(tl, 4, 4, BLOCK_8X8)
			tc.mut(tl)
			tl.readSkipMode()
			if got := tl.d.Symbols() > 0; got != tc.read {
				t.Errorf("read a symbol: %v, want %v", got, tc.read)
			}
			if !tc.read && tl.b.skipMode {
				t.Error("skip mode set without being read")
			}
		})
	}
}

func TestIsScaled(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("panic %v", r)
		}
	}()
	tl := interTile(t, 0, zeros(8))
	if tl.isScaled(header.LastFrame) {
		t.Error("a reference of the frame's size is scaled")
	}
	tl.f.refs[0].UpscaledWidth *= 2
	if !tl.isScaled(header.LastFrame) {
		t.Error("a reference of twice the width is not scaled")
	}
	tl.f.refs[0].UpscaledWidth /= 2
	tl.f.refs[0].FrameHeight *= 2
	if !tl.isScaled(header.LastFrame) {
		t.Error("a reference of twice the height is not scaled")
	}
	tl.f.refs[0].FrameHeight /= 2
	tl.f.refs[1] = nil
	if !tl.isScaled(header.Last2Frame) {
		t.Error("a missing reference is not scaled")
	}
	tl.fh.FrameWidth = 0
	if !tl.isScaled(header.LastFrame) {
		t.Error("a zero frame width is not scaled")
	}
	tl.fh.FrameWidth = 64
	tl.fh.FrameHeight = 0
	if !tl.isScaled(header.LastFrame) {
		t.Error("a zero frame height is not scaled")
	}
}

func TestClip3(t *testing.T) {
	for _, c := range [][4]int32{{-5, 5, -9, -5}, {-5, 5, 9, 5}, {-5, 5, 0, 0}, {-5, 5, -5, -5}, {-5, 5, 5, 5}} {
		if got := clip3(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("clip3(%d, %d, %d) = %d, want %d", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestTemporalCandidateNeedsEveryList(t *testing.T) {
	setup := func(valid0, valid1 bool) *tile {
		tl := interTile(t, 0, zeros(8))
		fr := tl.f
		fr.w8 = 8
		for ref := header.LastFrame; ref <= header.AltrefFrame; ref++ {
			m := make([]Mv, 64)
			for i := range m {
				m[i] = Mv{invalidMv, invalidMv}
			}
			fr.mfmv[ref] = m
		}
		if valid0 {
			fr.mfmv[header.LastFrame][2*8+2] = Mv{16, 24}
		}
		if valid1 {
			fr.mfmv[header.AltrefFrame][2*8+2] = Mv{-16, 8}
		}
		place(tl, 4, 4, BLOCK_8X8)
		tl.b.refFrame = [2]int{header.LastFrame, header.AltrefFrame}
		return tl
	}
	for _, tc := range []struct {
		valid0, valid1 bool
		want           int
	}{{true, true, 1}, {true, false, 0}, {false, true, 0}, {false, false, 0}} {
		tl := setup(tc.valid0, tc.valid1)
		tl.addTplRefMv(0, 0, true)
		if tl.ms.numMvFound != tc.want {
			t.Errorf("lists valid %v %v: %d candidates, want %d", tc.valid0, tc.valid1, tl.ms.numMvFound, tc.want)
		}
	}
}

func TestRefMvCandidateNeedsAnInterBlock(t *testing.T) {
	for _, inter := range []bool{false, true} {
		tl := interTile(t, 0, zeros(8))
		place(tl, 4, 4, BLOCK_8X8)
		tl.b.refFrame = [2]int{header.LastFrame, refNone}
		c := tl.cell(3, 4)
		c.refFrame = [2]int8{header.LastFrame, refNone}
		c.mvs[0] = Mv{8, 8}
		c.miSize = uint8(BLOCK_8X8)
		c.yMode = uint8(NEARESTMV)
		c.isInter = inter
		c.written = true
		tl.addRefMvCandidate(3, 4, false, 2)
		if got := tl.ms.numMvFound > 0; got != inter {
			t.Errorf("inter %v: candidate added %v", inter, got)
		}
	}
}

func TestAddSample(t *testing.T) {
	setup := func() *tile {
		tl := interTile(t, 0, zeros(8))
		place(tl, 4, 4, BLOCK_8X8)
		tl.b.refFrame = [2]int{header.LastFrame, refNone}
		return tl
	}
	mark := func(tl *tile, r, c int, mv Mv) {
		cl := tl.cell(r, c)
		cl.written = true
		cl.refFrame = [2]int8{header.LastFrame, refNone}
		cl.mvs[0] = mv
	}
	t.Run("valid", func(t *testing.T) {
		tl := setup()
		mark(tl, 3, 4, Mv{})
		tl.addSample(-1, 0)
		if tl.b.numSamples != 1 || tl.b.numSamplesScanned != 1 {
			t.Errorf("samples %d scanned %d", tl.b.numSamples, tl.b.numSamplesScanned)
		}
	})
	t.Run("far motion is scanned but not valid", func(t *testing.T) {
		tl := setup()
		mark(tl, 3, 4, Mv{200, 200})
		tl.addSample(-1, 0)
		if tl.b.numSamples != 0 || tl.b.numSamplesScanned != 1 {
			t.Errorf("samples %d scanned %d", tl.b.numSamples, tl.b.numSamplesScanned)
		}
	})
	t.Run("invalid after the first is not recorded", func(t *testing.T) {
		tl := setup()
		mark(tl, 3, 4, Mv{200, 200})
		tl.addSample(-1, 0)
		first := tl.b.candList[0]
		if first == ([4]int32{}) {
			t.Fatal("the first scanned sample is recorded even when invalid")
		}
		tl.b.numSamplesScanned = 1
		tl.b.candList[0] = [4]int32{}
		tl.addSample(-1, 0)
		if tl.b.candList[0] != ([4]int32{}) || tl.b.numSamplesScanned != 2 {
			t.Errorf("candList %v scanned %d", tl.b.candList[0], tl.b.numSamplesScanned)
		}
	})
	t.Run("full", func(t *testing.T) {
		tl := setup()
		mark(tl, 3, 4, Mv{})
		tl.b.numSamplesScanned = lsSamplesMax
		tl.addSample(-1, 0)
		if tl.b.numSamples != 0 || tl.b.numSamplesScanned != lsSamplesMax {
			t.Errorf("samples %d scanned %d", tl.b.numSamples, tl.b.numSamplesScanned)
		}
	})
	t.Run("outside the tile", func(t *testing.T) {
		tl := setup()
		// A block that crossed the tile's right edge wrote past it.
		mark(tl, 4, tl.c1, Mv{})
		tl.addSample(0, tl.c1-tl.b.c)
		if tl.b.numSamples != 0 || tl.b.numSamplesScanned != 0 {
			t.Errorf("samples %d scanned %d", tl.b.numSamples, tl.b.numSamplesScanned)
		}
	})
}

func TestTxContextWidths(t *testing.T) {
	for _, tc := range []struct {
		skip, inter bool
		want        int
	}{{true, true, 128}, {false, true, 64}, {true, false, 64}} {
		tl := interTile(t, 0, zeros(8))
		place(tl, 4, 4, BLOCK_64X64)
		for _, p := range [][2]int{{3, 4}, {4, 3}} {
			c := tl.cell(p[0], p[1])
			c.skip = uint8(b2i(tc.skip))
			c.isInter = tc.inter
			c.miSize = uint8(BLOCK_128X128)
			c.txSize = uint8(TX_64X64)
		}
		if got := tl.aboveTxWidth(4, 4); got != tc.want {
			t.Errorf("skip %v inter %v: above width %d, want %d", tc.skip, tc.inter, got, tc.want)
		}
		if got := tl.leftTxHeight(4, 4); got != tc.want {
			t.Errorf("skip %v inter %v: left height %d, want %d", tc.skip, tc.inter, got, tc.want)
		}
	}
}

func TestVarTxSizeStaysInTheFrame(t *testing.T) {
	tl := interTile(t, 0, zeros(64))
	place(tl, 12, 0, BLOCK_64X64)
	tl.readVarTxSize(tl.miRows, 0, TX_64X64, 0)
	tl.readVarTxSize(0, tl.miCols, TX_64X64, 0)
	if tl.d.Symbols() != 0 {
		t.Errorf("an off-frame transform read %d symbols", tl.d.Symbols())
	}
}
