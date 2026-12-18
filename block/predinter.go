package block

import (
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/recon"
)

// maskStride is the row stride of interScratch.mask: a luma block is at most
// 128 samples wide.
const maskStride = 128

// interScratch holds the arrays of the inter prediction processes of one tile.
type interScratch struct {
	preds [2][128 * 128]int32
	inter [(2*128 + 16) * 128]int32
	obmc  [64 * 64]int32
	mask  [maskStride * 128]uint8
}

// rounding is the rounding variables derivation process (7.11.3.2).
func (t *tile) rounding(isCompound bool) (r0, r1, post uint) {
	r0, r1 = 3, 11
	if isCompound {
		r1 = 7
	}
	if t.bitDepth == 12 {
		r0 += 2
		if !isCompound {
			r1 -= 2
		}
	}
	return r0, r1, 2*recon.FilterBits - (r0 + r1)
}

// refPlane returns the reference samples of plane for the reference named
// refFrame (LAST_FRAME..ALTREF_FRAME).
func (t *tile) refPlane(refFrame, plane int) recon.RefPlane {
	fs := t.f.refs[refFrame-header.LastFrame]
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = t.subX, t.subY
	}
	return recon.RefPlane{
		Pix: fs.Pix[plane], Stride: fs.Stride[plane],
		LastX: ((fs.UpscaledWidth + subX) >> subX) - 1,
		LastY: ((fs.FrameHeight + subY) >> subY) - 1,
	}
}

// scaleMv is the motion vector scaling process (7.11.3.3).
func (t *tile) scaleMv(plane, refFrame, x, y int, mv Mv) (startX, startY, stepX, stepY int) {
	fs := t.f.refs[refFrame-header.LastFrame]
	fh := t.fh
	xScale := ((fs.UpscaledWidth << refScaleShift) + fh.FrameWidth/2) / fh.FrameWidth
	yScale := ((fs.FrameHeight << refScaleShift) + fh.FrameHeight/2) / fh.FrameHeight
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = t.subX, t.subY
	}
	const half = 1 << (recon.SubpelBits - 1)
	origX := (x << recon.SubpelBits) + ((2 * int(mv[1])) >> subX) + half
	origY := (y << recon.SubpelBits) + ((2 * int(mv[0])) >> subY) + half
	baseX := int64(origX)*int64(xScale) - half<<refScaleShift
	baseY := int64(origY)*int64(yScale) - half<<refScaleShift
	const off = (1 << (recon.ScaleSubpelBits - recon.SubpelBits)) / 2
	const sh = refScaleShift + recon.SubpelBits - recon.ScaleSubpelBits
	startX = int(round2Signed(baseX, sh)) + off
	startY = int(round2Signed(baseY, sh)) + off
	stepX = int(round2Signed(int64(xScale), refScaleShift-recon.ScaleSubpelBits))
	stepY = int(round2Signed(int64(yScale), refScaleShift-recon.ScaleSubpelBits))
	return
}

// computePrediction is compute_prediction (5.11.33) for an inter block.
func (t *tile) computePrediction() {
	b := &t.b
	if t.is == nil {
		t.is = new(interScratch)
	}
	planes := 1
	if b.hasChroma {
		planes = 3
	}
	sbMask := 15
	if t.seq.Use128x128Superblock {
		sbMask = 31
	}
	sbRow, sbCol := b.r&sbMask, b.c&sbMask
	for plane := 0; plane < planes && plane < t.numPlanes; plane++ {
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = t.subX, t.subY
		}
		planeSz := t.planeResidualSize(b.size, plane)
		num4x4W, num4x4H := Num4x4BlocksWide[planeSz], Num4x4BlocksHigh[planeSz]
		baseX, baseY := (b.c>>subX)*4, (b.r>>subY)*4
		candRow, candCol := (b.r>>subY)<<subY, (b.c>>subX)<<subX
		if b.interintra {
			mode := [4]int{DC_PRED, V_PRED, H_PRED, SMOOTH_PRED}[b.interintraMode&3]
			haveLeft, haveAbove := b.availL, b.availU
			if plane > 0 {
				haveLeft, haveAbove = b.availLChroma, b.availUChroma
			}
			bd := &t.blockDecoded[plane]
			recon.PredictIntra(t.f.planes[plane], t.f.pstride[plane], recon.IntraParams{
				X: baseX, Y: baseY,
				Log2W: 2 + MiWidthLog2[planeSz], Log2H: 2 + MiHeightLog2[planeSz],
				MaxX: ((t.miCols*4)>>subX - 1), MaxY: ((t.miRows*4)>>subY - 1),
				Mode:             mode,
				EnableEdgeFilter: t.seq.EnableIntraEdgeFilter,
				HaveLeft:         haveLeft,
				HaveAbove:        haveAbove,
				HaveAboveRight:   bd[(sbRow>>subY)-1+1][(sbCol>>subX)+num4x4W+1],
				HaveBelowLeft:    bd[(sbRow>>subY)+num4x4H+1][(sbCol>>subX)-1+1],
				BitDepth:         t.bitDepth,
			})
		}
		predW, predH := blockWidth(b.size)>>subX, blockHeight(b.size)>>subY
		someUseIntra := false
		for r := 0; r < num4x4H<<subY; r++ {
			for c := 0; c < num4x4W<<subX; c++ {
				if t.cell(candRow+r, candCol+c).refFrame[0] == header.IntraFrame {
					someUseIntra = true
				}
			}
		}
		if someUseIntra {
			predW, predH = num4x4W*4, num4x4H*4
			candRow, candCol = b.r, b.c
		}
		r := 0
		for y := 0; y < num4x4H*4; y += predH {
			c := 0
			for x := 0; x < num4x4W*4; x += predW {
				t.predictInter(plane, baseX+x, baseY+y, predW, predH, candRow+r, candCol+c)
				c++
			}
			r++
		}
	}
}

// predictInter is the inter prediction process (7.11.3.1).
func (t *tile) predictInter(plane, x, y, w, h, candRow, candCol int) {
	b, s := &t.b, t.is
	cand := t.cell(candRow, candCol)
	isCompound := cand.refFrame[1] > header.IntraFrame
	r0, r1, post := t.rounding(isCompound)
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = t.subX, t.subY
	}
	if plane == 0 && b.motionMode == motionLocalWarp {
		t.warpEstimation()
		if b.localValid {
			b.localValid, _, _, _, _ = recon.SetupShear(&b.localWarp)
		}
	}
	nRefs := 1
	if isCompound {
		nRefs = 2
	}
	globalMode := b.yMode == GLOBALMV || b.yMode == GLOBAL_GLOBALMV
	for refList := 0; refList < nRefs; refList++ {
		refFrame := int(cand.refFrame[refList])
		globalValid := false
		gm := &t.fh.GM.Params[refFrame]
		if globalMode && t.fh.GM.Type[refFrame] > header.Translation {
			globalValid, _, _, _, _ = recon.SetupShear(gm)
		}
		useWarp := 0
		switch {
		case w < 8 || h < 8, t.fh.ForceIntegerMV:
		case b.motionMode == motionLocalWarp && b.localValid:
			useWarp = 1
		case globalMode && t.fh.GM.Type[refFrame] > header.Translation && !t.isScaled(refFrame) && globalValid:
			useWarp = 2
		}
		pred := s.preds[refList][:w*h]
		ref := t.refPlane(refFrame, plane)
		if useWarp != 0 {
			wp := &b.localWarp
			if useWarp == 2 {
				wp = gm
			}
			for i8 := 0; i8 <= (h-1)>>3; i8++ {
				for j8 := 0; j8 <= (w-1)>>3; j8++ {
					recon.BlockWarp(pred, &ref, wp, x, y, i8, j8, w, h, subX, subY, r0, r1, t.bitDepth)
				}
			}
		} else {
			sx, sy, stx, sty := t.scaleMv(plane, refFrame, x, y, cand.mvs[refList])
			recon.BlockInter(pred, s.inter[:], &ref, sx, sy, stx, sty, w, h,
				int(cand.interp[1]), int(cand.interp[0]), r0, r1, t.bitDepth)
		}
	}
	dst := t.f.planes[plane][y*t.f.pstride[plane]+x:]
	dstStride := t.f.pstride[plane]
	maxV := int32(1)<<uint(t.bitDepth) - 1
	p0, p1 := s.preds[0][:w*h], s.preds[1][:w*h]
	switch {
	case b.compoundType == compoundWedge && plane == 0:
		m := recon.WedgeMask(w, h, b.wedgeSign, b.wedgeIndex)
		for i := 0; i < h; i++ {
			copy(s.mask[i*maskStride:i*maskStride+w], m[i*w:i*w+w])
		}
	case b.compoundType == compoundIntra:
		recon.IntraVariantMask(s.mask[:], maskStride, w, h, b.interintraMode)
	case b.compoundType == compoundDiffwtd && plane == 0:
		recon.DiffWeightMask(s.mask[:], maskStride, p0, p1, w, h, t.bitDepth, post, b.maskType)
	}
	switch {
	case !isCompound && !b.interintra:
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				dst[i*dstStride+j] = uint16(min(max(p0[i*w+j], 0), maxV))
			}
		}
	case b.compoundType == compoundAverage:
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				v := (p0[i*w+j] + p1[i*w+j] + 1<<(post+1)>>1) >> (post + 1)
				dst[i*dstStride+j] = uint16(min(max(v, 0), maxV))
			}
		}
	case b.compoundType == compoundDistance:
		fwd, bck := t.distanceWeights(cand)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				v := (fwd*p0[i*w+j] + bck*p1[i*w+j] + 1<<(post+4)>>1) >> (post + 4)
				dst[i*dstStride+j] = uint16(min(max(v, 0), maxV))
			}
		}
	default:
		direct := b.interintra && !b.wedgeInterintra
		recon.MaskBlend(dst, dstStride, p0, p1, s.mask[:], maskStride, w, h, subX, subY, direct, b.interintra, post, t.bitDepth)
	}
	if b.motionMode == motionObmc {
		t.overlappedMotion(plane, w, h, r0, r1)
	}
}

// distanceWeights is the distance weights process (7.11.3.15).
func (t *tile) distanceWeights(cand *miInfo) (fwd, bck int32) {
	var dist [2]int
	for l := 0; l < 2; l++ {
		h := t.fh.OrderHints[cand.refFrame[l]]
		dist[l] = min(max(abs(relDist(t.seq, h, t.fh.OrderHint)), 0), maxFrameDistance)
	}
	d0, d1 := dist[1], dist[0]
	order := 0
	if d0 <= d1 {
		order = 1
	}
	// The spec special-cases d0 == 0 || d1 == 0 with the weights of row 3. With
	// a zero distance neither comparison below can hold (d0*c0 is 0 or d1*c1
	// is 0 and the other side is not negative), so the loop ends at i == 3 and
	// yields the same weights; TestDistanceWeights pins those cases.
	i := 0
	for ; i < 3; i++ {
		c0, c1 := quantDistWeight[i][order], quantDistWeight[i][1-order]
		if order != 0 {
			if d0*c0 > d1*c1 {
				break
			}
		} else if d0*c0 < d1*c1 {
			break
		}
	}
	return quantDistLookup[i][order], quantDistLookup[i][1-order]
}

var (
	quantDistWeight = [4][2]int{{2, 3}, {2, 5}, {2, 7}, {1, maxFrameDistance}}
	quantDistLookup = [4][2]int32{{9, 7}, {11, 5}, {12, 4}, {13, 3}}
)

// warpEstimation is the warp estimation process (7.11.3.8).
func (t *tile) warpEstimation() {
	b := &t.b
	w4, h4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	midY, midX := b.r*4+h4*2-1, b.c*4+w4*2-1
	b.localWarp, b.localValid = recon.WarpEstimate(b.candList[:b.numSamples], midY, midX, [2]int32{b.mv[0][0], b.mv[0][1]})
}

// overlappedMotion is the overlapped motion compensation process (7.11.3.9).
func (t *tile) overlappedMotion(plane, w, h int, r0, r1 uint) {
	b := &t.b
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = t.subX, t.subY
	}
	if b.availU && t.planeResidualSize(b.size, plane) >= BLOCK_8X8 {
		w4 := Num4x4BlocksWide[b.size]
		x4, y4 := b.c, b.r
		nCount, nLimit := 0, min(4, MiWidthLog2[b.size])
		for nCount < nLimit && x4 < min(t.miCols, b.c+w4) {
			candRow, candCol := b.r-1, x4|1
			cand := t.cell(candRow, candCol)
			step4 := min(max(Num4x4BlocksWide[cand.miSize], 2), 16)
			if cand.refFrame[0] > header.IntraFrame {
				nCount++
				predW := min(w, (step4*4)>>subX)
				predH := min(h>>1, 32>>subY)
				t.predictOverlap(plane, cand, x4, y4, predW, predH, 0, recon.ObmcMask(predH), r0, r1)
			}
			x4 += step4
		}
	}
	if b.availL {
		h4 := Num4x4BlocksHigh[b.size]
		x4, y4 := b.c, b.r
		nCount, nLimit := 0, min(4, MiHeightLog2[b.size])
		for nCount < nLimit && y4 < min(t.miRows, b.r+h4) {
			candCol, candRow := b.c-1, y4|1
			cand := t.cell(candRow, candCol)
			step4 := min(max(Num4x4BlocksHigh[cand.miSize], 2), 16)
			if cand.refFrame[0] > header.IntraFrame {
				nCount++
				predW := min(w>>1, 32>>subX)
				predH := min(h, (step4*4)>>subY)
				t.predictOverlap(plane, cand, x4, y4, predW, predH, 1, recon.ObmcMask(predW), r0, r1)
			}
			y4 += step4
		}
	}
}

// predictOverlap is predict_overlap of 7.11.3.9.
func (t *tile) predictOverlap(plane int, cand *miInfo, x4, y4, predW, predH, pass int, mask []uint8, r0, r1 uint) {
	s := t.is
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = t.subX, t.subY
	}
	refFrame := int(cand.refFrame[0])
	predX, predY := (x4*4)>>subX, (y4*4)>>subY
	sx, sy, stx, sty := t.scaleMv(plane, refFrame, predX, predY, cand.mvs[0])
	ref := t.refPlane(refFrame, plane)
	obmc := s.obmc[:predW*predH]
	recon.BlockInter(obmc, s.inter[:], &ref, sx, sy, stx, sty, predW, predH, int(cand.interp[1]), int(cand.interp[0]), r0, r1, t.bitDepth)
	maxV := int32(1)<<uint(t.bitDepth) - 1
	for i, v := range obmc {
		obmc[i] = min(max(v, 0), maxV)
	}
	stride := t.f.pstride[plane]
	recon.ObmcBlend(t.f.planes[plane][predY*stride+predX:], stride, obmc, predW, predH, pass, mask)
}
