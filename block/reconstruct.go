package block

import (
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/recon"
)

const (
	// maxAngleDelta is MAX_ANGLE_DELTA.
	maxAngleDelta = 3
	// blockDecodedDim holds BlockDecoded[-1..sbSize4+1] on each axis.
	blockDecodedDim = 35
)

// clearBlockDecoded is clear_block_decoded_flags (5.11.3).
func (t *tile) clearBlockDecoded(r, c, sbSize4 int) {
	for plane := 0; plane < t.numPlanes; plane++ {
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = t.subX, t.subY
		}
		sbWidth4, sbHeight4 := (t.c1-c)>>subX, (t.r1-r)>>subY
		bd := &t.blockDecoded[plane]
		for y := -1; y <= sbSize4>>subY; y++ {
			for x := -1; x <= sbSize4>>subX; x++ {
				bd[y+1][x+1] = (y < 0 && x < sbWidth4) || (x < 0 && y < sbHeight4)
			}
		}
		bd[(sbSize4>>subY)+1][0] = false
	}
}

// isSmooth is is_smooth (7.11.2.8).
func (t *tile) isSmooth(row, col, plane int) bool {
	m := t.cell(row, col)
	mode := int(m.yMode)
	if plane > 0 {
		if m.refFrame[0] > header.IntraFrame {
			return false
		}
		mode = int(m.uvMode)
	}
	return mode == SMOOTH_PRED || mode == SMOOTH_V_PRED || mode == SMOOTH_H_PRED
}

// filterType is get_filter_type (7.11.2.8).
func (t *tile) filterType(plane int) int {
	b := &t.b
	availU, availL := b.availU, b.availL
	if plane > 0 {
		availU, availL = b.availUChroma, b.availLChroma
	}
	if availU {
		r, c := b.r-1, b.c
		if plane > 0 {
			if t.subX != 0 && b.c&1 == 0 {
				c++
			}
			if t.subY != 0 && b.r&1 != 0 {
				r--
			}
		}
		if t.isSmooth(r, c, plane) {
			return 1
		}
	}
	if availL {
		r, c := b.r, b.c-1
		if plane > 0 {
			if t.subX != 0 && b.c&1 != 0 {
				c--
			}
			if t.subY != 0 && b.r&1 == 0 {
				r++
			}
		}
		if t.isSmooth(r, c, plane) {
			return 1
		}
	}
	return 0
}

// predictIntrabc is compute_prediction (5.11.33) for an intra block copy
// block. Its RefFrame[0] is INTRA_FRAME, so someUseIntra is always set: each
// plane is predicted in one piece, with the motion vector of this block.
func (t *tile) predictIntrabc() {
	b, f := &t.b, t.f
	if f == nil {
		return
	}
	planes := 1
	if b.hasChroma {
		planes = 3
	}
	for plane := 0; plane < planes && plane < t.numPlanes; plane++ {
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = t.subX, t.subY
		}
		planeSz := t.planeResidualSize(b.size, plane)
		w, h := Num4x4BlocksWide[planeSz]*4, Num4x4BlocksHigh[planeSz]*4
		x, y := (b.c>>subX)*4, (b.r>>subY)*4
		stride := f.pstride[plane]
		recon.PredictBlockCopy(f.planes[plane], stride, recon.BlockCopyParams{
			X: x, Y: y, W: w, H: h,
			MvRow: int(b.mv[0][0]), MvCol: int(b.mv[0][1]),
			SubX: subX, SubY: subY,
			LastX: ((t.miCols*4 + subX) >> subX) - 1, LastY: ((t.miRows*4 + subY) >> subY) - 1,
			OutW: min(w, stride-x), OutH: min(h, f.pheight[plane]-y),
			BitDepth: t.bitDepth,
		}, t.ibc[:])
	}
}

// transformBlock is transform_block (5.11.35): prediction, coefficients and
// reconstruction of one transform block. Inter prediction is not done yet;
// intra block copy is predicted by predictIntrabc.
func (t *tile) transformBlock(plane, baseX, baseY, txSz, x, y int) error {
	startX, startY := baseX+4*x, baseY+4*y
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = t.subX, t.subY
	}
	row, col := (startY<<subY)>>2, (startX<<subX)>>2
	sbMask := 15
	if t.seq.Use128x128Superblock {
		sbMask = 31
	}
	sbRow, sbCol := row&sbMask, col&sbMask
	stepX, stepY := TxWidth[txSz]>>2, TxHeight[txSz]>>2
	maxX, maxY := (t.miCols*4)>>subX, (t.miRows*4)>>subY
	if startX >= maxX || startY >= maxY {
		return nil
	}
	b := &t.b
	for i := 0; i < stepY; i++ {
		for j := 0; j < stepX; j++ {
			if lr, lc := (row>>subY)+i, (col>>subX)+j; lr < t.miRows && lc < t.miCols {
				t.f.info.TxSize[plane][lr*t.miCols+lc] = uint8(txSz)
			}
		}
	}
	pix, stride := t.f.planes[plane], t.f.pstride[plane]
	if !b.isInter {
		if (plane == 0 && b.palSizeY > 0) || (plane != 0 && b.palSizeUV > 0) {
			pal, cmap := b.palY[:], &t.colorMap[0]
			switch {
			case plane == 1:
				pal, cmap = b.palU[:], &t.colorMap[1]
			case plane == 2:
				pal, cmap = b.palV[:], &t.colorMap[1]
			}
			recon.PredictPalette(pix, stride, startX, startY, x, y, txSz, pal, cmap[:], mapStride)
		} else {
			isCfl := plane > 0 && b.uvMode == UV_CFL_PRED
			mode, delta := b.yMode, b.angleDeltaY
			if plane > 0 {
				mode, delta = b.uvMode, b.angleDeltaUV
				if isCfl {
					mode = DC_PRED
				}
			}
			haveLeft, haveAbove := b.availL, b.availU
			if plane > 0 {
				haveLeft, haveAbove = b.availLChroma, b.availUChroma
			}
			bd := &t.blockDecoded[plane]
			recon.PredictIntra(pix, stride, recon.IntraParams{
				X: startX, Y: startY,
				Log2W: TxWidthLog2[txSz], Log2H: TxHeightLog2[txSz],
				MaxX: maxX - 1, MaxY: maxY - 1,
				Mode: mode, AngleDelta: delta,
				UseFilterIntra:   plane == 0 && b.useFilterIntra,
				FilterIntraMode:  b.filterMode,
				EnableEdgeFilter: t.seq.EnableIntraEdgeFilter,
				FilterType:       t.filterType(plane),
				HaveLeft:         haveLeft || x > 0,
				HaveAbove:        haveAbove || y > 0,
				HaveAboveRight:   bd[(sbRow>>subY)-1+1][(sbCol>>subX)+stepX+1],
				HaveBelowLeft:    bd[(sbRow>>subY)+stepY+1][(sbCol>>subX)-1+1],
				BitDepth:         t.bitDepth,
			})
			if isCfl {
				alpha := b.cflAlphaU
				if plane == 2 {
					alpha = b.cflAlphaV
				}
				recon.PredictCfl(pix, stride, t.f.planes[0], t.f.pstride[0], recon.CflParams{
					StartX: startX, StartY: startY, TxSz: txSz,
					SubX: t.subX, SubY: t.subY, Alpha: alpha,
					MaxLumaW: t.maxLumaW, MaxLumaH: t.maxLumaH, BitDepth: t.bitDepth,
				})
			}
		}
		if plane == 0 {
			t.maxLumaW, t.maxLumaH = startX+stepX*4, startY+stepY*4
		}
	}
	if !b.skip {
		if err := t.coeffs(plane, startX, startY, txSz); err != nil {
			return err
		}
		if t.eob > 0 {
			t.reconstruct(plane, startX, startY, txSz)
		}
	}
	bd := &t.blockDecoded[plane]
	for i := 0; i < stepY; i++ {
		for j := 0; j < stepX; j++ {
			bd[(sbRow>>subY)+i+1][(sbCol>>subX)+j+1] = true
		}
	}
	return nil
}

// qIndexCur is get_qindex(0, segment_id) (7.12.2).
func (t *tile) qIndexCur(segID int) int {
	fh := t.fh
	if fh.Seg.Enabled && fh.Seg.FeatureEnabled[segID&7][header.SegLvlAltQ] {
		q := fh.Quant.BaseQIdx + fh.Seg.FeatureData[segID&7][header.SegLvlAltQ]
		if fh.DeltaQ.Present {
			q = t.currentQIdx + fh.Seg.FeatureData[segID&7][header.SegLvlAltQ]
		}
		return min(max(q, 0), 255)
	}
	if fh.DeltaQ.Present {
		return t.currentQIdx
	}
	return fh.Quant.BaseQIdx
}

// reconstruct is the reconstruct process (7.12.3).
func (t *tile) reconstruct(plane, startX, startY, txSz int) {
	q, qm := &t.fh.Quant, t.b.segID&7
	qidx := t.qIndexCur(t.b.segID)
	var dcQ, acQ int32
	switch plane {
	case 0:
		dcQ, acQ = recon.DcQ(t.bitDepth, qidx+q.DeltaQYDc), recon.AcQ(t.bitDepth, qidx)
	case 1:
		dcQ, acQ = recon.DcQ(t.bitDepth, qidx+q.DeltaQUDc), recon.AcQ(t.bitDepth, qidx+q.DeltaQUAc)
	default:
		dcQ, acQ = recon.DcQ(t.bitDepth, qidx+q.DeltaQVDc), recon.AcQ(t.bitDepth, qidx+q.DeltaQVAc)
	}
	level := recon.NoQM
	if q.UsingQMatrix {
		level = t.fh.SegQMLevel[plane][qm]
	}
	recon.Dequant(t.dq[:], t.quant[:], txSz, t.planeTxType, dcQ, acQ, level, plane > 0, t.bitDepth)
	recon.Inverse2D(t.res[:], t.dq[:], txSz, t.planeTxType, t.b.lossless, t.bitDepth)
	pix, stride := t.f.planes[plane], t.f.pstride[plane]
	recon.AddResidual(pix[startY*stride+startX:], stride, t.res[:], txSz, t.planeTxType, t.bitDepth)
}
