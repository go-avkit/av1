package block

import "github.com/go-avkit/av1/header"

// getTxSize is get_tx_size (5.11.37).
func (t *tile) getTxSize(plane, txSz int) int {
	if plane == 0 {
		return txSz
	}
	uv := MaxTxSizeRect[t.planeResidualSize(t.b.size, plane)]
	if TxWidth[uv] == 64 || TxHeight[uv] == 64 {
		if TxWidth[uv] == 16 {
			return TX_16X32
		}
		if TxHeight[uv] == 16 {
			return TX_32X16
		}
		return TX_32X32
	}
	return uv
}

// residual is residual (5.11.34) for intra blocks: only the coefficients are
// parsed, nothing is predicted or reconstructed.
func (t *tile) residual() error {
	b := &t.b
	widthChunks := max(1, blockWidth(b.size)>>6)
	heightChunks := max(1, blockHeight(b.size)>>6)
	miSizeChunk := b.size
	if widthChunks > 1 || heightChunks > 1 {
		miSizeChunk = BLOCK_64X64
	}
	planes := 1
	if b.hasChroma {
		planes = 3
	}
	for chunkY := 0; chunkY < heightChunks; chunkY++ {
		for chunkX := 0; chunkX < widthChunks; chunkX++ {
			for plane := 0; plane < planes; plane++ {
				txSz := TX_4X4
				if !b.lossless {
					txSz = t.getTxSize(plane, b.txSize)
				}
				stepX, stepY := TxWidth[txSz]>>2, TxHeight[txSz]>>2
				planeSz := t.planeResidualSize(miSizeChunk, plane)
				num4x4W, num4x4H := Num4x4BlocksWide[planeSz], Num4x4BlocksHigh[planeSz]
				subX, subY := 0, 0
				if plane > 0 {
					subX, subY = t.subX, t.subY
				}
				baseX, baseY := (b.c>>subX)*4, (b.r>>subY)*4
				if b.isInter && !b.lossless && plane == 0 {
					if err := t.transformTree((b.c+chunkX<<4)*4, (b.r+chunkY<<4)*4, num4x4W*4, num4x4H*4); err != nil {
						return err
					}
					continue
				}
				for y := 0; y < num4x4H; y += stepY {
					for x := 0; x < num4x4W; x += stepX {
						if err := t.transformBlock(plane, baseX, baseY, txSz,
							x+((chunkX<<4)>>subX), y+((chunkY<<4)>>subY)); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

// txSet is get_tx_set (5.11.48) for an intra block.
func (t *tile) txSet(txSz int) int {
	sqr, sqrUp := TxSizeSqr[txSz], TxSizeSqrUp[txSz]
	if t.b.isInter {
		switch {
		case sqrUp > TX_32X32:
			return txSetDctOnly
		case t.fh.ReducedTxSet || sqrUp == TX_32X32:
			return txSetInter3
		case sqr == TX_16X16:
			return txSetInter2
		}
		return txSetInter1
	}
	switch {
	case sqrUp > TX_32X32, sqrUp == TX_32X32:
		return 0
	case t.fh.ReducedTxSet, sqr == TX_16X16:
		return 2
	}
	return 1
}

// qIndex is get_qindex(1, segmentID) (7.12.2).
func (t *tile) qIndex(segID int) int {
	if t.fh.Seg.FeatureEnabled[segID&7][header.SegLvlAltQ] {
		return min(max(t.fh.Quant.BaseQIdx+t.fh.Seg.FeatureData[segID&7][header.SegLvlAltQ], 0), 255)
	}
	return t.fh.Quant.BaseQIdx
}

// transformType is transform_type (5.11.47) for an intra block.
func (t *tile) transformType(x4, y4, txSz int) {
	b := &t.b
	set := t.txSet(txSz)
	q := t.fh.Quant.BaseQIdx
	if t.fh.Seg.Enabled {
		q = t.qIndex(b.segID)
	}
	txType := DCT_DCT
	if set > 0 && q > 0 && b.isInter {
		sqr := TxSizeSqr[txSz]
		switch set {
		case txSetInter1:
			txType = int(TxTypeInterInvSet1[t.d.Symbol(t.cdf.InterTxTypeSet1[sqr][:])])
		case txSetInter2:
			txType = int(TxTypeInterInvSet2[t.d.Symbol(t.cdf.InterTxTypeSet2[:])])
		default:
			txType = int(TxTypeInterInvSet3[t.d.Symbol(t.cdf.InterTxTypeSet3[sqr][:])])
		}
	} else if set > 0 && q > 0 {
		intraDir := b.yMode
		if b.useFilterIntra {
			intraDir = FilterIntraModeToIntraDir[b.filterMode]
		}
		sqr := TxSizeSqr[txSz]
		if set == 1 {
			txType = int(TxTypeIntraInvSet1[t.d.Symbol(t.cdf.IntraTxTypeSet1[sqr][intraDir][:])])
		} else {
			txType = int(TxTypeIntraInvSet2[t.d.Symbol(t.cdf.IntraTxTypeSet2[sqr][intraDir][:])])
		}
	}
	t.setTxType(x4, y4, txSz, txType)
}

func (t *tile) setTxType(x4, y4, txSz, txType int) {
	for i := 0; i < TxWidth[txSz]>>2; i++ {
		for j := 0; j < TxHeight[txSz]>>2; j++ {
			t.cell(y4+j, x4+i).txType = uint8(txType)
		}
	}
}

// computeTxType is compute_tx_type (5.11.40) for an intra block.
func (t *tile) computeTxType(plane, txSz, x4, y4 int) int {
	if t.b.lossless || TxSizeSqrUp[txSz] > TX_32X32 {
		return DCT_DCT
	}
	if plane == 0 {
		return int(t.cell(y4, x4).txType)
	}
	if t.b.isInter {
		xx := max(t.b.c, x4<<t.subX)
		yy := max(t.b.r, y4<<t.subY)
		txType := int(t.cell(yy, xx).txType)
		if TxTypeInSetInter[t.txSet(txSz)][txType] == 0 {
			return DCT_DCT
		}
		return txType
	}
	txType := ModeToTxfm[t.b.uvMode]
	if TxTypeInSetIntra[t.txSet(txSz)][txType] == 0 {
		return DCT_DCT
	}
	return txType
}

func txClass(txType int) int {
	switch txType {
	case V_DCT, V_ADST, V_FLIPADST:
		return txClassVert
	case H_DCT, H_ADST, H_FLIPADST:
		return txClassHoriz
	}
	return txClass2D
}

// getScan is get_scan (5.11.41).
func getScan(txSz, txType int) []uint16 {
	switch {
	case txSz == TX_16X64:
		return DefaultScan16x32[:]
	case txSz == TX_64X16:
		return DefaultScan32x16[:]
	case TxSizeSqrUp[txSz] == TX_64X64:
		return DefaultScan32x32[:]
	case txType == IDTX:
		return defaultScan(txSz)
	}
	switch txClass(txType) {
	case txClassVert:
		return mrowScan(txSz)
	case txClassHoriz:
		return mcolScan(txSz)
	}
	return defaultScan(txSz)
}

func mrowScan(txSz int) []uint16 {
	switch txSz {
	case TX_4X4:
		return MrowScan4x4[:]
	case TX_4X8:
		return MrowScan4x8[:]
	case TX_8X4:
		return MrowScan8x4[:]
	case TX_8X8:
		return MrowScan8x8[:]
	case TX_8X16:
		return MrowScan8x16[:]
	case TX_16X8:
		return MrowScan16x8[:]
	case TX_16X16:
		return MrowScan16x16[:]
	case TX_4X16:
		return MrowScan4x16[:]
	}
	return MrowScan16x4[:]
}

func mcolScan(txSz int) []uint16 {
	switch txSz {
	case TX_4X4:
		return McolScan4x4[:]
	case TX_4X8:
		return McolScan4x8[:]
	case TX_8X4:
		return McolScan8x4[:]
	case TX_8X8:
		return McolScan8x8[:]
	case TX_8X16:
		return McolScan8x16[:]
	case TX_16X8:
		return McolScan16x8[:]
	case TX_16X16:
		return McolScan16x16[:]
	case TX_4X16:
		return McolScan4x16[:]
	}
	return McolScan16x4[:]
}

func defaultScan(txSz int) []uint16 {
	switch txSz {
	case TX_4X4:
		return DefaultScan4x4[:]
	case TX_4X8:
		return DefaultScan4x8[:]
	case TX_8X4:
		return DefaultScan8x4[:]
	case TX_8X8:
		return DefaultScan8x8[:]
	case TX_8X16:
		return DefaultScan8x16[:]
	case TX_16X8:
		return DefaultScan16x8[:]
	case TX_16X16:
		return DefaultScan16x16[:]
	case TX_16X32:
		return DefaultScan16x32[:]
	case TX_32X16:
		return DefaultScan32x16[:]
	case TX_4X16:
		return DefaultScan4x16[:]
	case TX_16X4:
		return DefaultScan16x4[:]
	case TX_8X32:
		return DefaultScan8x32[:]
	case TX_32X8:
		return DefaultScan32x8[:]
	}
	return DefaultScan32x32[:]
}

// allZeroCtx is the context of all_zero (8.3.2).
func (t *tile) allZeroCtx(plane, txSz, x4, y4, w4, h4 int) int {
	maxX4, maxY4 := t.miCols, t.miRows
	if plane > 0 {
		maxX4 >>= t.subX
		maxY4 >>= t.subY
	}
	w, h := TxWidth[txSz], TxHeight[txSz]
	bsize := t.planeResidualSize(t.b.size, plane)
	bw, bh := blockWidth(bsize), blockHeight(bsize)
	if plane == 0 {
		top, left := 0, 0
		for k := 0; k < w4; k++ {
			if x4+k < maxX4 {
				top = max(top, int(t.aboveLevel[plane][x4+k]))
			}
		}
		for k := 0; k < h4; k++ {
			if y4+k < maxY4 {
				left = max(left, int(t.leftLevel[plane][y4+k]))
			}
		}
		switch {
		case bw == w && bh == h:
			return 0
		case top == 0 && left == 0:
			return 1
		case top == 0 || left == 0:
			if max(top, left) > 3 {
				return 3
			}
			return 2
		case max(top, left) <= 3:
			return 4
		case min(top, left) <= 3:
			return 5
		}
		return 6
	}
	above, left := 0, 0
	for i := 0; i < w4; i++ {
		if x4+i < maxX4 {
			above |= int(t.aboveLevel[plane][x4+i]) | int(t.aboveDc[plane][x4+i])
		}
	}
	for i := 0; i < h4; i++ {
		if y4+i < maxY4 {
			left |= int(t.leftLevel[plane][y4+i]) | int(t.leftDc[plane][y4+i])
		}
	}
	ctx := 7
	if above != 0 {
		ctx++
	}
	if left != 0 {
		ctx++
	}
	if bw*bh > w*h {
		ctx += 3
	}
	return ctx
}

func (t *tile) dcSignCtx(plane, x4, y4, w4, h4 int) int {
	maxX4, maxY4 := t.miCols, t.miRows
	if plane > 0 {
		maxX4 >>= t.subX
		maxY4 >>= t.subY
	}
	dcSign := 0
	count := func(s uint8) {
		switch s {
		case 1:
			dcSign--
		case 2:
			dcSign++
		}
	}
	for k := 0; k < w4; k++ {
		if x4+k < maxX4 {
			count(t.aboveDc[plane][x4+k])
		}
	}
	for k := 0; k < h4; k++ {
		if y4+k < maxY4 {
			count(t.leftDc[plane][y4+k])
		}
	}
	switch {
	case dcSign < 0:
		return 1
	case dcSign > 0:
		return 2
	}
	return 0
}

// abs32 is |v|. The decode path reads the levels from the level map, which
// holds magnitudes; the spec-form context oracle in the tests still calls it.
func abs32(v int32) int {
	if v < 0 {
		return int(-v)
	}
	return int(v)
}

// The levels of the coefficients already decoded in the current transform
// block are kept in tile.levels, one byte each (at most
// coeffBaseRange+numBaseLevels+1 = 15 before the Golomb extension), with
// stride 1<<bwl + levelPad. levelPad zero columns on the right and zero rows
// below hold every neighbour that falls outside the block, so the context
// functions read without testing edges.
const (
	levelPad = 4 // the farthest neighbour is 4 columns or 4 rows away
	// levelMapLen holds the largest padded coded area, 36x36 = 1296 bytes
	// (AdjustedTxSize caps a transform at 32x32). It is a power of two so
	// that an index masked with levelMapLen-1 needs no bounds check.
	levelMapLen = 2048
)

// levelMap is the padded level map of one transform block.
type levelMap [levelMapLen]uint8

// levelIndex is the index in a levelMap of coefficient position pos.
func levelIndex(bwl, pos int) int {
	return (pos + pos>>bwl*levelPad) & (levelMapLen - 1)
}

// clearLevels zeroes the padded area of a block of 1<<bwl by height.
func (m *levelMap) clearLevels(bwl, height int) {
	clear(m[:(1<<bwl+levelPad)*(height+levelPad)])
}

// at is the level at i, and at3 the same clamped to 3.
func (m *levelMap) at(i int) int  { return int(m[i&(levelMapLen-1)]) }
func (m *levelMap) at3(i int) int { return min(m.at(i), 3) }

// coeffBaseCtx is get_coeff_base_ctx for a non-last coefficient of the block
// in t.levels. The neighbours are Sig_Ref_Diff_Offset[class].
func (t *tile) coeffBaseCtx(txSz, class, pos int) int {
	adj := AdjustedTxSize[txSz]
	bwl := TxWidthLog2[adj]
	stride := 1<<bwl + levelPad
	m := &t.levels
	i := levelIndex(bwl, pos)
	row := uint(pos) >> bwl
	col := uint(pos) & (1<<bwl - 1)
	mag := m.at3(i+1) + m.at3(i+stride)
	switch class {
	case txClass2D:
		mag += m.at3(i+stride+1) + m.at3(i+2) + m.at3(i+2*stride)
	case txClassHoriz:
		mag += m.at3(i+2) + m.at3(i+3) + m.at3(i+4)
	default:
		mag += m.at3(i+2*stride) + m.at3(i+3*stride) + m.at3(i+4*stride)
	}
	ctx := min((mag+1)>>1, 4)
	if class == txClass2D {
		if row == 0 && col == 0 {
			return 0
		}
		return ctx + CoeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)]
	}
	idx := col
	if class == txClassVert {
		idx = row
	}
	return ctx + CoeffBasePosCtxOffset[min(idx, 2)]
}

// coeffBrCtx is the context of coeff_br (8.3.2). The neighbours are
// Mag_Ref_Offset_With_Tx_Class[class]; the stored levels are already clamped.
func (m *levelMap) coeffBrCtx(class, bwl, pos int) int {
	stride := 1<<bwl + levelPad
	i := levelIndex(bwl, pos)
	row := pos >> bwl
	col := pos & (1<<bwl - 1)
	third := stride + 1
	switch class {
	case txClassHoriz:
		third = 2
	case txClassVert:
		third = 2 * stride
	}
	mag := min((m.at(i+1)+m.at(i+stride)+m.at(i+third)+1)>>1, 6)
	switch {
	case pos == 0:
		return mag
	case class == txClass2D:
		if row < 2 && col < 2 {
			return mag + 7
		}
		return mag + 14
	case class == txClassHoriz:
		if col == 0 {
			return mag + 7
		}
		return mag + 14
	}
	if row == 0 {
		return mag + 7
	}
	return mag + 14
}

func (t *tile) coeffBaseEobCtx(txSz, c int) int {
	adj := AdjustedTxSize[txSz]
	bwl := TxWidthLog2[adj]
	height := TxHeight[adj]
	switch {
	case c == 0:
		return 0
	case c <= (height<<bwl)/8:
		return 1
	case c <= (height<<bwl)/4:
		return 2
	}
	return 3
}

// coeffs is coeffs (5.11.39).
func (t *tile) coeffs(plane, startX, startY, txSz int) error {
	x4, y4 := startX>>2, startY>>2
	w4, h4 := TxWidth[txSz]>>2, TxHeight[txSz]>>2
	txSzCtx := (TxSizeSqr[txSz] + TxSizeSqrUp[txSz] + 1) >> 1
	ptype := 0
	if plane > 0 {
		ptype = 1
	}
	segEob := min(1024, TxWidth[txSz]*TxHeight[txSz])
	if txSz == TX_16X64 || txSz == TX_64X16 {
		segEob = 512
	}
	eob, culLevel, dcCategory := 0, 0, 0
	planeTxType := DCT_DCT
	allZero := t.d.Symbol2(&t.cdf.TxbSkip[txSzCtx][t.allZeroCtx(plane, txSz, x4, y4, w4, h4)]) != 0
	if allZero {
		if plane == 0 {
			t.setTxType(x4, y4, txSz, DCT_DCT)
		}
	} else {
		if plane == 0 {
			t.transformType(x4, y4, txSz)
		}
		txType := t.computeTxType(plane, txSz, x4, y4)
		planeTxType = txType
		class := txClass(txType)
		scan := getScan(txSz, txType)
		ctx := 1
		if class == txClass2D {
			ctx = 0
		}
		var eobPt int
		switch eobMultisize := min(TxWidthLog2[txSz], 5) + min(TxHeightLog2[txSz], 5) - 4; eobMultisize {
		case 0:
			eobPt = t.d.Symbol(t.cdf.EobPt16[ptype][ctx][:]) + 1
		case 1:
			eobPt = t.d.Symbol(t.cdf.EobPt32[ptype][ctx][:]) + 1
		case 2:
			eobPt = t.d.Symbol(t.cdf.EobPt64[ptype][ctx][:]) + 1
		case 3:
			eobPt = t.d.Symbol(t.cdf.EobPt128[ptype][ctx][:]) + 1
		case 4:
			eobPt = t.d.Symbol(t.cdf.EobPt256[ptype][ctx][:]) + 1
		case 5:
			eobPt = t.d.Symbol(t.cdf.EobPt512[ptype][:]) + 1
		default:
			eobPt = t.d.Symbol(t.cdf.EobPt1024[ptype][:]) + 1
		}
		eob = eobPt
		if eobPt >= 2 {
			eob = (1 << (eobPt - 2)) + 1
		}
		if eobShift := max(-1, eobPt-3); eobShift >= 0 {
			if t.d.Symbol2(&t.cdf.EobExtra[txSzCtx][ptype][eobPt-3]) != 0 {
				eob += 1 << eobShift
			}
			for i := 1; i < max(0, eobPt-2); i++ {
				bit := t.d.Bit()
				t.d.Refill()
				if bit != 0 {
					eob += 1 << (max(0, eobPt-2) - 1 - i)
				}
			}
		}
		// eob <= segEob holds by construction: the symbol count of the EobPt
		// cdf chosen above bounds eob by 2^(N-1) (TestEobBound).
		// quant is only written here, by the sign pass: positions past eob
		// must read as zero in reconstruct.
		clear(t.quant[:segEob])
		adj := AdjustedTxSize[txSz]
		bwl := TxWidthLog2[adj]
		lv := &t.levels
		lv.clearLevels(bwl, TxHeight[adj])
		for c := eob - 1; c >= 0; c-- {
			pos := int(scan[c])
			var level int
			if c == eob-1 {
				level = t.d.Symbol3(&t.cdf.CoeffBaseEob[txSzCtx][ptype][t.coeffBaseEobCtx(txSz, c)]) + 1
			} else {
				level = t.d.Symbol4(&t.cdf.CoeffBase[txSzCtx][ptype][t.coeffBaseCtx(txSz, class, pos)])
			}
			if level > numBaseLevels {
				for idx := 0; idx < coeffBaseRange/(brCdfSize-1); idx++ {
					br := t.d.Symbol4(&t.cdf.CoeffBr[min(txSzCtx, 3)][ptype][lv.coeffBrCtx(class, bwl, pos)])
					level += br
					if br < brCdfSize-1 {
						break
					}
				}
			}
			lv[levelIndex(bwl, pos)] = uint8(level)
		}
		for c := 0; c < eob; c++ {
			pos := int(scan[c])
			sign := 0
			q := lv.at(levelIndex(bwl, pos))
			if q != 0 {
				if c == 0 {
					sign = t.d.Symbol2(&t.cdf.DcSign[ptype][t.dcSignCtx(plane, x4, y4, w4, h4)])
				} else {
					sign = t.d.Bit()
					t.d.Refill()
				}
			}
			if q > numBaseLevels+coeffBaseRange {
				x, err := t.d.Golomb()
				if err != nil {
					return err
				}
				q = x + coeffBaseRange + numBaseLevels
			}
			if pos == 0 && q > 0 {
				dcCategory = 2
				if sign != 0 {
					dcCategory = 1
				}
			}
			q &= 0xFFFFF
			culLevel += q
			if sign != 0 {
				q = -q
			}
			t.quant[pos] = int32(q)
		}
		culLevel = min(63, culLevel)
	}
	for i := 0; i < w4; i++ {
		t.aboveLevel[plane][x4+i] = uint8(culLevel)
		t.aboveDc[plane][x4+i] = uint8(dcCategory)
	}
	for i := 0; i < h4; i++ {
		t.leftLevel[plane][y4+i] = uint8(culLevel)
		t.leftDc[plane][y4+i] = uint8(dcCategory)
	}
	t.eob, t.planeTxType = eob, planeTxType
	return nil
}

// transformTree is transform_tree (5.11.36).
func (t *tile) transformTree(startX, startY, w, h int) error {
	// A start outside the frame reads the scratch cell and ends in
	// transformBlock, which holds the frame bound.
	lumaTx := int(t.cell(startY>>2, startX>>2).txSize)
	if w <= TxWidth[lumaTx] && h <= TxHeight[lumaTx] {
		return t.transformBlock(0, startX, startY, findTxSize(w, h), 0, 0)
	}
	var err error
	switch {
	case w > h:
		if err = t.transformTree(startX, startY, w/2, h); err == nil {
			err = t.transformTree(startX+w/2, startY, w/2, h)
		}
	case w < h:
		if err = t.transformTree(startX, startY, w, h/2); err == nil {
			err = t.transformTree(startX, startY+h/2, w, h/2)
		}
	default:
		for _, o := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			if err = t.transformTree(startX+o[0]*w/2, startY+o[1]*h/2, w/2, h/2); err != nil {
				break
			}
		}
	}
	return err
}
