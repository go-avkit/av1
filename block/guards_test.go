package block

import (
	"testing"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
)

// Each test below holds a guard whose removal would make the code index out
// of range or shift by a negative count. A panic is turned into a failure
// here, so that the guard is held by an assertion and not by a crash.

// noPanic runs f and reports a panic as a test failure.
func noPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: panicked: %v", what, r)
		}
	}()
	f()
}

func TestRound2ZeroShift(t *testing.T) {
	noPanic(t, "round2(x, 0)", func() {
		if got := round2(5, 0); got != 5 {
			t.Errorf("round2(5,0) = %d", got)
		}
	})
	if got := round2(5, 1); got != 3 {
		t.Errorf("round2(5,1) = %d", got)
	}
}

func TestCellBoundsNoPanic(t *testing.T) {
	tl := newT(t, 0, nil)
	noPanic(t, "cell", func() {
		for _, p := range [][2]int{{-1, 0}, {0, -1}, {tl.r0 - 1, tl.c0}, {tl.r0, tl.c0 - 1},
			{tl.r0 + tl.rows, tl.c0}, {tl.r0, tl.c0 + tl.stride}} {
			if tl.cell(p[0], p[1]) != &tl.dummy {
				t.Errorf("cell%v is not the scratch cell", p)
			}
			if tl.palCell(p[0], p[1]) != &tl.dummyPal {
				t.Errorf("palCell%v is not the scratch cell", p)
			}
		}
	})
}

func TestSplitOrSmallestBlock(t *testing.T) {
	// BLOCK_8X8 has 4 partition symbols; the derived probability may only sum
	// those, and the result equals a read of the same data with that cdf.
	for _, vert := range []bool{false, true} {
		for v := 0; v < 64; v++ {
			tl := newT(t, byte(v), nil)
			cdf := tl.partitionCdf(BLOCK_8X8, 0)
			p := func(x int) int {
				w := int(cdf[x])
				if x > 0 {
					w -= int(cdf[x-1])
				}
				return w
			}
			psum := p(PARTITION_VERT) + p(PARTITION_SPLIT)
			if vert {
				psum = p(PARTITION_HORZ) + p(PARTITION_SPLIT)
			}
			var d entropy.Decoder
			r := lcg(uint32(v) + 5)
			data := make([]byte, 256)
			for i := range data {
				data[i] = r.byte()
			}
			if err := d.Init(data, false); err != nil {
				t.Fatal(err)
			}
			want := d.Symbol([]uint16{uint16(32768 - psum), 32768, 0})
			noPanic(t, "splitOr", func() {
				if got := tl.splitOr(BLOCK_8X8, 0, vert); got != want {
					t.Errorf("vert %v data %d: %d, want %d", vert, v, got, want)
				}
			})
		}
	}
}

func TestDecodePartitionOutside(t *testing.T) {
	tl := newT(t, 0, nil)
	for _, p := range [][2]int{{tl.miRows, 0}, {0, tl.miCols}, {tl.miRows + 8, tl.miCols + 8}} {
		noPanic(t, "decodePartition outside", func() {
			if got := read(tl, func() {
				if err := tl.decodePartition(p[0], p[1], BLOCK_64X64); err != nil {
					t.Errorf("at %v: %v", p, err)
				}
			}); got != 0 {
				t.Errorf("at %v: %d symbols read outside the frame", p, got)
			}
		})
	}
}

func TestNewTileRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		mut  func(*header.SequenceHeader, *header.FrameHeader)
	}{
		{"no tile columns", func(_ *header.SequenceHeader, fh *header.FrameHeader) { fh.Tile.Cols = 0 }},
		{"no tile rows", func(_ *header.SequenceHeader, fh *header.FrameHeader) { fh.Tile.Rows = 0 }},
		{"short column starts", func(_ *header.SequenceHeader, fh *header.FrameHeader) { fh.Tile.MiColStarts = fh.Tile.MiColStarts[:1] }},
		{"short row starts", func(_ *header.SequenceHeader, fh *header.FrameHeader) { fh.Tile.MiRowStarts = fh.Tile.MiRowStarts[:1] }},
		{"no mi rows", func(_ *header.SequenceHeader, fh *header.FrameHeader) { fh.MiRows = 0 }},
		{"huge mi cols", func(_ *header.SequenceHeader, fh *header.FrameHeader) { fh.MiCols = 1 << 30 }},
		{"subsampling x", func(seq *header.SequenceHeader, _ *header.FrameHeader) { seq.Color.SubsamplingX = 2 }},
		{"subsampling y", func(seq *header.SequenceHeader, _ *header.FrameHeader) { seq.Color.SubsamplingY = 2 }},
		{"superres denom low", func(_ *header.SequenceHeader, fh *header.FrameHeader) {
			fh.UseSuperres, fh.SuperresDenom = true, header.SuperresDenomMin-1
		}},
		{"superres denom high", func(_ *header.SequenceHeader, fh *header.FrameHeader) {
			fh.UseSuperres, fh.SuperresDenom = true, header.SuperresDenomMin+1<<header.SuperresDenomBits
		}},
		{"lr size small", func(_ *header.SequenceHeader, fh *header.FrameHeader) {
			fh.Lr.Type[0], fh.Lr.LoopRestorationSize[0] = header.RestoreWiener, 16
		}},
		{"lr size large", func(_ *header.SequenceHeader, fh *header.FrameHeader) {
			fh.Lr.Type[0], fh.Lr.LoopRestorationSize[0] = header.RestoreWiener, 512
		}},
		{"no planes", func(seq *header.SequenceHeader, _ *header.FrameHeader) { seq.Color.NumPlanes = 0 }},
		{"bit depth", func(seq *header.SequenceHeader, _ *header.FrameHeader) { seq.Color.BitDepth = 16 }},
	} {
		seq, fh := synth(0, 40, 24)
		c.mut(seq, fh)
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		noPanic(t, c.name, func() {
			if _, err := newTile(seq, fh, 0, make([]byte, 64), &cdf); err == nil {
				t.Errorf("%s: accepted", c.name)
			}
			if _, err := DecodeTile(seq, fh, 0, make([]byte, 64), &cdf); err == nil {
				t.Errorf("%s: DecodeTile accepted", c.name)
			}
		})
	}
	// A tile number outside the grid, and a bound on the intra-only entry.
	seq, fh := synth(0, 40, 24)
	var cdf entropy.CDFs
	cdf.InitDefaults(fh.Quant.BaseQIdx)
	for _, n := range []int{-1, fh.Tile.Cols * fh.Tile.Rows} {
		noPanic(t, "tile number", func() {
			if _, err := newTile(seq, fh, n, make([]byte, 64), &cdf); err == nil {
				t.Errorf("tile %d accepted", n)
			}
		})
	}
	// A valid header passes the same checks.
	if _, err := newTile(seq, fh, 0, make([]byte, 64), &cdf); err != nil {
		t.Errorf("valid header refused: %v", err)
	}
}

// TestNewTileAcceptsEverySuperresDenominator pins the legal range of 5.9.8:
// coded_denom is 3 bits, so SuperresDenom runs from 9 to 16.
func TestNewTileAcceptsEverySuperresDenominator(t *testing.T) {
	for d := header.SuperresDenomMin; d < header.SuperresDenomMin+1<<header.SuperresDenomBits; d++ {
		seq, fh := synth(0, 40, 24)
		fh.UseSuperres, fh.SuperresDenom = true, d
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		if _, err := newTile(seq, fh, 0, make([]byte, 64), &cdf); err != nil {
			t.Errorf("denominator %d: %v", d, err)
		}
	}
}
