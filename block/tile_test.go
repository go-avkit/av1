package block

import (
	"errors"
	"testing"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
)

// synth builds a key frame header and sequence header from a variant byte, so
// that random tile data exercises palette, delta q/lf, segmentation, loop
// restoration, 128x128 superblocks, other bit depths and chroma layouts.
func synth(v byte, miCols, miRows int) (*header.SequenceHeader, *header.FrameHeader) {
	seq := &header.SequenceHeader{}
	seq.Color.NumPlanes = 3
	seq.Color.BitDepth = 8
	seq.Color.SubsamplingX, seq.Color.SubsamplingY = 1, 1
	seq.EnableCdef = true
	seq.EnableFilterIntra = true
	fh := &header.FrameHeader{FrameIsIntra: true}
	fh.FrameType = header.KeyFrame
	fh.MiCols, fh.MiRows = miCols, miRows
	fh.FrameWidth, fh.UpscaledWidth, fh.FrameHeight = miCols*4, miCols*4, miRows*4
	fh.Tile.Cols, fh.Tile.Rows = 1, 1
	fh.Tile.MiColStarts = []int{0, miCols}
	fh.Tile.MiRowStarts = []int{0, miRows}
	fh.Quant.BaseQIdx = 40 + int(v&3)*50
	fh.TxMode = header.TxModeSelect
	fh.AllowScreenContentTools = v&4 != 0
	if v&8 != 0 {
		fh.DeltaQ.Present = true
		fh.DeltaQ.Res = int(v>>4) & 3
		fh.DeltaLF.Present = true
		fh.DeltaLF.Multi = v&16 != 0
		fh.DeltaLF.Res = int(v>>5) & 3
	}
	if v&32 != 0 {
		seq.Use128x128Superblock = true
	}
	if v&64 != 0 {
		fh.Cdef.Bits = 2
	}
	if v&128 != 0 {
		for p := 0; p < 3; p++ {
			fh.Lr.Type[p] = uint8(header.RestoreWiener + p%2)
			fh.Lr.LoopRestorationSize[p] = 64
		}
		fh.Lr.Type[1] = header.RestoreSwitchable
	}
	switch v % 5 {
	case 1:
		seq.Color.BitDepth = 10
	case 2:
		seq.Color.NumPlanes = 1
	case 3:
		seq.Color.SubsamplingX, seq.Color.SubsamplingY = 0, 0
	case 4:
		fh.Seg.Enabled = true
		fh.Seg.SegIDPreSkip = v&2 != 0
		fh.Seg.LastActiveSegID = 5
		fh.Seg.FeatureEnabled[2][0] = true
		fh.Seg.FeatureData[2][0] = 20
		fh.Seg.FeatureEnabled[3][6] = true
	}
	return seq, fh
}

func FuzzDecodeTile(f *testing.F) {
	for v := 0; v < 256; v += 37 {
		seed := make([]byte, 600)
		for i := range seed {
			seed[i] = byte(i*31 + v)
		}
		f.Add(byte(v), seed)
	}
	f.Add(byte(0), []byte{})
	f.Add(byte(0), []byte{0xff, 0xff})
	f.Fuzz(func(t *testing.T, v byte, data []byte) {
		for i, dim := range [][2]int{{16, 16}, {37, 21}, {1, 1}, {33, 70}, {16, 16}, {37, 21}, {40, 37}} {
			seq, fh := synth(v, dim[0], dim[1])
			seq.EnableIntraEdgeFilter = true
			switch {
			case i == 4: // quantiser matrices, every level in turn
				fh.Quant.UsingQMatrix = true
				for p := range fh.SegQMLevel {
					for s := range fh.SegQMLevel[p] {
						fh.SegQMLevel[p][s] = (int(v) + p + s) % 16
					}
				}
			case i == 6: // intra block copy: prediction from the frame itself
				fh.AllowScreenContentTools, fh.AllowIntrabc = true, true
				fh.Lr.Type = [3]uint8{}
			case i == 5: // lossless: the Walsh-Hadamard path
				fh.Quant.BaseQIdx = 0
				fh.CodedLossless = true
				fh.TxMode = header.Only4x4
				for s := range fh.LosslessArray {
					fh.LosslessArray[s] = true
				}
			}
			var cdf entropy.CDFs
			cdf.InitDefaults(fh.Quant.BaseQIdx)
			cdf.ResetTile()
			// Any input must end in a result or an error, never a panic.
			if _, err := DecodeTile(seq, fh, 0, data, &cdf); err != nil && errors.Is(err, ErrUnsupported) {
				t.Fatal("intra frame reported unsupported")
			}
		}
	})
}

func TestDecodeTileRefuses(t *testing.T) {
	seq, fh := synth(0, 16, 16)
	var cdf entropy.CDFs
	cdf.InitDefaults(0)
	data := make([]byte, 64)
	bad := func(name string, mut func(*header.FrameHeader), want error) {
		t.Helper()
		seq, fh := synth(0, 16, 16)
		mut(fh)
		_, err := DecodeTile(seq, fh, 0, data, &cdf)
		if err == nil || (want != nil && !errors.Is(err, want)) {
			t.Errorf("%s: err %v", name, err)
		}
	}
	bad("inter", func(h *header.FrameHeader) { h.FrameIsIntra = false }, ErrUnsupported)
	bad("huge", func(h *header.FrameHeader) { h.MiCols, h.MiRows = 1<<20, 1<<20 }, nil)
	bad("wide", func(h *header.FrameHeader) { h.MiCols = 20000 }, nil)
	bad("no tiles", func(h *header.FrameHeader) { h.Tile.Cols = 0 }, nil)
	bad("short starts", func(h *header.FrameHeader) { h.Tile.MiColStarts = nil }, nil)
	bad("empty tile", func(h *header.FrameHeader) { h.Tile.MiRowStarts = []int{0, 0} }, nil)
	bad("lr size", func(h *header.FrameHeader) { h.Lr.Type[0] = header.RestoreWiener }, nil)
	bad("superres", func(h *header.FrameHeader) { h.UseSuperres = true; h.SuperresDenom = 0 }, nil)
	if _, err := DecodeTile(seq, fh, 1, data, &cdf); err == nil {
		t.Error("tile 1 of 1 accepted")
	}
	seq.Color.SubsamplingX = 2
	if _, err := DecodeTile(seq, fh, 0, data, &cdf); err == nil {
		t.Error("subsampling 2 accepted")
	}
	seq.Color.SubsamplingX = 1
	seq.Color.BitDepth = 16
	if _, err := DecodeTile(seq, fh, 0, data, &cdf); err == nil {
		t.Error("16-bit accepted")
	}
}

// TestDecodeTileRandom runs the parser on a deterministic spread of inputs, so
// that the parser is exercised by `go test` even without the clean-room goldens.
func TestDecodeTileRandom(t *testing.T) {
	var seed uint32 = 1
	next := func() byte {
		seed = seed*1664525 + 1013904223
		return byte(seed >> 24)
	}
	for v := 0; v < 256; v++ {
		data := make([]byte, 400)
		for i := range data {
			data[i] = next()
		}
		seq, fh := synth(byte(v), 40, 24)
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		cdf.ResetTile()
		if _, err := DecodeTile(seq, fh, 0, data, &cdf); err != nil && errors.Is(err, ErrUnsupported) {
			t.Fatal(err)
		}
	}
}

func TestSmallHelpers(t *testing.T) {
	for _, c := range []struct{ in, want int }{{0, 0}, {1, 0}, {2, 1}, {3, 2}, {4, 2}, {5, 3}, {255, 8}, {256, 8}, {257, 9}} {
		if got := ceilLog2(c.in); got != c.want {
			t.Errorf("ceilLog2(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	// inverse_recenter: v > 2r is the identity; odd v goes below r, even above.
	for _, c := range []struct{ r, v, want int }{{3, 7, 7}, {3, 6, 6}, {3, 5, 0}, {3, 4, 5}, {3, 1, 2}, {3, 0, 3}, {0, 0, 0}, {0, 1, 1}} {
		if got := inverseRecenter(c.r, c.v); got != c.want {
			t.Errorf("inverseRecenter(%d,%d) = %d, want %d", c.r, c.v, got, c.want)
		}
	}
	for _, c := range []struct{ x, n, want int }{{5, 0, 5}, {5, 1, 3}, {6, 2, 2}, {7, 2, 2}} {
		if got := round2(c.x, c.n); got != c.want {
			t.Errorf("round2(%d,%d) = %d, want %d", c.x, c.n, got, c.want)
		}
	}
	for _, c := range []struct{ unit, size, want int }{{64, 10, 1}, {64, 96, 2}, {64, 95, 1}, {256, 1080, 4}} {
		if got := countUnits(c.unit, c.size); got != c.want {
			t.Errorf("countUnits(%d,%d) = %d, want %d", c.unit, c.size, got, c.want)
		}
	}
	// Sgr_Params: set 10-13 have no pass 0 radius, 14-15 no pass 1 radius.
	for set := 0; set < 16; set++ {
		if sgrRadius(set, 0) != !(set >= 10 && set <= 13) || sgrRadius(set, 1) != (set < 14) {
			t.Errorf("sgrRadius set %d", set)
		}
	}
}

func TestPaletteColorContext(t *testing.T) {
	var m [64 * 64]uint8
	// No neighbour: scores all zero, identity order, hash 0.
	order, ctx := paletteColorContext(&m, 0, 0, 4)
	if order != [8]uint8{0, 1, 2, 3, 4, 5, 6, 7} || ctx != PaletteColorContext[0] {
		t.Errorf("origin: %v %d", order, ctx)
	}
	// left = 2 (score 2), above-left = 1 (score 1), above = 2 (score 2):
	// colour 2 scores 4 and moves first, colour 1 scores 1 second.
	m[0*mapStride+0] = 1
	m[0*mapStride+1] = 2
	m[1*mapStride+0] = 2
	order, ctx = paletteColorContext(&m, 1, 1, 4)
	if order[0] != 2 || order[1] != 1 || ctx != PaletteColorContext[4*PaletteColorHashMultipliers[0]+1*PaletteColorHashMultipliers[1]] {
		t.Errorf("neighbours: %v %d", order, ctx)
	}
}

func TestNegDeinterleave(t *testing.T) {
	// diff 0 is the reference itself; the result always stays within [0, max).
	for mx := 1; mx <= 8; mx++ {
		for ref := 0; ref < mx; ref++ {
			if got := negDeinterleave(0, ref, mx); got != ref {
				t.Errorf("negDeinterleave(0,%d,%d) = %d", ref, mx, got)
			}
			seen := map[int]bool{}
			for diff := 0; diff < mx; diff++ {
				got := negDeinterleave(diff, ref, mx)
				if got < 0 || got >= mx || seen[got] {
					t.Errorf("negDeinterleave(%d,%d,%d) = %d (seen %v)", diff, ref, mx, got, seen[got])
				}
				seen[got] = true
			}
		}
	}
}
