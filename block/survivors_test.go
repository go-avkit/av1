package block

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
)

// The intra frames of the clean-room corpus never code skip blocks, lossless
// segments, segmentation features or 16x64 chroma, so the goldens leave those
// branches unchecked. The tests below hold them: white-box tests that build a
// tile and call the syntax element, and a characterization digest of decodes
// that do reach them.

// newT builds a tile over deterministic data; mut edits the headers first.
func newT(t *testing.T, v byte, mut func(*header.SequenceHeader, *header.FrameHeader)) *tile {
	t.Helper()
	r := lcg(uint32(v) + 5)
	data := make([]byte, 256)
	for i := range data {
		data[i] = r.byte()
	}
	seq, fh := synth(v, 40, 24)
	if mut != nil {
		mut(seq, fh)
	}
	var c entropy.CDFs
	c.InitDefaults(fh.Quant.BaseQIdx)
	c.ResetTile()
	tl, err := newTile(seq, fh, 0, data, &c)
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

// read reports how many symbols f decoded.
func read(tl *tile, f func()) int {
	before := tl.d.Symbols()
	f()
	return tl.d.Symbols() - before
}

func TestCellBounds(t *testing.T) {
	tl := newT(t, 0, nil)
	if tl.rows != 24+32 || tl.stride != 40+32 {
		t.Fatalf("rows %d stride %d", tl.rows, tl.stride)
	}
	for _, p := range [][2]int{{-1, 0}, {0, -1}, {tl.rows, 0}, {0, tl.stride}} {
		if tl.cell(p[0], p[1]) != &tl.dummy {
			t.Errorf("cell%v is not the scratch cell", p)
		}
		if tl.palCell(p[0], p[1]) != &tl.dummyPal {
			t.Errorf("palCell%v is not the scratch cell", p)
		}
	}
	for _, p := range [][2]int{{0, 0}, {tl.rows - 1, tl.stride - 1}, {3, 5}} {
		if tl.cell(p[0], p[1]) != &tl.mi[p[0]*tl.stride+p[1]] {
			t.Errorf("cell%v is not mi[%d]", p, p[0]*tl.stride+p[1])
		}
		if tl.palCell(p[0], p[1]) != &tl.pal[p[0]*tl.stride+p[1]] {
			t.Errorf("palCell%v is not pal[%d]", p, p[0]*tl.stride+p[1])
		}
	}
}

func TestNs(t *testing.T) {
	tl := newT(t, 0, nil)
	for _, n := range []int{0, 1} {
		if got := read(tl, func() {
			if v := tl.ns(n); v != 0 {
				t.Errorf("ns(%d) = %d", n, v)
			}
		}); got != 0 {
			t.Errorf("ns(%d) read %d symbols", n, got)
		}
	}
	// ns(5): w = 3, m = 3; literals of 2 bits, then one more for v >= m.
	if got := read(tl, func() { tl.ns(5) }); got != 2 && got != 3 {
		t.Errorf("ns(5) read %d bools", got)
	}
}

func TestB2u(t *testing.T) {
	if b2u(true) != 1 || b2u(false) != 0 {
		t.Fatal("b2u")
	}
}

func TestAbs32(t *testing.T) {
	for _, c := range []struct {
		in   int32
		want int
	}{{0, 0}, {7, 7}, {-7, 7}, {-1 << 30, 1 << 30}} {
		if got := abs32(c.in); got != c.want {
			t.Errorf("abs32(%d) = %d", c.in, got)
		}
	}
}

func TestSignedSubexp(t *testing.T) {
	// (rr<<1) == mx is the first branch of decode_unsigned_subexp_with_ref_bool.
	if got := signedSubexp(0, 4, 2, 1); got != 1 {
		t.Errorf("boundary: %d, want 1", got)
	}
	if got := signedSubexp(-2, 2, 0, 1); got != -1 {
		t.Errorf("boundary with an offset: %d, want -1", got)
	}
	// rr = 3 > mx/2: mirrored.
	if got := signedSubexp(0, 4, 3, 1); got != 2 {
		t.Errorf("mirrored: %d, want 2", got)
	}
	if got := signedSubexp(0, 4, 3, 0); got != 3 {
		t.Errorf("mirrored v=0: %d, want the reference 3", got)
	}
	// v = 0 always gives the reference.
	for lo := -3; lo < 3; lo++ {
		for r := lo; r < lo+8; r++ {
			if got := signedSubexp(lo, lo+8, r, 0); got != r {
				t.Errorf("signedSubexp(%d,%d,%d,0) = %d", lo, lo+8, r, got)
			}
		}
	}
}

// negDeinterleaveSpec is neg_deinterleave (5.11.9) as the spec writes it.
func negDeinterleaveSpec(diff, ref, mx int) int {
	if ref == 0 {
		return diff
	}
	if ref >= mx-1 {
		return mx - diff - 1
	}
	if 2*ref < mx {
		if diff <= 2*ref {
			if diff&1 != 0 {
				return ref + ((diff + 1) >> 1)
			}
			return ref - (diff >> 1)
		}
		return diff
	}
	if diff <= 2*(mx-ref-1) {
		if diff&1 != 0 {
			return ref + ((diff + 1) >> 1)
		}
		return ref - (diff >> 1)
	}
	return mx - (diff + 1)
}

func TestNegDeinterleaveSpec(t *testing.T) {
	for mx := 1; mx <= 16; mx++ {
		for ref := 0; ref < mx; ref++ {
			for diff := 0; diff < mx; diff++ {
				if got, want := negDeinterleave(diff, ref, mx), negDeinterleaveSpec(diff, ref, mx); got != want {
					t.Errorf("negDeinterleave(%d,%d,%d) = %d, spec %d", diff, ref, mx, got, want)
				}
			}
		}
	}
}

func TestGetTxSize(t *testing.T) {
	tl := &tile{} // 4:4:4
	for _, c := range []struct{ size, want int }{
		{BLOCK_16X64, TX_16X32}, {BLOCK_64X16, TX_32X16}, {BLOCK_64X64, TX_32X32},
		{BLOCK_64X32, TX_32X32}, {BLOCK_32X64, TX_32X32}, {BLOCK_128X128, TX_32X32},
		{BLOCK_32X32, TX_32X32}, {BLOCK_16X32, TX_16X32}, {BLOCK_8X8, TX_8X8},
	} {
		tl.b.size = c.size
		if got := tl.getTxSize(1, TX_4X4); got != c.want {
			t.Errorf("chroma of block %d: tx %d, want %d", c.size, got, c.want)
		}
		if got := tl.getTxSize(0, TX_16X8); got != TX_16X8 {
			t.Errorf("luma tx changed: %d", got)
		}
	}
}

func TestQIndex(t *testing.T) {
	tl := newT(t, 0, func(_ *header.SequenceHeader, fh *header.FrameHeader) {
		fh.Quant.BaseQIdx = 100
		fh.Seg.Enabled = true
		fh.Seg.FeatureEnabled[2][header.SegLvlAltQ] = true
		fh.Seg.FeatureData[2][header.SegLvlAltQ] = 20
		fh.Seg.FeatureEnabled[3][header.SegLvlAltQ] = true
		fh.Seg.FeatureData[3][header.SegLvlAltQ] = -300
		fh.Seg.FeatureEnabled[4][header.SegLvlAltQ] = true
		fh.Seg.FeatureData[4][header.SegLvlAltQ] = 300
	})
	for _, c := range []struct{ seg, want int }{{0, 100}, {1, 100}, {2, 120}, {3, 0}, {4, 255}} {
		if got := tl.qIndex(c.seg); got != c.want {
			t.Errorf("qIndex(%d) = %d, want %d", c.seg, got, c.want)
		}
	}
}

func TestComputeTxType(t *testing.T) {
	tl := newT(t, 0, nil)
	tl.cell(0, 0).txType = ADST_ADST
	if got := tl.computeTxType(0, TX_4X4, 0, 0); got != ADST_ADST {
		t.Fatalf("luma type %d", got)
	}
	tl.b.lossless = true
	if got := tl.computeTxType(0, TX_4X4, 0, 0); got != DCT_DCT {
		t.Errorf("lossless luma type %d", got)
	}
	tl.b.lossless = false
	if got := tl.computeTxType(0, TX_64X64, 0, 0); got != DCT_DCT {
		t.Errorf("64x64 luma type %d", got)
	}
	// Chroma takes the mode's type when the tx set holds it, DCT otherwise.
	inSet, outSet := 0, 0
	for uv := DC_PRED; uv <= UV_CFL_PRED; uv++ {
		tl.b.uvMode = uv
		for txSz := 0; txSz < TX_SIZES_ALL; txSz++ {
			if TxSizeSqrUp[txSz] > TX_32X32 {
				continue
			}
			txType := ModeToTxfm[uv]
			want := DCT_DCT
			if TxTypeInSetIntra[tl.txSet(txSz)][txType] != 0 {
				want = txType
				if txType != DCT_DCT {
					inSet++
				}
			} else {
				outSet++
			}
			if got := tl.computeTxType(1, txSz, 0, 0); got != want {
				t.Errorf("uvMode %d tx %d: %d, want %d", uv, txSz, got, want)
			}
		}
	}
	if inSet == 0 || outSet == 0 {
		t.Errorf("both outcomes must occur: in %d out %d", inSet, outSet)
	}
}

func TestReadCdefConditions(t *testing.T) {
	setup := func(tl *tile) {
		tl.fh.Cdef.Bits = 2
		tl.cdefIdx = [2][2]int{{-1, -1}, {-1, -1}}
		tl.b = blk{r: 0, c: 0, size: BLOCK_64X64}
	}
	for _, c := range []struct {
		name string
		mut  func(*tile)
		want int
	}{
		{"read", func(*tile) {}, 2},
		{"skip", func(tl *tile) { tl.b.skip = true }, 0},
		{"coded lossless", func(tl *tile) { tl.fh.CodedLossless = true }, 0},
		{"cdef disabled", func(tl *tile) { tl.seq.EnableCdef = false }, 0},
		{"intrabc", func(tl *tile) { tl.fh.AllowIntrabc = true }, 0},
		{"already read", func(tl *tile) { tl.cdefIdx[0][0] = 1 }, 0},
	} {
		tl := newT(t, 0, nil)
		setup(tl)
		c.mut(tl)
		if got := read(tl, tl.readCdef); got != c.want {
			t.Errorf("%s: %d symbols, want %d", c.name, got, c.want)
		}
	}
}

func TestDeltaSuperblockSkip(t *testing.T) {
	for _, big := range []bool{false, true} {
		for _, f := range []struct {
			name string
			read func(*tile)
		}{
			{"delta q", (*tile).readDeltaQIndex},
			{"delta lf", (*tile).readDeltaLF},
		} {
			sb := BLOCK_64X64
			if big {
				sb = BLOCK_128X128
			}
			for _, c := range []struct {
				size int
				skip bool
				want bool // true when something is read
			}{
				{sb, true, false}, {sb, false, true},
				{BLOCK_32X32, true, true}, {BLOCK_32X32, false, true},
			} {
				tl := newT(t, 0, func(seq *header.SequenceHeader, fh *header.FrameHeader) {
					seq.Use128x128Superblock = big
					fh.DeltaQ.Present = true
					fh.DeltaLF.Present = true
				})
				tl.readDeltas = true
				tl.b = blk{size: c.size, skip: c.skip}
				if got := read(tl, func() { f.read(tl) }) > 0; got != c.want {
					t.Errorf("%s 128=%v size %d skip %v: read %v, want %v", f.name, big, c.size, c.skip, got, c.want)
				}
			}
		}
	}
}

func TestReadBlockTxSize(t *testing.T) {
	tl := newT(t, 0, nil)
	tl.b = blk{size: BLOCK_64X64, lossless: true}
	if got := read(tl, tl.readBlockTxSize); got != 0 || tl.b.txSize != TX_4X4 {
		t.Errorf("lossless: %d symbols, tx %d", got, tl.b.txSize)
	}
	tl.b = blk{size: BLOCK_64X64}
	if got := read(tl, tl.readBlockTxSize); got != 1 {
		t.Errorf("lossy: %d symbols", got)
	}
}

func TestReadLRIntrabc(t *testing.T) {
	for _, intrabc := range []bool{false, true} {
		tl := newT(t, 128, func(_ *header.SequenceHeader, fh *header.FrameHeader) {
			fh.AllowIntrabc = intrabc
		})
		got := read(tl, func() { tl.readLR(0, 0, BLOCK_64X64) })
		if (got > 0) == intrabc {
			t.Errorf("intrabc %v: %d symbols", intrabc, got)
		}
	}
}

// TestPartitionSubsizes: every symbol the partition cdf of a size can
// produce has valid block sizes, so decodePartition needs no guard.
func TestPartitionSubsizes(t *testing.T) {
	tl := &tile{cdf: &entropy.CDFs{}}
	for _, bSize := range []int{BLOCK_8X8, BLOCK_16X16, BLOCK_32X32, BLOCK_64X64, BLOCK_128X128} {
		n := len(tl.partitionCdf(bSize, 0)) - 1
		wantN := map[int]int{BLOCK_8X8: 4, BLOCK_128X128: 8}
		if w, ok := wantN[bSize]; ok && n != w {
			t.Errorf("size %d: %d partition symbols, want %d", bSize, n, w)
		}
		for p := 0; p < n; p++ {
			if PartitionSubsize[p][bSize] >= BLOCK_SIZES {
				t.Errorf("size %d partition %d: invalid sub-size", bSize, p)
			}
			if PartitionSubsize[PARTITION_SPLIT][bSize] >= BLOCK_SIZES {
				t.Errorf("size %d: invalid split size", bSize)
			}
		}
	}
}

// TestEobBound: the largest eob each EobPt cdf can code is 2^(N-1) for N
// symbols, which never exceeds the coefficient count of the transform.
func TestEobBound(t *testing.T) {
	var c entropy.CDFs
	syms := [7]int{
		len(c.EobPt16[0][0]) - 1, len(c.EobPt32[0][0]) - 1, len(c.EobPt64[0][0]) - 1,
		len(c.EobPt128[0][0]) - 1, len(c.EobPt256[0][0]) - 1, len(c.EobPt512[0]) - 1, len(c.EobPt1024[0]) - 1,
	}
	for txSz := 0; txSz < TX_SIZES_ALL; txSz++ {
		m := min(TxWidthLog2[txSz], 5) + min(TxHeightLog2[txSz], 5) - 4
		n := syms[min(m, 6)]
		segEob := min(1024, TxWidth[txSz]*TxHeight[txSz])
		if txSz == TX_16X64 || txSz == TX_64X16 {
			segEob = 512
		}
		if 1<<(n-1) > segEob {
			t.Errorf("tx %d: eob up to %d, segEob %d", txSz, 1<<(n-1), segEob)
		}
	}
}

// TestPaletteColorContextHash: whatever the neighbours, the hash is one of
// the entries of Palette_Color_Context that are not -1.
func TestPaletteColorContextHash(t *testing.T) {
	var m [64 * 64]uint8
	for n := 2; n <= 8; n++ {
		for _, rc := range [][2]int{{0, 1}, {1, 0}, {1, 1}} {
			for a := 0; a < n; a++ {
				for b := 0; b < n; b++ {
					for d := 0; d < n; d++ {
						if rc[1] > 0 {
							m[rc[0]*mapStride+rc[1]-1] = uint8(a) // left
						}
						if rc[0] > 0 && rc[1] > 0 {
							m[(rc[0]-1)*mapStride+rc[1]-1] = uint8(b) // above left
						}
						if rc[0] > 0 {
							m[(rc[0]-1)*mapStride+rc[1]] = uint8(d) // above
						}
						if _, ctx := paletteColorContext(&m, rc[0], rc[1], n); ctx < 0 || ctx > 4 {
							t.Fatalf("n %d at %v colours %d %d %d: context %d", n, rc, a, b, d, ctx)
						}
					}
				}
			}
		}
	}
}

// TestErrorsReachTheCaller: inputs whose coefficients end in a Golomb code
// that is too long, or that run past the data, must return the error from
// whichever partition they sit in.
func TestErrorsReachTheCaller(t *testing.T) {
	fill := func(b byte, n int) []byte {
		d := make([]byte, n)
		for i := range d {
			d[i] = b
		}
		return d
	}
	for _, c := range []struct {
		fill byte
		v    byte
		n    int
	}{{0x55, 0, 8}, {0x55, 16, 8}, {0xff, 29, 8}, {0x55, 238, 100}, {0xaa, 196, 100}} {
		seq, fh := synth(c.v, 40, 24)
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		cdf.ResetTile()
		if _, err := DecodeTile(seq, fh, 0, fill(c.fill, c.n), &cdf); !errors.Is(err, entropy.ErrGolomb) {
			t.Errorf("fill %#x variant %d: %v, want a Golomb error", c.fill, c.v, err)
		}
	}
	// Data that ends early: the overread is reported at the exit.
	seq, fh := synth(0, 40, 24)
	var cdf entropy.CDFs
	cdf.InitDefaults(fh.Quant.BaseQIdx)
	cdf.ResetTile()
	if _, err := DecodeTile(seq, fh, 0, fill(0, 8), &cdf); !errors.Is(err, entropy.ErrOverread) {
		t.Errorf("short data: %v, want an overread", err)
	}
	// A tile too short for the symbol decoder.
	if _, err := DecodeTile(seq, fh, 0, nil, &cdf); !errors.Is(err, entropy.ErrTileTooShort) {
		t.Errorf("empty tile: %v", err)
	}
	// One byte starts legally and runs out: an overread, not a refusal.
	if _, err := DecodeTile(seq, fh, 0, []byte{1}, &cdf); !errors.Is(err, entropy.ErrOverread) {
		t.Errorf("one byte: %v", err)
	}
}

// TestPartitionPathsReachBlocks decodes with every partition shape on the
// frame edge and inside, and holds the totals: a partition that drops or
// repeats a block changes them.
func TestDecodeDigest(t *testing.T) {
	h := sha256.New()
	for v := 0; v < 256; v++ {
		for f := 0; f < 4; f++ {
			r := lcg(uint32(v*4+f) + 1)
			data := make([]byte, 600)
			for i := range data {
				data[i] = r.byte()
			}
			seq, fh := synth(byte(v), 40, 24)
			fh.ReducedTxSet = f&1 != 0
			if f&2 != 0 {
				if v%5 == 4 {
					fh.LosslessArray[2] = true
				} else {
					fh.CodedLossless = true
					fh.TxMode = header.Only4x4
					for i := range fh.LosslessArray {
						fh.LosslessArray[i] = true
					}
				}
			}
			var cdf entropy.CDFs
			cdf.InitDefaults(fh.Quant.BaseQIdx)
			cdf.ResetTile()
			st, err := DecodeTile(seq, fh, 0, data, &cdf)
			cdf.ClearCounters()
			fmt.Fprintf(h, "%d/%d %v %d %d %d %s\n", v, f, err, st.Symbols, st.BitsConsumed, st.MaxBits, cdf.Hash())
		}
	}
	got := hex.EncodeToString(h.Sum(nil))
	const want = "18b6c5b9bdefb32225aa71e0ca97cdf13a91bc31e13f016545ef8991d3572bae"
	if got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
}
