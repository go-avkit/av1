package block

import "github.com/go-avkit/av1/header"

// Inter frame block syntax (5.11.18 to 5.11.31) with the CDF selection of
// 8.3.2. Only the syntax is parsed: nothing is predicted.

// interFrameModeInfo is inter_frame_mode_info (5.11.18).
func (t *tile) interFrameModeInfo() {
	b := &t.b
	fh := t.fh
	b.useIntrabc = false
	b.leftRef = [2]int{header.IntraFrame, refNone}
	b.aboveRef = b.leftRef
	if b.availL {
		c := t.cell(b.r, b.c-1)
		b.leftRef = [2]int{int(c.refFrame[0]), int(c.refFrame[1])}
	}
	if b.availU {
		c := t.cell(b.r-1, b.c)
		b.aboveRef = [2]int{int(c.refFrame[0]), int(c.refFrame[1])}
	}
	b.skip = false
	t.interSegmentID(true)
	t.readSkipMode()
	if b.skipMode {
		b.skip = true
	} else {
		t.readSkip()
	}
	if !fh.Seg.SegIDPreSkip {
		t.interSegmentID(false)
	}
	b.lossless = fh.LosslessArray[b.segID&7]
	t.readCdef()
	t.readDeltaQIndex()
	t.readDeltaLF()
	t.readDeltas = false
	t.readIsInter()
	if b.isInter {
		t.interBlockModeInfo()
	} else {
		t.intraBlockModeInfo()
	}
}

// interSegmentID is inter_segment_id (5.11.19).
func (t *tile) interSegmentID(preSkip bool) {
	b := &t.b
	seg := &t.fh.Seg
	if !seg.Enabled {
		b.segID = 0
		return
	}
	predicted := t.predictedSegmentID()
	if !seg.UpdateMap {
		b.segID = predicted
		return
	}
	if preSkip && !seg.SegIDPreSkip {
		b.segID = 0
		return
	}
	bw4, bh4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	setCtx := func(v uint8) {
		for i := 0; i < bw4; i++ {
			t.aboveSegPred[b.c+i] = v
		}
		for i := 0; i < bh4; i++ {
			t.leftSegPred[b.r+i] = v
		}
	}
	if !preSkip && b.skip {
		setCtx(0)
		t.readSegmentID()
		return
	}
	if seg.TemporalUpdate {
		ctx := int(t.leftSegPred[b.r]) + int(t.aboveSegPred[b.c])
		p := t.d.Symbol(t.cdf.SegmentIdPredicted[ctx][:])
		if p != 0 {
			b.segID = predicted
		} else {
			t.readSegmentID()
		}
		setCtx(uint8(p))
		return
	}
	t.readSegmentID()
}

// predictedSegmentID is get_segment_id (5.11.21).
func (t *tile) predictedSegmentID() int {
	b := &t.b
	xMis := min(t.miCols-b.c, Num4x4BlocksWide[b.size])
	yMis := min(t.miRows-b.r, Num4x4BlocksHigh[b.size])
	seg := 7
	for y := 0; y < yMis; y++ {
		for x := 0; x < xMis; x++ {
			seg = min(seg, int(t.f.prevSeg[(b.r+y)*t.miCols+b.c+x]))
		}
	}
	return seg
}

// readSkipMode is read_skip_mode (5.11.10).
func (t *tile) readSkipMode() {
	b := &t.b
	b.skipMode = false
	if t.segFeatureActive(segLvlSkip) || t.segFeatureActive(segLvlRefFrame) || t.segFeatureActive(segLvlGlobalMv) ||
		!t.fh.SkipModePresent || blockWidth(b.size) < 8 || blockHeight(b.size) < 8 {
		return
	}
	ctx := 0
	if b.availU && t.cell(b.r-1, b.c).skipMode {
		ctx++
	}
	if b.availL && t.cell(b.r, b.c-1).skipMode {
		ctx++
	}
	b.skipMode = t.d.Symbol(t.cdf.SkipMode[ctx][:]) != 0
}

// readIsInter is read_is_inter (5.11.20).
func (t *tile) readIsInter() {
	b := &t.b
	switch {
	case b.skipMode:
		b.isInter = true
	case t.segFeatureActive(segLvlRefFrame):
		b.isInter = t.fh.Seg.FeatureData[b.segID&7][segLvlRefFrame] != header.IntraFrame
	case t.segFeatureActive(segLvlGlobalMv):
		b.isInter = true
	default:
		leftIntra, aboveIntra := b.leftRef[0] <= header.IntraFrame, b.aboveRef[0] <= header.IntraFrame
		ctx := 0
		switch {
		case b.availU && b.availL:
			if leftIntra && aboveIntra {
				ctx = 3
			} else {
				ctx = b2i(leftIntra || aboveIntra)
			}
		case b.availU:
			ctx = 2 * b2i(aboveIntra)
		case b.availL:
			ctx = 2 * b2i(leftIntra)
		}
		b.isInter = t.d.Symbol(t.cdf.IsInter[ctx][:]) != 0
	}
}

// intraBlockModeInfo is intra_block_mode_info (5.11.22), an intra block of an
// inter frame.
func (t *tile) intraBlockModeInfo() {
	b := &t.b
	b.refFrame = [2]int{header.IntraFrame, refNone}
	b.yMode = t.d.Symbol(t.cdf.YMode[SizeGroup[b.size]][:])
	t.intraModeRest()
}

// countRefs is count_refs (8.3.2): how many neighbours use the reference frame
// ft.
func (t *tile) countRefs(ft int) int {
	b := &t.b
	n := 0
	if b.availU {
		n += b2i(b.aboveRef[0] == ft) + b2i(b.aboveRef[1] == ft)
	}
	if b.availL {
		n += b2i(b.leftRef[0] == ft) + b2i(b.leftRef[1] == ft)
	}
	return n
}

func refCountCtx(a, b int) int {
	switch {
	case a < b:
		return 0
	case a == b:
		return 1
	}
	return 2
}

// The reference contexts, named after the elements that first use them.
func (t *tile) ctxCompRef() int {
	return refCountCtx(t.countRefs(header.LastFrame)+t.countRefs(header.Last2Frame),
		t.countRefs(header.Last3Frame)+t.countRefs(header.GoldenFrame))
}

func (t *tile) ctxCompRefP1() int {
	return refCountCtx(t.countRefs(header.LastFrame), t.countRefs(header.Last2Frame))
}

func (t *tile) ctxCompRefP2() int {
	return refCountCtx(t.countRefs(header.Last3Frame), t.countRefs(header.GoldenFrame))
}

func (t *tile) ctxCompBwdref() int {
	return refCountCtx(t.countRefs(header.BwdrefFrame)+t.countRefs(header.Altref2Frame), t.countRefs(header.AltrefFrame))
}

func (t *tile) ctxCompBwdrefP1() int {
	return refCountCtx(t.countRefs(header.BwdrefFrame), t.countRefs(header.Altref2Frame))
}

func (t *tile) ctxSingleRefP1() int {
	fwd := t.countRefs(header.LastFrame) + t.countRefs(header.Last2Frame) + t.countRefs(header.Last3Frame) + t.countRefs(header.GoldenFrame)
	bwd := t.countRefs(header.BwdrefFrame) + t.countRefs(header.Altref2Frame) + t.countRefs(header.AltrefFrame)
	return refCountCtx(fwd, bwd)
}

func checkBackward(r int) bool { return r >= header.BwdrefFrame && r <= header.AltrefFrame }

func (t *tile) compModeCtx() int {
	b := &t.b
	aSingle, lSingle := b.aboveRef[1] <= header.IntraFrame, b.leftRef[1] <= header.IntraFrame
	aIntra, lIntra := b.aboveRef[0] <= header.IntraFrame, b.leftRef[0] <= header.IntraFrame
	switch {
	case b.availU && b.availL:
		switch {
		case aSingle && lSingle:
			return b2i(checkBackward(b.aboveRef[0])) ^ b2i(checkBackward(b.leftRef[0]))
		case aSingle:
			return 2 + b2i(checkBackward(b.aboveRef[0]) || aIntra)
		case lSingle:
			return 2 + b2i(checkBackward(b.leftRef[0]) || lIntra)
		}
		return 4
	case b.availU:
		if aSingle {
			return b2i(checkBackward(b.aboveRef[0]))
		}
		return 3
	case b.availL:
		if lSingle {
			return b2i(checkBackward(b.leftRef[0]))
		}
		return 3
	}
	return 1
}

func sameDir(r0, r1 int) bool { return (r0 >= header.BwdrefFrame) == (r1 >= header.BwdrefFrame) }

func (t *tile) compRefTypeCtx() int {
	b := &t.b
	above0, above1, left0, left1 := b.aboveRef[0], b.aboveRef[1], b.leftRef[0], b.leftRef[1]
	aIntra, lIntra := above0 <= header.IntraFrame, left0 <= header.IntraFrame
	aSingle, lSingle := above1 <= header.IntraFrame, left1 <= header.IntraFrame
	aboveComp := b.availU && !aIntra && !aSingle
	leftComp := b.availL && !lIntra && !lSingle
	aboveUni := aboveComp && sameDir(above0, above1)
	leftUni := leftComp && sameDir(left0, left1)
	switch {
	case b.availU && !aIntra && b.availL && !lIntra:
		same := b2i(sameDir(above0, left0))
		switch {
		case !aboveComp && !leftComp:
			return 1 + 2*same
		case !aboveComp:
			if !leftUni {
				return 1
			}
			return 3 + same
		case !leftComp:
			if !aboveUni {
				return 1
			}
			return 3 + same
		case !aboveUni && !leftUni:
			return 0
		case !aboveUni || !leftUni:
			return 2
		}
		return 3 + b2i((above0 == header.BwdrefFrame) == (left0 == header.BwdrefFrame))
	case b.availU && b.availL:
		switch {
		case aboveComp:
			return 1 + 2*b2i(aboveUni)
		case leftComp:
			return 1 + 2*b2i(leftUni)
		}
		return 2
	case aboveComp:
		return 4 * b2i(aboveUni)
	case leftComp:
		return 4 * b2i(leftUni)
	}
	return 2
}

// readRefFrames is read_ref_frames (5.11.25).
func (t *tile) readRefFrames() {
	b := &t.b
	fh := t.fh
	sym := func(c []uint16) int { return t.d.Symbol(c) }
	switch {
	case b.skipMode:
		b.refFrame = [2]int{fh.SkipModeFrame[0], fh.SkipModeFrame[1]}
		return
	case t.segFeatureActive(segLvlRefFrame):
		b.refFrame = [2]int{fh.Seg.FeatureData[b.segID&7][segLvlRefFrame], refNone}
		return
	case t.segFeatureActive(segLvlSkip) || t.segFeatureActive(segLvlGlobalMv):
		b.refFrame = [2]int{header.LastFrame, refNone}
		return
	}
	compound := false
	if fh.ReferenceSelect && min(Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]) >= 2 {
		compound = sym(t.cdf.CompMode[t.compModeCtx()][:]) != 0
	}
	if !compound {
		b.refFrame[1] = refNone
		if sym(t.cdf.SingleRef[t.ctxSingleRefP1()][0][:]) != 0 {
			if sym(t.cdf.SingleRef[t.ctxCompBwdref()][1][:]) != 0 {
				b.refFrame[0] = header.AltrefFrame
			} else if sym(t.cdf.SingleRef[t.ctxCompBwdrefP1()][5][:]) != 0 {
				b.refFrame[0] = header.Altref2Frame
			} else {
				b.refFrame[0] = header.BwdrefFrame
			}
			return
		}
		if sym(t.cdf.SingleRef[t.ctxCompRef()][2][:]) != 0 {
			if sym(t.cdf.SingleRef[t.ctxCompRefP2()][4][:]) != 0 {
				b.refFrame[0] = header.GoldenFrame
			} else {
				b.refFrame[0] = header.Last3Frame
			}
		} else if sym(t.cdf.SingleRef[t.ctxCompRefP1()][3][:]) != 0 {
			b.refFrame[0] = header.Last2Frame
		} else {
			b.refFrame[0] = header.LastFrame
		}
		return
	}
	if sym(t.cdf.CompRefType[t.compRefTypeCtx()][:]) == unidirCompReference {
		switch {
		case sym(t.cdf.UniCompRef[t.ctxSingleRefP1()][0][:]) != 0:
			b.refFrame = [2]int{header.BwdrefFrame, header.AltrefFrame}
		case sym(t.cdf.UniCompRef[refCountCtx(t.countRefs(header.Last2Frame),
			t.countRefs(header.Last3Frame)+t.countRefs(header.GoldenFrame))][1][:]) == 0:
			b.refFrame = [2]int{header.LastFrame, header.Last2Frame}
		case sym(t.cdf.UniCompRef[t.ctxCompRefP2()][2][:]) != 0:
			b.refFrame = [2]int{header.LastFrame, header.GoldenFrame}
		default:
			b.refFrame = [2]int{header.LastFrame, header.Last3Frame}
		}
		return
	}
	if sym(t.cdf.CompRef[t.ctxCompRef()][0][:]) == 0 {
		if sym(t.cdf.CompRef[t.ctxCompRefP1()][1][:]) != 0 {
			b.refFrame[0] = header.Last2Frame
		} else {
			b.refFrame[0] = header.LastFrame
		}
	} else if sym(t.cdf.CompRef[t.ctxCompRefP2()][2][:]) != 0 {
		b.refFrame[0] = header.GoldenFrame
	} else {
		b.refFrame[0] = header.Last3Frame
	}
	if sym(t.cdf.CompBwdRef[t.ctxCompBwdref()][0][:]) == 0 {
		if sym(t.cdf.CompBwdRef[t.ctxCompBwdrefP1()][1][:]) != 0 {
			b.refFrame[1] = header.Altref2Frame
		} else {
			b.refFrame[1] = header.BwdrefFrame
		}
	} else {
		b.refFrame[1] = header.AltrefFrame
	}
}

// interBlockModeInfo is inter_block_mode_info (5.11.23).
func (t *tile) interBlockModeInfo() {
	b := &t.b
	fh := t.fh
	b.palSizeY, b.palSizeUV = 0, 0
	t.readRefFrames()
	isCompound := b.refFrame[1] > header.IntraFrame
	t.findMvStack(isCompound)
	ms := &t.ms
	switch {
	case b.skipMode:
		b.yMode = NEAREST_NEARESTMV
	case t.segFeatureActive(segLvlSkip) || t.segFeatureActive(segLvlGlobalMv):
		b.yMode = GLOBALMV
	case isCompound:
		ctx := compoundModeCtxMap[ms.refMvCtx>>1][min(ms.newMvCtx, compNewMvCtxs-1)]
		b.yMode = NEAREST_NEARESTMV + t.d.Symbol(t.cdf.CompoundMode[ctx][:])
	default:
		switch {
		case t.d.Symbol(t.cdf.NewMv[ms.newMvCtx][:]) == 0:
			b.yMode = NEWMV
		case t.d.Symbol(t.cdf.ZeroMv[ms.zeroMvCtx][:]) == 0:
			b.yMode = GLOBALMV
		case t.d.Symbol(t.cdf.RefMv[ms.refMvCtx][:]) == 0:
			b.yMode = NEARESTMV
		default:
			b.yMode = NEARMV
		}
	}
	b.refMvIdx = 0
	if b.yMode == NEWMV || b.yMode == NEW_NEWMV {
		t.readDrl(0, 2)
	} else if hasNearMv(b.yMode) {
		b.refMvIdx = 1
		t.readDrl(1, 3)
	}
	t.assignMv(isCompound)
	t.readInterintraMode(isCompound)
	t.readMotionMode(isCompound)
	t.readCompoundType(isCompound)
	if fh.InterpolationFilter == header.Switchable {
		dirs := 1
		if t.seq.EnableDualFilter {
			dirs = 2
		}
		for dir := 0; dir < dirs; dir++ {
			if t.needsInterpFilter() {
				b.interp[dir] = t.d.Symbol(t.cdf.InterpFilter[t.interpFilterCtx(dir)][:])
			} else {
				b.interp[dir] = header.EightTap
			}
		}
		if !t.seq.EnableDualFilter {
			b.interp[1] = b.interp[0]
		}
	} else {
		b.interp = [2]int{fh.InterpolationFilter, fh.InterpolationFilter}
	}
}

// readDrl reads the drl_mode symbols for idx in [from, to).
func (t *tile) readDrl(from, to int) {
	b := &t.b
	for idx := from; idx < to; idx++ {
		if t.ms.numMvFound > idx+1 {
			if t.d.Symbol(t.cdf.DrlMode[t.ms.drlCtx[idx]][:]) == 0 {
				b.refMvIdx = idx
				return
			}
			b.refMvIdx = idx + 1
		}
	}
}

// needsInterpFilter is needs_interp_filter (5.11.23).
func (t *tile) needsInterpFilter() bool {
	b := &t.b
	large := min(blockWidth(b.size), blockHeight(b.size)) >= 8
	switch {
	case b.skipMode || b.motionMode == motionLocalWarp:
		return false
	case large && b.yMode == GLOBALMV:
		return t.fh.GM.Type[b.refFrame[0]] == header.Translation
	case large && b.yMode == GLOBAL_GLOBALMV:
		return t.fh.GM.Type[b.refFrame[0]] == header.Translation || t.fh.GM.Type[b.refFrame[1]] == header.Translation
	}
	return true
}

// interpFilterCtx is the context of interp_filter (8.3.2).
func (t *tile) interpFilterCtx(dir int) int {
	b := &t.b
	ctx := ((dir&1)*2 + b2i(b.refFrame[1] > header.IntraFrame)) * 4
	left, above := 3, 3
	if b.availL {
		if c := t.cell(b.r, b.c-1); int(c.refFrame[0]) == b.refFrame[0] || int(c.refFrame[1]) == b.refFrame[0] {
			left = int(c.interp[dir])
		}
	}
	if b.availU {
		if c := t.cell(b.r-1, b.c); int(c.refFrame[0]) == b.refFrame[0] || int(c.refFrame[1]) == b.refFrame[0] {
			above = int(c.interp[dir])
		}
	}
	switch {
	case left == above:
		ctx += left
	case left == 3:
		ctx += above
	case above == 3:
		ctx += left
	default:
		ctx += 3
	}
	return ctx
}

// assignMv is assign_mv (5.11.26) with read_mv (5.11.31).
func (t *tile) assignMv(isCompound bool) {
	b := &t.b
	ms := &t.ms
	for i := 0; i < 1+b2i(isCompound); i++ {
		compMode := NEWMV
		if !b.useIntrabc {
			compMode = getMode(b.yMode, i)
		}
		var pred Mv
		switch {
		case b.useIntrabc:
			pred = ms.stack[0][0]
			if pred == (Mv{}) {
				pred = ms.stack[1][0]
			}
			if pred == (Mv{}) {
				sbSize4 := Num4x4BlocksHigh[BLOCK_64X64]
				if t.seq.Use128x128Superblock {
					sbSize4 = Num4x4BlocksHigh[BLOCK_128X128]
				}
				if b.r-sbSize4 < t.r0 {
					pred = Mv{0, int32(-(sbSize4*4 + intrabcDelayPx) * 8)}
				} else {
					pred = Mv{int32(-(sbSize4 * 4 * 8)), 0}
				}
			}
		case compMode == GLOBALMV:
			pred = ms.globalMvs[i]
		default:
			pos := b.refMvIdx
			if compMode == NEARESTMV || (compMode == NEWMV && ms.numMvFound <= 1) {
				pos = 0
			}
			pred = ms.stack[pos][i]
		}
		if compMode != NEWMV {
			b.mv[i] = pred
			continue
		}
		diff := readMvDiff(&t.d, t.cdf, b.useIntrabc, t.fh.ForceIntegerMV, t.fh.AllowHighPrecisionMV)
		b.mv[i] = Mv{pred[0] + int32(diff[0]), pred[1] + int32(diff[1])}
	}
}

// readInterintraMode is read_interintra_mode (5.11.28).
func (t *tile) readInterintraMode(isCompound bool) {
	b := &t.b
	b.interintra = false
	if b.skipMode || !t.seq.EnableInterintraCompound || isCompound || b.size < BLOCK_8X8 || b.size > BLOCK_32X32 {
		return
	}
	ctx := SizeGroup[b.size] - 1
	b.interintra = t.d.Symbol(t.cdf.InterIntra[ctx][:]) != 0
	if !b.interintra {
		return
	}
	b.interintraMode = t.d.Symbol(t.cdf.InterIntraMode[ctx][:])
	b.refFrame[1] = header.IntraFrame
	b.useFilterIntra = false
	b.wedgeInterintra = t.d.Symbol(t.cdf.WedgeInterIntra[b.size][:]) != 0
	if b.wedgeInterintra {
		b.wedgeIndex = t.d.Symbol(t.cdf.WedgeIndex[b.size][:])
		b.wedgeSign = 0
	}
}

// isScaled is is_scaled (5.11.27).
func (t *tile) isScaled(refFrame int) bool {
	r := t.f.refs[refFrame-header.LastFrame]
	fh := t.fh
	if r == nil || fh.FrameWidth <= 0 || fh.FrameHeight <= 0 {
		return true
	}
	xScale := ((r.UpscaledWidth << refScaleShift) + fh.FrameWidth/2) / fh.FrameWidth
	yScale := ((r.FrameHeight << refScaleShift) + fh.FrameHeight/2) / fh.FrameHeight
	return xScale != 1<<refScaleShift || yScale != 1<<refScaleShift
}

// readMotionMode is read_motion_mode (5.11.27).
func (t *tile) readMotionMode(isCompound bool) {
	b := &t.b
	fh := t.fh
	b.motionMode = motionSimple
	if b.skipMode || !fh.IsMotionModeSwitchable || min(blockWidth(b.size), blockHeight(b.size)) < 8 {
		return
	}
	if !fh.ForceIntegerMV && (b.yMode == GLOBALMV || b.yMode == GLOBAL_GLOBALMV) && fh.GM.Type[b.refFrame[0]] > header.Translation {
		return
	}
	if isCompound || b.refFrame[1] == header.IntraFrame || !t.hasOverlappableCandidates() {
		return
	}
	t.findWarpSamples()
	if fh.ForceIntegerMV || b.numSamples == 0 || !fh.AllowWarpedMotion || t.isScaled(b.refFrame[0]) {
		if t.d.Symbol(t.cdf.UseObmc[b.size][:]) != 0 {
			b.motionMode = motionObmc
		}
		return
	}
	b.motionMode = t.d.Symbol(t.cdf.MotionMode[b.size][:])
}

// compCtx is the context shared by comp_group_idx and compound_idx: the sum
// of the neighbours' values, with ALTREF single references counted too.
func (t *tile) compCtx(altWeight int, get func(c *miInfo) uint8) int {
	b := &t.b
	ctx := 0
	for _, n := range [2]struct {
		avail bool
		c     *miInfo
		ref   [2]int
	}{{b.availU, t.cell(b.r-1, b.c), b.aboveRef}, {b.availL, t.cell(b.r, b.c-1), b.leftRef}} {
		if !n.avail {
			continue
		}
		if n.ref[1] > header.IntraFrame {
			ctx += int(get(n.c))
		} else if n.ref[0] == header.AltrefFrame {
			ctx += altWeight
		}
	}
	return ctx
}

// readCompoundType is read_compound_type (5.11.29).
func (t *tile) readCompoundType(isCompound bool) {
	b := &t.b
	b.compGroupIdx, b.compoundIdx = 0, 1
	if b.skipMode {
		b.compoundType = compoundAverage
		return
	}
	if !isCompound {
		switch {
		case b.interintra && b.wedgeInterintra:
			b.compoundType = compoundWedge
		case b.interintra:
			b.compoundType = compoundIntra
		default:
			b.compoundType = compoundAverage
		}
		return
	}
	n := WedgeBits[b.size]
	if t.seq.EnableMaskedCompound {
		ctx := min(5, t.compCtx(3, func(c *miInfo) uint8 { return c.compGroupIdx }))
		b.compGroupIdx = t.d.Symbol(t.cdf.CompGroupIdx[ctx][:])
	}
	switch {
	case b.compGroupIdx == 0 && t.seq.EnableJntComp:
		fwd := abs(relDist(t.seq, t.fh.OrderHints[b.refFrame[0]], t.fh.OrderHint))
		bck := abs(relDist(t.seq, t.fh.OrderHints[b.refFrame[1]], t.fh.OrderHint))
		ctx := t.compCtx(1, func(c *miInfo) uint8 { return c.compoundIdx })
		if fwd == bck {
			ctx += 3
		}
		b.compoundIdx = t.d.Symbol(t.cdf.CompoundIdx[ctx][:])
		b.compoundType = compoundDistance
		if b.compoundIdx != 0 {
			b.compoundType = compoundAverage
		}
	case b.compGroupIdx == 0:
		b.compoundType = compoundAverage
	case n == 0:
		b.compoundType = compoundDiffwtd
	default:
		b.compoundType = t.d.Symbol(t.cdf.CompoundType[b.size][:])
	}
	switch b.compoundType {
	case compoundWedge:
		b.wedgeIndex = t.d.Symbol(t.cdf.WedgeIndex[b.size][:])
		b.wedgeSign = t.d.Literal(1)
	case compoundDiffwtd:
		b.maskType = t.d.Literal(1)
	}
}
