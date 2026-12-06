package block

import (
	"errors"
	"fmt"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/postfilter"
	"github.com/go-avkit/av1/recon"
)

// ErrUnsupported is returned for tile syntax this package does not parse yet:
// inter frames and intra block copy both need the motion vector stack (7.10.2).
var ErrUnsupported = errors.New("block: tile syntax not supported (inter frame or intra block copy)")

// Stats is what a decoded tile reports: the numbers the S1 goldens check.
type Stats struct {
	Symbols      int   // symbols and bools decoded
	BitsConsumed int   // trailing_bit_position relative to the tile start
	MaxBits      int   // SymbolMaxBits at exit
	PaddingErr   error // nil when the trailing bit and the padding are as 8.2.4 requires
}

// miInfo is what later blocks read of an already decoded 4x4 unit.
type miInfo struct {
	miSize, yMode, uvMode, skip, segID uint8
	txSize                             uint8 // InterTxSizes
	txType                             uint8 // TxTypes
	palY, palUV                        uint8 // PaletteSizes

	// Inter state (RefFrames, Mvs, IsInters, SkipModes, InterpFilters,
	// CompGroupIdxs, CompoundIdxs); written is "has been written for this
	// frame".
	refFrame                   [2]int8
	mvs                        [2]Mv
	isInter, skipMode, written bool
	interp                     [2]uint8
	compGroupIdx, compoundIdx  uint8
}

// palCell holds the palette colours of a 4x4 unit (the Y and U palettes).
type palCell struct{ y, u [paletteNumColors]uint16 }

// blk is the state of the block being decoded.
type blk struct {
	r, c, size                                 int
	hasChroma                                  bool
	availU, availL, availUChroma, availLChroma bool
	skip, lossless                             bool
	segID                                      int
	yMode, uvMode                              int
	useFilterIntra                             bool
	filterMode                                 int
	palSizeY, palSizeUV                        int
	palY, palU, palV                           [paletteNumColors]uint16
	txSize                                     int
	angleDeltaY, angleDeltaUV                  int
	cflAlphaU, cflAlphaV                       int

	// Inter state.
	isInter, skipMode, useIntrabc bool
	refFrame                      [2]int
	mv                            [2]Mv
	interp                        [2]int
	motionMode                    int
	interintra, wedgeInterintra   bool
	compGroupIdx, compoundIdx     int
	compoundType                  int
	refMvIdx                      int
	numSamples, numSamplesScanned int
	candList                      [lsSamplesMax][4]int32
	interintraMode                int
	wedgeIndex, wedgeSign         int
	maskType                      int
	localWarp                     [6]int32 // LocalWarpParams
	localValid                    bool
	aboveRef, leftRef             [2]int
}

// tile is the decoder state of one tile.
type tile struct {
	d   entropy.Decoder
	cdf *entropy.CDFs
	seq *header.SequenceHeader
	fh  *header.FrameHeader

	subX, subY, numPlanes, bitDepth int
	miRows, miCols                  int
	r0, r1, c0, c1                  int
	stride, rows                    int
	mi                              []miInfo
	pal                             []palCell
	dummy                           miInfo
	dummyPal                        palCell

	aboveLevel, aboveDc [3][]uint8
	leftLevel, leftDc   [3][]uint8

	cdefIdx     [2][2]int
	currentQIdx int
	deltaLF     [frameLfCount]int
	readDeltas  bool
	refSgrXqd   [3][2]int
	refLrWiener [3][2][3]int

	f  *Frame
	ms mvStack
	is *interScratch
	// aboveSegPred and leftSegPred are AboveSegPredContext and
	// LeftSegPredContext, indexed by absolute mi column and row.
	aboveSegPred, leftSegPred []uint8

	// blockDecoded is BlockDecoded of 5.11.3, indexed [plane][y+1][x+1].
	blockDecoded [3][blockDecodedDim][blockDecodedDim]bool
	// maxLumaW and maxLumaH are MaxLumaW and MaxLumaH of 5.11.35.
	maxLumaW, maxLumaH int
	// eob and planeTxType are what coeffs leaves for reconstruct.
	eob, planeTxType int
	dq               [1024]int32
	res              [64 * 64]int32
	ibc              recon.BlockCopyScratch

	b        blk
	quant    [1024]int32
	colorMap [2][64 * 64]uint8
}

// DecodeTile parses the tile syntax (5.11.2) of tile number tileNum from data,
// updating cdf, the tile's own copy of the frame CDFs. It does no prediction or
// reconstruction.
//
// It decodes intra frames only; DecodeTileFrame takes the Frame an inter frame
// needs.
func DecodeTile(seq *header.SequenceHeader, fh *header.FrameHeader, tileNum int, data []byte, cdf *entropy.CDFs) (Stats, error) {
	if !fh.FrameIsIntra {
		return Stats{}, ErrUnsupported
	}
	f, err := NewFrame(seq, fh, [header.NumRefFrames]*FrameState{})
	if err != nil {
		return Stats{}, err
	}
	return DecodeTileFrame(f, tileNum, data, cdf)
}

// DecodeTileFrame is DecodeTile for a tile of the frame f: it also parses the
// inter frame syntax and records the block data the reference frame update
// needs in f.
func DecodeTileFrame(f *Frame, tileNum int, data []byte, cdf *entropy.CDFs) (Stats, error) {
	t, err := newTile(f.seq, f.fh, tileNum, data, cdf)
	if err != nil {
		return Stats{}, err
	}
	t.f = f
	if err := t.decodeTile(); err != nil {
		return Stats{}, err
	}
	st := Stats{Symbols: t.d.Symbols(), BitsConsumed: t.d.BitsConsumed(), MaxBits: t.d.MaxBits()}
	if err := t.d.Exit(false); err != nil {
		return st, err
	}
	st.PaddingErr = t.d.Exit(true)
	return st, nil
}

// newTile checks the headers and sets the tile decoder up: the bounds,
// the context arrays and the symbol decoder.
func newTile(seq *header.SequenceHeader, fh *header.FrameHeader, tileNum int, data []byte, cdf *entropy.CDFs) (*tile, error) {
	ti := &fh.Tile
	if ti.Cols <= 0 || ti.Rows <= 0 || tileNum < 0 || tileNum >= ti.Cols*ti.Rows ||
		len(ti.MiColStarts) < ti.Cols+1 || len(ti.MiRowStarts) < ti.Rows+1 {
		return nil, fmt.Errorf("block: bad tile geometry for tile %d", tileNum)
	}
	// Caps of design section 5 (level 6.3), re-checked here because the frame
	// header may come from a caller that built it by hand. int64: 32-bit safe.
	if fh.MiRows <= 0 || fh.MiCols <= 0 || int64(fh.MiRows)*int64(fh.MiCols) > maxMiUnits ||
		fh.MiRows > maxMiDim || fh.MiCols > maxMiDim {
		return nil, fmt.Errorf("block: frame of %dx%d mi units exceeds the caps", fh.MiCols, fh.MiRows)
	}
	if seq.Color.SubsamplingX > 1 || seq.Color.SubsamplingY > 1 {
		return nil, errors.New("block: bad chroma subsampling")
	}
	if fh.UseSuperres && (fh.SuperresDenom < header.SuperresDenomMin || fh.SuperresDenom > header.SuperresDenomMin+1<<header.SuperresDenomBits-1) {
		return nil, errors.New("block: bad superres denominator")
	}
	for p := 0; p < 3 && p < seq.Color.NumPlanes; p++ {
		if sz := fh.Lr.LoopRestorationSize[p]; fh.Lr.Type[p] != header.RestoreNone && (sz < 32 || sz > 256) {
			return nil, errors.New("block: bad loop restoration unit size")
		}
	}
	row, col := tileNum/ti.Cols, tileNum%ti.Cols
	t := &tile{cdf: cdf, seq: seq, fh: fh}
	t.subX, t.subY = int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
	t.numPlanes, t.bitDepth = seq.Color.NumPlanes, seq.Color.BitDepth
	t.miRows, t.miCols = fh.MiRows, fh.MiCols
	t.r0, t.r1 = ti.MiRowStarts[row], min(ti.MiRowStarts[row+1], t.miRows)
	t.c0, t.c1 = ti.MiColStarts[col], min(ti.MiColStarts[col+1], t.miCols)
	if t.r0 >= t.r1 || t.c0 >= t.c1 || t.numPlanes < 1 || t.numPlanes > 3 || t.bitDepth < 8 || t.bitDepth > 12 {
		return nil, fmt.Errorf("block: bad tile %d extent", tileNum)
	}
	t.stride = t.c1 - t.c0 + 32
	t.rows = t.r1 - t.r0 + 32
	t.mi = make([]miInfo, t.stride*t.rows)
	t.pal = make([]palCell, t.stride*t.rows)
	for p := range t.aboveLevel {
		t.aboveLevel[p] = make([]uint8, t.c1+64)
		t.aboveDc[p] = make([]uint8, t.c1+64)
		t.leftLevel[p] = make([]uint8, t.r1+64)
		t.leftDc[p] = make([]uint8, t.r1+64)
	}
	t.aboveSegPred = make([]uint8, t.c1+64)
	t.leftSegPred = make([]uint8, t.r1+64)
	if err := t.d.Init(data, fh.DisableCdfUpdate); err != nil {
		return nil, err
	}
	t.currentQIdx = fh.Quant.BaseQIdx
	return t, nil
}

// cell returns the mi unit at absolute position (r, c); positions outside the
// tile's padded area go to a scratch cell so that block writes past the frame
// edge are harmless.
func (t *tile) cell(r, c int) *miInfo {
	r -= t.r0
	c -= t.c0
	if r < 0 || c < 0 || r >= t.rows || c >= t.stride {
		return &t.dummy
	}
	return &t.mi[r*t.stride+c]
}

func (t *tile) palCell(r, c int) *palCell {
	r -= t.r0
	c -= t.c0
	if r < 0 || c < 0 || r >= t.rows || c >= t.stride {
		return &t.dummyPal
	}
	return &t.pal[r*t.stride+c]
}

// inside is is_inside (5.11.51).
func (t *tile) inside(r, c int) bool {
	return c >= t.c0 && c < t.c1 && r >= t.r0 && r < t.r1
}

// ns reads an NS(n) value (4.10.10) with the arithmetic decoder's literals.
//
// NS(0) and NS(1) are 0 without reading anything: w-1 is 0 bits then, and
// v < m holds (TestNs), so no special case is needed.
func (t *tile) ns(n int) int {
	w := 0
	for x := n; x != 0; x >>= 1 {
		w++
	}
	m := (1 << w) - n
	v := t.d.Literal(w - 1)
	if v < m {
		return v
	}
	return (v << 1) - m + t.d.Literal(1)
}

func (t *tile) decodeTile() error {
	sbSize := BLOCK_64X64
	if t.seq.Use128x128Superblock {
		sbSize = BLOCK_128X128
	}
	sb4 := Num4x4BlocksWide[sbSize]
	for p := 0; p < 3; p++ {
		t.refSgrXqd[p] = SgrprojXqdMid
		for pass := 0; pass < 2; pass++ {
			t.refLrWiener[p][pass] = WienerTapsMid
		}
	}
	for r := t.r0; r < t.r1; r += sb4 {
		for p := range t.leftLevel {
			clear(t.leftLevel[p])
			clear(t.leftDc[p])
		}
		clear(t.leftSegPred)
		for c := t.c0; c < t.c1; c += sb4 {
			t.readDeltas = t.fh.DeltaQ.Present
			for i := range t.cdefIdx {
				t.cdefIdx[i] = [2]int{-1, -1}
			}
			t.clearBlockDecoded(r, c, sb4)
			t.readLR(r, c, sbSize)
			if err := t.decodePartition(r, c, sbSize); err != nil {
				return err
			}
		}
	}
	return nil
}

// partitionCdf returns the partition cdf for block size bSize and context ctx.
func (t *tile) partitionCdf(bSize, ctx int) []uint16 {
	switch MiWidthLog2[bSize] {
	case 1:
		return t.cdf.PartitionW8[ctx][:]
	case 2:
		return t.cdf.PartitionW16[ctx][:]
	case 3:
		return t.cdf.PartitionW32[ctx][:]
	case 4:
		return t.cdf.PartitionW64[ctx][:]
	}
	return t.cdf.PartitionW128[ctx][:]
}

// splitOr reads split_or_horz (vert false) or split_or_vert (vert true): a
// boolean whose probability is derived from the partition cdf (8.3.2).
func (t *tile) splitOr(bSize, ctx int, vert bool) int {
	cdf := t.partitionCdf(bSize, ctx)
	n := len(cdf) - 1 // number of partition symbols
	p := func(x int) int {
		if x >= n {
			return 0
		}
		v := int(cdf[x])
		if x > 0 {
			v -= int(cdf[x-1])
		}
		return v
	}
	var psum int
	if !vert {
		psum = p(PARTITION_VERT) + p(PARTITION_SPLIT) + p(PARTITION_HORZ_A) + p(PARTITION_VERT_A) + p(PARTITION_VERT_B)
		if bSize != BLOCK_128X128 {
			psum += p(PARTITION_VERT_4)
		}
	} else {
		psum = p(PARTITION_HORZ) + p(PARTITION_SPLIT) + p(PARTITION_HORZ_A) + p(PARTITION_HORZ_B) + p(PARTITION_VERT_A)
		if bSize != BLOCK_128X128 {
			psum += p(PARTITION_HORZ_4)
		}
	}
	// The derived cdf is not adapted: it lives for one symbol.
	tmp := [3]uint16{uint16(32768 - psum), 32768, 0}
	return t.d.Symbol(tmp[:])
}

func (t *tile) decodePartition(r, c, bSize int) error {
	if r >= t.miRows || c >= t.miCols {
		return nil
	}
	availU, availL := t.inside(r-1, c), t.inside(r, c-1)
	half := Num4x4BlocksWide[bSize] >> 1
	quarter := half >> 1
	hasRows := r+half < t.miRows
	hasCols := c+half < t.miCols
	ctxFor := func() int {
		bsl := MiWidthLog2[bSize]
		ctx := 0
		if availU && MiWidthLog2[t.cell(r-1, c).miSize] < bsl {
			ctx++
		}
		if availL && MiHeightLog2[t.cell(r, c-1).miSize] < bsl {
			ctx += 2
		}
		return ctx
	}
	var partition int
	switch {
	case bSize < BLOCK_8X8:
		partition = PARTITION_NONE
	case hasRows && hasCols:
		partition = t.d.Symbol(t.partitionCdf(bSize, ctxFor()))
	case hasCols:
		partition = PARTITION_HORZ
		if t.splitOr(bSize, ctxFor(), false) != 0 {
			partition = PARTITION_SPLIT
		}
	case hasRows:
		partition = PARTITION_VERT
		if t.splitOr(bSize, ctxFor(), true) != 0 {
			partition = PARTITION_SPLIT
		}
	default:
		partition = PARTITION_SPLIT
	}
	// The partition symbols the cdf of bSize can produce all have a valid
	// sub-size (TestPartitionSubsizes), so the lookups below stay in range.
	subSize := PartitionSubsize[partition][bSize]
	splitSize := PartitionSubsize[PARTITION_SPLIT][bSize]
	// The blocks of the partition, in decoding order: the offset in mi units
	// from (r, c), and the size. One loop below decodes them, so an error from
	// a block has one way out.
	type part struct{ dr, dc, size int }
	var parts [4]part
	n := 0
	add := func(ro, co, size int) {
		parts[n] = part{ro * half, co * half, size}
		n++
	}
	switch partition {
	case PARTITION_NONE:
		add(0, 0, subSize)
	case PARTITION_HORZ:
		add(0, 0, subSize)
		if hasRows {
			add(1, 0, subSize)
		}
	case PARTITION_VERT:
		add(0, 0, subSize)
		if hasCols {
			add(0, 1, subSize)
		}
	case PARTITION_HORZ_4:
		for i := 0; i < 4 && (i < 3 || r+quarter*3 < t.miRows); i++ {
			parts[n] = part{quarter * i, 0, subSize}
			n++
		}
	case PARTITION_VERT_4:
		for i := 0; i < 4 && (i < 3 || c+quarter*3 < t.miCols); i++ {
			parts[n] = part{0, quarter * i, subSize}
			n++
		}
	case PARTITION_SPLIT:
		for _, o := range [4][2]int{{0, 0}, {0, 1}, {1, 0}, {1, 1}} {
			if err := t.decodePartition(r+o[0]*half, c+o[1]*half, subSize); err != nil {
				return err
			}
		}
		return nil
	case PARTITION_HORZ_A:
		add(0, 0, splitSize)
		add(0, 1, splitSize)
		add(1, 0, subSize)
	case PARTITION_HORZ_B:
		add(0, 0, subSize)
		add(1, 0, splitSize)
		add(1, 1, splitSize)
	case PARTITION_VERT_A:
		add(0, 0, splitSize)
		add(1, 0, splitSize)
		add(0, 1, subSize)
	case PARTITION_VERT_B:
		add(0, 0, subSize)
		add(0, 1, splitSize)
		add(1, 1, splitSize)
	}
	for i := 0; i < n; i++ {
		if err := t.decodeBlock(r+parts[i].dr, c+parts[i].dc, parts[i].size); err != nil {
			return err
		}
	}
	return nil
}

func (t *tile) decodeBlock(r, c, size int) error {
	t.b = blk{r: r, c: c, size: size, refFrame: [2]int{header.IntraFrame, refNone}}
	b := &t.b
	bw4, bh4 := Num4x4BlocksWide[size], Num4x4BlocksHigh[size]
	switch {
	case bh4 == 1 && t.subY != 0 && r&1 == 0:
		b.hasChroma = false
	case bw4 == 1 && t.subX != 0 && c&1 == 0:
		b.hasChroma = false
	default:
		b.hasChroma = t.numPlanes > 1
	}
	b.availU, b.availL = t.inside(r-1, c), t.inside(r, c-1)
	b.availUChroma, b.availLChroma = b.availU, b.availL
	if b.hasChroma {
		if t.subY != 0 && bh4 == 1 {
			b.availUChroma = t.inside(r-2, c)
		}
		if t.subX != 0 && bw4 == 1 {
			b.availLChroma = t.inside(r, c-2)
		}
	} else {
		b.availUChroma, b.availLChroma = false, false
	}
	if t.fh.FrameIsIntra {
		t.intraFrameModeInfo()
	} else {
		t.interFrameModeInfo()
	}
	t.paletteTokens()
	t.readBlockTxSize()
	if b.skip {
		t.resetBlockContext(bw4, bh4)
	}
	// The mode info other blocks read is stored before the residual (which
	// reads TxTypes of this block) and the rest after it, as 5.11.5 does; the
	// residual does not read the rest, so one pass is equivalent. InterTxSizes
	// (txSize) was stored by readBlockTxSize.
	mv1 := b.mv[1]
	if b.refFrame[1] <= header.IntraFrame {
		mv1 = Mv{}
	}
	for y := 0; y < bh4 && r+y < t.r1+16; y++ {
		for x := 0; x < bw4 && c+x < t.c1+16; x++ {
			m := t.cell(r+y, c+x)
			m.yMode = uint8(b.yMode)
			if !b.isInter && b.hasChroma {
				m.uvMode = uint8(b.uvMode)
			}
			m.miSize = uint8(size)
			m.skip = b2u(b.skip)
			m.segID = uint8(b.segID)
			m.palY, m.palUV = uint8(b.palSizeY), uint8(b.palSizeUV)
			m.refFrame = [2]int8{int8(b.refFrame[0]), int8(b.refFrame[1])}
			m.isInter, m.skipMode, m.written = b.isInter, b.skipMode, true
			if b.isInter {
				m.mvs = [2]Mv{b.mv[0], mv1}
				m.interp = [2]uint8{uint8(b.interp[0]), uint8(b.interp[1])}
				if !b.useIntrabc {
					m.compGroupIdx, m.compoundIdx = uint8(b.compGroupIdx), uint8(b.compoundIdx)
				}
			}
			if b.palSizeY > 0 || b.palSizeUV > 0 {
				pc := t.palCell(r+y, c+x)
				pc.y, pc.u = b.palY, b.palU
			}
			if t.f != nil && r+y < t.miRows && c+x < t.miCols {
				i := (r+y)*t.miCols + c + x
				t.f.refFrames[2*i], t.f.refFrames[2*i+1] = m.refFrame[0], m.refFrame[1]
				if b.isInter {
					t.f.mvs[2*i], t.f.mvs[2*i+1] = b.mv[0], mv1
				}
				t.f.segIDs[i] = uint8(b.segID)
				t.recordInfo(i)
			}
		}
	}
	if b.useIntrabc {
		t.predictIntrabc()
	} else if b.isInter {
		t.computePrediction()
	}
	return t.residual()
}

// recordInfo stores, for mode info position i of the current block, the
// values the post-filters read (MiSizes, Skips, RefFrames, YModes, SegmentIds,
// DeltaLFs).
func (t *tile) recordInfo(i int) {
	in, b := t.f.info, &t.b
	in.Skip[i] = b.skip
	in.Intra[i] = b.refFrame[0] <= header.IntraFrame
	in.RefFrame[i] = int8(b.refFrame[0])
	if b.isInter && b.yMode >= NEARESTMV && b.yMode != GLOBALMV && b.yMode != GLOBAL_GLOBALMV {
		in.ModeType[i] = 1
	} else {
		in.ModeType[i] = 0
	}
	in.SegID[i] = uint8(b.segID)
	for k := range in.DeltaLF[i] {
		in.DeltaLF[i][k] = int8(t.deltaLF[k])
	}
	for k := 0; k < 2; k++ {
		rs := t.planeResidualSize(b.size, k)
		in.BlockW4[k][i], in.BlockH4[k][i] = uint8(Num4x4BlocksWide[rs]), uint8(Num4x4BlocksHigh[rs])
	}
}

func b2u(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

func (t *tile) resetBlockContext(bw4, bh4 int) {
	b := &t.b
	planes := 1
	if b.hasChroma {
		planes = 3
	}
	for plane := 0; plane < planes; plane++ {
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = t.subX, t.subY
		}
		for i := b.c >> subX; i < (b.c+bw4)>>subX; i++ {
			t.aboveLevel[plane][i] = 0
			t.aboveDc[plane][i] = 0
		}
		for i := b.r >> subY; i < (b.r+bh4)>>subY; i++ {
			t.leftLevel[plane][i] = 0
			t.leftDc[plane][i] = 0
		}
	}
}

// segFeatureActive is seg_feature_active (5.11.14).
func (t *tile) segFeatureActive(f int) bool {
	return t.fh.Seg.Enabled && t.fh.Seg.FeatureEnabled[t.b.segID][f]
}

func (t *tile) intraFrameModeInfo() {
	b := &t.b
	fh := t.fh
	b.skip = false
	if fh.Seg.SegIDPreSkip {
		t.intraSegmentID()
	}
	t.readSkip()
	if !fh.Seg.SegIDPreSkip {
		t.intraSegmentID()
	}
	t.readCdef()
	t.readDeltaQIndex()
	t.readDeltaLF()
	t.readDeltas = false

	if fh.AllowIntrabc {
		b.useIntrabc = t.d.Symbol(t.cdf.Intrabc[:]) != 0
	}
	if b.useIntrabc {
		b.isInter = true
		b.yMode, b.uvMode = DC_PRED, DC_PRED
		b.motionMode = motionSimple
		b.compoundType = compoundAverage
		b.interp = [2]int{header.Bilinear, header.Bilinear}
		t.findMvStack(false)
		t.assignMv(false)
		return
	}
	aboveMode, leftMode := DC_PRED, DC_PRED
	if b.availU {
		aboveMode = int(t.cell(b.r-1, b.c).yMode)
	}
	if b.availL {
		leftMode = int(t.cell(b.r, b.c-1).yMode)
	}
	b.yMode = t.d.Symbol(t.cdf.IntraFrameYMode[IntraModeContext[aboveMode]][IntraModeContext[leftMode]][:])
	t.intraModeRest()
}

// intraModeRest is what intra_frame_mode_info and intra_block_mode_info share
// after the luma mode: the angles, the chroma mode, the palette and the filter
// intra mode.
func (t *tile) intraModeRest() {
	b := &t.b
	b.angleDeltaY = t.intraAngleInfo(b.yMode)
	if b.hasChroma {
		t.readUVMode()
		if b.uvMode == UV_CFL_PRED {
			t.readCflAlphas()
		}
		b.angleDeltaUV = t.intraAngleInfo(b.uvMode)
	}
	if b.size >= BLOCK_8X8 && blockWidth(b.size) <= 64 && blockHeight(b.size) <= 64 && t.fh.AllowScreenContentTools {
		t.paletteModeInfo()
	}
	t.filterIntraModeInfo()
}

func (t *tile) intraSegmentID() {
	b := &t.b
	if !t.fh.Seg.Enabled {
		b.segID = 0
	} else {
		t.readSegmentID()
	}
	b.lossless = t.fh.LosslessArray[b.segID&7]
}

func (t *tile) readSegmentID() {
	b := &t.b
	prevUL, prevU, prevL := -1, -1, -1
	if b.availU && b.availL {
		prevUL = int(t.cell(b.r-1, b.c-1).segID)
	}
	if b.availU {
		prevU = int(t.cell(b.r-1, b.c).segID)
	}
	if b.availL {
		prevL = int(t.cell(b.r, b.c-1).segID)
	}
	var pred int
	switch {
	case prevU == -1:
		pred = max(prevL, 0)
	case prevL == -1:
		pred = prevU
	case prevUL == prevU:
		pred = prevU
	default:
		pred = prevL
	}
	if b.skip {
		b.segID = pred
		return
	}
	ctx := 0
	switch {
	case prevUL < 0:
		ctx = 0
	case prevUL == prevU && prevUL == prevL:
		ctx = 2
	case prevUL == prevU || prevUL == prevL || prevU == prevL:
		ctx = 1
	}
	v := t.d.Symbol(t.cdf.SegmentId[ctx][:])
	id := negDeinterleave(v, pred, t.fh.Seg.LastActiveSegID+1)
	b.segID = min(max(id, 0), t.fh.Seg.LastActiveSegID)
}

// negDeinterleave is neg_deinterleave (5.11.9). The spec's two early returns
// for ref == 0 and ref >= max-1 are the general cases below for every ref in
// [0, max) (TestNegDeinterleaveSpec checks them against a literal copy), so
// they are not repeated here.
func negDeinterleave(diff, ref, mx int) int {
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

func (t *tile) readSkip() {
	b := &t.b
	if t.fh.Seg.SegIDPreSkip && t.segFeatureActive(segLvlSkip) {
		b.skip = true
		return
	}
	ctx := 0
	if b.availU {
		ctx += int(t.cell(b.r-1, b.c).skip)
	}
	if b.availL {
		ctx += int(t.cell(b.r, b.c-1).skip)
	}
	b.skip = t.d.Symbol(t.cdf.Skip[ctx][:]) != 0
}

// cdefInfo returns the frame's side information, or nil outside a frame.
func (t *tile) cdefInfo() *postfilter.Info {
	if t.f == nil {
		return nil
	}
	return t.f.info
}

func (t *tile) readCdef() {
	b := &t.b
	if b.skip || t.fh.CodedLossless || !t.seq.EnableCdef || t.fh.AllowIntrabc {
		return
	}
	r, c := b.r&^15, b.c&^15
	if t.cdefIdx[(r>>4)&1][(c>>4)&1] != -1 {
		return
	}
	v := t.d.Literal(t.fh.Cdef.Bits)
	w4, h4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	for i := r; i < r+h4; i += 16 {
		for j := c; j < c+w4; j += 16 {
			t.cdefIdx[(i>>4)&1][(j>>4)&1] = v
			if in := t.cdefInfo(); in != nil && i < t.miRows && j < t.miCols {
				in.CdefIdx[(i>>4)*in.CdefStride+(j>>4)] = int8(v)
			}
		}
	}
}

// deltaAbs reads the escape-coded magnitude shared by delta_q_abs and
// delta_lf_abs.
func (t *tile) deltaAbs(cdf []uint16, small int) int {
	v := t.d.Symbol(cdf)
	if v == small {
		remBits := t.d.Literal(3) + 1
		v = t.d.Literal(remBits) + (1 << remBits) + 1
	}
	return v
}

func (t *tile) readDeltaQIndex() {
	b := &t.b
	sbSize := BLOCK_64X64
	if t.seq.Use128x128Superblock {
		sbSize = BLOCK_128X128
	}
	if b.size == sbSize && b.skip {
		return
	}
	if !t.readDeltas {
		return
	}
	abs := t.deltaAbs(t.cdf.DeltaQ[:], deltaQSmall)
	if abs != 0 {
		if t.d.Literal(1) != 0 {
			abs = -abs
		}
		t.currentQIdx = min(max(t.currentQIdx+(abs<<t.fh.DeltaQ.Res), 1), 255)
	}
}

func (t *tile) readDeltaLF() {
	b := &t.b
	sbSize := BLOCK_64X64
	if t.seq.Use128x128Superblock {
		sbSize = BLOCK_128X128
	}
	if b.size == sbSize && b.skip {
		return
	}
	if !t.readDeltas || !t.fh.DeltaLF.Present {
		return
	}
	count := 1
	if t.fh.DeltaLF.Multi {
		count = frameLfCount
		if t.numPlanes <= 1 {
			count = frameLfCount - 2
		}
	}
	for i := 0; i < count; i++ {
		cdf := t.cdf.DeltaLf[:]
		if t.fh.DeltaLF.Multi {
			cdf = t.cdf.DeltaLFMulti[i][:]
		}
		abs := t.deltaAbs(cdf, deltaLfSmall)
		if abs != 0 {
			if t.d.Literal(1) != 0 {
				abs = -abs
			}
			t.deltaLF[i] = min(max(t.deltaLF[i]+(abs<<t.fh.DeltaLF.Res), -63), 63)
		}
	}
}

func isDirectional(mode int) bool { return mode >= V_PRED && mode <= D67_PRED }

// intraAngleInfo reads angle_delta_y or angle_delta_uv (5.11.42, 5.11.43).
// It returns AngleDeltaY or AngleDeltaUV: the symbol less MAX_ANGLE_DELTA.
func (t *tile) intraAngleInfo(mode int) int {
	if t.b.size >= BLOCK_8X8 && isDirectional(mode) {
		return t.d.Symbol(t.cdf.AngleDelta[mode-V_PRED][:]) - maxAngleDelta
	}
	return 0
}

// planeResidualSize is get_plane_residual_size.
func (t *tile) planeResidualSize(size, plane int) int {
	if plane == 0 {
		return size
	}
	return SubsampledSize[size][t.subX][t.subY]
}

func (t *tile) readUVMode() {
	b := &t.b
	cflAllowed := false
	if b.lossless && t.planeResidualSize(b.size, 1) == BLOCK_4X4 {
		cflAllowed = true
	} else if !b.lossless && max(blockWidth(b.size), blockHeight(b.size)) <= 32 {
		cflAllowed = true
	}
	if cflAllowed {
		b.uvMode = t.d.Symbol(t.cdf.UvModeCflAllowed[b.yMode][:])
	} else {
		b.uvMode = t.d.Symbol(t.cdf.UvModeCflNotAllowed[b.yMode][:])
	}
}

func (t *tile) readCflAlphas() {
	signs := t.d.Symbol(t.cdf.CflSign[:])
	signU, signV := (signs+1)/3, (signs+1)%3
	b := &t.b
	b.cflAlphaU, b.cflAlphaV = 0, 0
	if signU != 0 {
		b.cflAlphaU = 1 + t.d.Symbol(t.cdf.CflAlpha[(signU-1)*3+signV][:])
		if signU == 1 { // CFL_SIGN_NEG
			b.cflAlphaU = -b.cflAlphaU
		}
	}
	if signV != 0 {
		b.cflAlphaV = 1 + t.d.Symbol(t.cdf.CflAlpha[(signV-1)*3+signU][:])
		if signV == 1 {
			b.cflAlphaV = -b.cflAlphaV
		}
	}
}

func (t *tile) filterIntraModeInfo() {
	b := &t.b
	if t.seq.EnableFilterIntra && b.yMode == DC_PRED && b.palSizeY == 0 &&
		max(blockWidth(b.size), blockHeight(b.size)) <= 32 {
		b.useFilterIntra = t.d.Symbol(t.cdf.FilterIntra[b.size][:]) != 0
		if b.useFilterIntra {
			b.filterMode = t.d.Symbol(t.cdf.FilterIntraMode[:])
		}
	}
}

// readBlockTxSize is read_block_tx_size (5.11.16). It stores InterTxSizes in
// the mi cells.
func (t *tile) readBlockTxSize() {
	b := &t.b
	bw4, bh4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	if t.fh.TxMode == header.TxModeSelect && b.size > BLOCK_4X4 && b.isInter && !b.skip && !b.lossless {
		maxTx := MaxTxSizeRect[b.size]
		txW4, txH4 := TxWidth[maxTx]>>2, TxHeight[maxTx]>>2
		for row := b.r; row < b.r+bh4; row += txH4 {
			for col := b.c; col < b.c+bw4; col += txW4 {
				t.readVarTxSize(row, col, maxTx, 0)
			}
		}
		return
	}
	t.readTxSize(!b.skip || !b.isInter)
	t.fillTxSize(b.r, b.c, bw4, bh4, b.txSize)
}

// fillTxSize sets InterTxSizes over w4 x h4 mi units.
func (t *tile) fillTxSize(row, col, w4, h4, txSz int) {
	for i := 0; i < h4 && row+i < t.r1+16; i++ {
		for j := 0; j < w4 && col+j < t.c1+16; j++ {
			t.cell(row+i, col+j).txSize = uint8(txSz)
		}
	}
}

// readTxSize is read_tx_size (5.11.15).
func (t *tile) readTxSize(allowSelect bool) {
	b := &t.b
	if b.lossless {
		b.txSize = TX_4X4
		return
	}
	maxRect := MaxTxSizeRect[b.size]
	b.txSize = maxRect
	if b.size > BLOCK_4X4 && allowSelect && t.fh.TxMode == header.TxModeSelect {
		depth := t.d.Symbol(t.txDepthCdf(maxRect))
		for i := 0; i < depth; i++ {
			b.txSize = SplitTxSize[b.txSize]
		}
	}
}

// readVarTxSize is read_var_tx_size (5.11.17).
func (t *tile) readVarTxSize(row, col, txSz, depth int) {
	if row >= t.miRows || col >= t.miCols {
		return
	}
	split := false
	if txSz != TX_4X4 && depth != maxVarTxDepth {
		split = t.d.Symbol(t.cdf.TxfmSplit[t.txfmSplitCtx(row, col, txSz)][:]) != 0
	}
	w4, h4 := TxWidth[txSz]>>2, TxHeight[txSz]>>2
	if !split {
		t.fillTxSize(row, col, w4, h4, txSz)
		t.b.txSize = txSz
		return
	}
	sub := SplitTxSize[txSz]
	stepW, stepH := TxWidth[sub]>>2, TxHeight[sub]>>2
	for i := 0; i < h4; i += stepH {
		for j := 0; j < w4; j += stepW {
			t.readVarTxSize(row+i, col+j, sub, depth+1)
		}
	}
}

// aboveTxWidth is get_above_tx_width (the txfm_split context, 8.3.2).
func (t *tile) aboveTxWidth(row, col int) int {
	b := &t.b
	if row == b.r {
		if !b.availU {
			return 64
		}
		if c := t.cell(row-1, col); c.skip != 0 && c.isInter {
			return blockWidth(int(c.miSize))
		}
	}
	return TxWidth[t.cell(row-1, col).txSize]
}

// leftTxHeight is get_left_tx_height.
func (t *tile) leftTxHeight(row, col int) int {
	b := &t.b
	if col == b.c {
		if !b.availL {
			return 64
		}
		if c := t.cell(row, col-1); c.skip != 0 && c.isInter {
			return blockHeight(int(c.miSize))
		}
	}
	return TxHeight[t.cell(row, col-1).txSize]
}

func (t *tile) txfmSplitCtx(row, col, txSz int) int {
	b := &t.b
	above := b2i(t.aboveTxWidth(row, col) < TxWidth[txSz])
	left := b2i(t.leftTxHeight(row, col) < TxHeight[txSz])
	size := min(64, max(blockWidth(b.size), blockHeight(b.size)))
	maxTxSz := findTxSize(size, size)
	return b2i(TxSizeSqrUp[txSz] != maxTxSz)*3 + (TX_64X64-maxTxSz)*6 + above + left
}

func (t *tile) txDepthCdf(maxRect int) []uint16 {
	b := &t.b
	maxW, maxH := TxWidth[maxRect], TxHeight[maxRect]
	aboveW, leftH := 0, 0
	if b.availU {
		if c := t.cell(b.r-1, b.c); c.isInter {
			aboveW = blockWidth(int(c.miSize))
		} else {
			aboveW = t.aboveTxWidth(b.r, b.c)
		}
	}
	if b.availL {
		if c := t.cell(b.r, b.c-1); c.isInter {
			leftH = blockHeight(int(c.miSize))
		} else {
			leftH = t.leftTxHeight(b.r, b.c)
		}
	}
	ctx := 0
	if aboveW >= maxW {
		ctx++
	}
	if leftH >= maxH {
		ctx++
	}
	switch MaxTxDepth[b.size] {
	case 4:
		return t.cdf.Tx64x64[ctx][:]
	case 3:
		return t.cdf.Tx32x32[ctx][:]
	case 2:
		return t.cdf.Tx16x16[ctx][:]
	}
	return t.cdf.Tx8x8[ctx][:]
}
