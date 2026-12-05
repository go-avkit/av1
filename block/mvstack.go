package block

import "github.com/go-avkit/av1/header"

// mvStack is the output of the find MV stack process (7.10.2): the candidate
// list and the contexts the inter syntax elements use.
type mvStack struct {
	numMvFound, newMvCount int
	stack                  [maxRefMvStack + 2][2]Mv
	weight                 [maxRefMvStack + 2]int
	globalMvs              [2]Mv
	foundMatch             bool
	closeMatches           int
	totalMatches           int
	newMvCtx, refMvCtx     int
	zeroMvCtx              int
	drlCtx                 [maxRefMvStack + 2]int

	refIDMvs, refDiffMvs     [2][2]Mv
	refIDCount, refDiffCount [2]int
}

func roundSigned(x int64, n uint) int32 { return int32(round2Signed(x, n)) }

// lowerMvPrecision is the lower precision process (7.10.2.10).
func (t *tile) lowerMvPrecision(mv *Mv) {
	if t.fh.AllowHighPrecisionMV {
		return
	}
	for i := 0; i < 2; i++ {
		v := mv[i]
		if t.fh.ForceIntegerMV {
			a := v
			if a < 0 {
				a = -a
			}
			aInt := (a + 3) >> 3
			if v > 0 {
				mv[i] = aInt << 3
			} else {
				mv[i] = -(aInt << 3)
			}
		} else if v&1 != 0 {
			if v > 0 {
				mv[i]--
			} else {
				mv[i]++
			}
		}
	}
}

// setupGlobalMv is the setup global mv process (7.10.2.1).
func (t *tile) setupGlobalMv(refList int) Mv {
	b := &t.b
	ref := b.refFrame[refList]
	var mv Mv
	typ := uint8(header.Identity)
	if ref > header.IntraFrame {
		typ = t.fh.GM.Type[ref]
	}
	switch {
	case ref <= header.IntraFrame || typ == header.Identity:
	case typ == header.Translation:
		mv[0] = t.fh.GM.Params[ref][0] >> (header.WarpedModelPrecBits - 3)
		mv[1] = t.fh.GM.Params[ref][1] >> (header.WarpedModelPrecBits - 3)
	default:
		gm := &t.fh.GM.Params[ref]
		x := int64(b.c*4 + blockWidth(b.size)/2 - 1)
		y := int64(b.r*4 + blockHeight(b.size)/2 - 1)
		xc := (int64(gm[2])-(1<<header.WarpedModelPrecBits))*x + int64(gm[3])*y + int64(gm[0])
		yc := int64(gm[4])*x + (int64(gm[5])-(1<<header.WarpedModelPrecBits))*y + int64(gm[1])
		if t.fh.AllowHighPrecisionMV {
			mv[0] = roundSigned(yc, header.WarpedModelPrecBits-3)
			mv[1] = roundSigned(xc, header.WarpedModelPrecBits-3)
		} else {
			mv[0] = roundSigned(yc, header.WarpedModelPrecBits-2) * 2
			mv[1] = roundSigned(xc, header.WarpedModelPrecBits-2) * 2
		}
	}
	t.lowerMvPrecision(&mv)
	return mv
}

// findMvStack is the find MV stack process (7.10.2).
func (t *tile) findMvStack(isCompound bool) {
	b := &t.b
	s := &t.ms
	*s = mvStack{}
	bw4, bh4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	s.globalMvs[0] = t.setupGlobalMv(0)
	if isCompound {
		s.globalMvs[1] = t.setupGlobalMv(1)
	}
	t.scanRow(-1, isCompound)
	foundAbove := s.foundMatch
	s.foundMatch = false
	t.scanCol(-1, isCompound)
	foundLeft := s.foundMatch
	s.foundMatch = false
	if max(bw4, bh4) <= 16 {
		t.scanPoint(-1, bw4, isCompound)
	}
	if s.foundMatch {
		foundAbove = true
	}
	s.closeMatches = b2i(foundAbove) + b2i(foundLeft)
	numNearest := s.numMvFound
	numNew := s.newMvCount
	for i := 0; i < numNearest; i++ {
		s.weight[i] += refCatLevel
	}
	s.zeroMvCtx = 0
	if t.fh.UseRefFrameMvs {
		t.temporalScan(isCompound)
	}
	t.scanPoint(-1, -1, isCompound)
	if s.foundMatch {
		foundAbove = true
	}
	s.foundMatch = false
	t.scanRow(-3, isCompound)
	if s.foundMatch {
		foundAbove = true
	}
	s.foundMatch = false
	t.scanCol(-3, isCompound)
	if s.foundMatch {
		foundLeft = true
	}
	s.foundMatch = false
	if bh4 > 1 {
		t.scanRow(-5, isCompound)
	}
	if s.foundMatch {
		foundAbove = true
	}
	s.foundMatch = false
	if bw4 > 1 {
		t.scanCol(-5, isCompound)
	}
	if s.foundMatch {
		foundLeft = true
	}
	s.totalMatches = b2i(foundAbove) + b2i(foundLeft)
	s.sort(0, numNearest, isCompound)
	s.sort(numNearest, s.numMvFound, isCompound)
	if s.numMvFound < 2 {
		t.extraSearch(isCompound)
	}
	t.contextAndClamping(isCompound, numNew)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (t *tile) scanRow(deltaRow int, isCompound bool) {
	b := &t.b
	bw4 := Num4x4BlocksWide[b.size]
	end4 := min(bw4, t.miCols-b.c, 16)
	deltaCol := 0
	useStep16 := bw4 >= 16
	if abs(deltaRow) > 1 {
		deltaRow += b.r & 1
		deltaCol = 1 - (b.c & 1)
	}
	for i := 0; i < end4; {
		mvRow, mvCol := b.r+deltaRow, b.c+deltaCol+i
		if !t.inside(mvRow, mvCol) {
			break
		}
		n := min(bw4, Num4x4BlocksWide[t.cell(mvRow, mvCol).miSize])
		if abs(deltaRow) > 1 {
			n = max(2, n)
		}
		if useStep16 {
			n = max(4, n)
		}
		t.addRefMvCandidate(mvRow, mvCol, isCompound, n*2)
		i += n
	}
}

func (t *tile) scanCol(deltaCol int, isCompound bool) {
	b := &t.b
	bh4 := Num4x4BlocksHigh[b.size]
	end4 := min(bh4, t.miRows-b.r, 16)
	deltaRow := 0
	useStep16 := bh4 >= 16
	if abs(deltaCol) > 1 {
		deltaRow = 1 - (b.r & 1)
		deltaCol += b.c & 1
	}
	for i := 0; i < end4; {
		mvRow, mvCol := b.r+deltaRow+i, b.c+deltaCol
		if !t.inside(mvRow, mvCol) {
			break
		}
		n := min(bh4, Num4x4BlocksHigh[t.cell(mvRow, mvCol).miSize])
		if abs(deltaCol) > 1 {
			n = max(2, n)
		}
		if useStep16 {
			n = max(4, n)
		}
		t.addRefMvCandidate(mvRow, mvCol, isCompound, n*2)
		i += n
	}
}

func (t *tile) scanPoint(deltaRow, deltaCol int, isCompound bool) {
	mvRow, mvCol := t.b.r+deltaRow, t.b.c+deltaCol
	if t.inside(mvRow, mvCol) && t.cell(mvRow, mvCol).written {
		t.addRefMvCandidate(mvRow, mvCol, isCompound, 4)
	}
}

// temporalScan is the temporal scan process (7.10.2.5).
func (t *tile) temporalScan(isCompound bool) {
	b := &t.b
	bw4, bh4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	stepW4, stepH4 := 2, 2
	if bw4 >= 16 {
		stepW4 = 4
	}
	if bh4 >= 16 {
		stepH4 = 4
	}
	for dr := 0; dr < min(bh4, 16); dr += stepH4 {
		for dc := 0; dc < min(bw4, 16); dc += stepW4 {
			t.addTplRefMv(dr, dc, isCompound)
		}
	}
	if bh4 >= 2 && bh4 < 16 && bw4 >= 2 && bw4 < 16 {
		pos := [3][2]int{{bh4, -2}, {bh4, bw4}, {bh4 - 2, bw4}}
		for _, p := range pos {
			row, col := (b.r&15)+p[0], (b.c&15)+p[1]
			if row >= 0 && row < 16 && col >= 0 && col < 16 {
				t.addTplRefMv(p[0], p[1], isCompound)
			}
		}
	}
}

func absDiffGE16(a, b Mv) bool {
	return abs(int(a[0]-b[0])) >= 16 || abs(int(a[1]-b[1])) >= 16
}

// addTplRefMv is the temporal sample process (7.10.2.6).
func (t *tile) addTplRefMv(deltaRow, deltaCol int, isCompound bool) {
	b := &t.b
	s := &t.ms
	mvRow, mvCol := (b.r+deltaRow)|1, (b.c+deltaCol)|1
	if !t.inside(mvRow, mvCol) {
		return
	}
	x8, y8 := mvCol>>1, mvRow>>1
	if deltaRow == 0 && deltaCol == 0 {
		s.zeroMvCtx = 1
	}
	fr := t.f
	at := func(ref int) Mv { return fr.mfmv[ref][y8*fr.w8+x8] }
	cand0 := at(b.refFrame[0])
	if cand0[0] == invalidMv {
		return
	}
	var cand1 Mv
	if isCompound {
		cand1 = at(b.refFrame[1])
		if cand1[0] == invalidMv {
			return
		}
	}
	t.lowerMvPrecision(&cand0)
	if isCompound {
		t.lowerMvPrecision(&cand1)
	}
	if deltaRow == 0 && deltaCol == 0 {
		far := absDiffGE16(cand0, s.globalMvs[0])
		if isCompound {
			far = far || absDiffGE16(cand1, s.globalMvs[1])
		}
		s.zeroMvCtx = b2i(far)
	}
	idx := 0
	for ; idx < s.numMvFound; idx++ {
		if cand0 == s.stack[idx][0] && (!isCompound || cand1 == s.stack[idx][1]) {
			break
		}
	}
	if idx < s.numMvFound {
		s.weight[idx] += 2
	} else if s.numMvFound < maxRefMvStack {
		s.stack[s.numMvFound][0] = cand0
		if isCompound {
			s.stack[s.numMvFound][1] = cand1
		}
		s.weight[s.numMvFound] = 2
		s.numMvFound++
	}
}

// addRefMvCandidate is the add reference motion vector process (7.10.2.7),
// with the search stack processes (7.10.2.8, 7.10.2.9) inlined.
func (t *tile) addRefMvCandidate(mvRow, mvCol int, isCompound bool, weight int) {
	b := &t.b
	s := &t.ms
	c := t.cell(mvRow, mvCol)
	if !c.isInter {
		return
	}
	if !isCompound {
		for candList := 0; candList < 2; candList++ {
			if int(c.refFrame[candList]) != b.refFrame[0] {
				continue
			}
			candMode := int(c.yMode)
			candSize := int(c.miSize)
			large := min(blockWidth(candSize), blockHeight(candSize)) >= 8
			var cand Mv
			if (candMode == GLOBALMV || candMode == GLOBAL_GLOBALMV) && t.fh.GM.Type[b.refFrame[0]] > header.Translation && large {
				cand = s.globalMvs[0]
			} else {
				cand = c.mvs[candList]
			}
			t.lowerMvPrecision(&cand)
			if hasNewMv(candMode) {
				s.newMvCount++
			}
			s.foundMatch = true
			idx := 0
			for ; idx < s.numMvFound; idx++ {
				if cand == s.stack[idx][0] {
					break
				}
			}
			if idx < s.numMvFound {
				s.weight[idx] += weight
			} else if s.numMvFound < maxRefMvStack {
				s.stack[s.numMvFound][0] = cand
				s.weight[s.numMvFound] = weight
				s.numMvFound++
			}
		}
		return
	}
	if int(c.refFrame[0]) != b.refFrame[0] || int(c.refFrame[1]) != b.refFrame[1] {
		return
	}
	cands := c.mvs
	candMode := int(c.yMode)
	if candMode == GLOBAL_GLOBALMV {
		for l := 0; l < 2; l++ {
			if t.fh.GM.Type[b.refFrame[l]] > header.Translation {
				cands[l] = s.globalMvs[l]
			}
		}
	}
	t.lowerMvPrecision(&cands[0])
	t.lowerMvPrecision(&cands[1])
	s.foundMatch = true
	idx := 0
	for ; idx < s.numMvFound; idx++ {
		if cands[0] == s.stack[idx][0] && cands[1] == s.stack[idx][1] {
			break
		}
	}
	if idx < s.numMvFound {
		s.weight[idx] += weight
	} else if s.numMvFound < maxRefMvStack {
		s.stack[s.numMvFound] = cands
		s.weight[s.numMvFound] = weight
		s.numMvFound++
	}
	if hasNewMv(candMode) {
		s.newMvCount++
	}
}

// sort is the sorting process (7.10.2.11).
func (s *mvStack) sort(start, end int, isCompound bool) {
	for end > start {
		newEnd := start
		for idx := start + 1; idx < end; idx++ {
			if s.weight[idx-1] < s.weight[idx] {
				s.weight[idx-1], s.weight[idx] = s.weight[idx], s.weight[idx-1]
				if isCompound {
					s.stack[idx-1], s.stack[idx] = s.stack[idx], s.stack[idx-1]
				} else {
					s.stack[idx-1][0], s.stack[idx][0] = s.stack[idx][0], s.stack[idx-1][0]
				}
				newEnd = idx
			}
		}
		end = newEnd
	}
}

// extraSearch is the extra search process (7.10.2.12).
func (t *tile) extraSearch(isCompound bool) {
	b := &t.b
	s := &t.ms
	w4 := min(16, Num4x4BlocksWide[b.size], t.miCols-b.c)
	h4 := min(16, Num4x4BlocksHigh[b.size], t.miRows-b.r)
	num4x4 := min(w4, h4)
	for pass := 0; pass < 2; pass++ {
		for idx := 0; idx < num4x4 && s.numMvFound < 2; {
			mvRow, mvCol := b.r-1, b.c+idx
			if pass == 1 {
				mvRow, mvCol = b.r+idx, b.c-1
			}
			if !t.inside(mvRow, mvCol) {
				break
			}
			t.addExtraMvCandidate(mvRow, mvCol, isCompound)
			if pass == 0 {
				idx += Num4x4BlocksWide[t.cell(mvRow, mvCol).miSize]
			} else {
				idx += Num4x4BlocksHigh[t.cell(mvRow, mvCol).miSize]
			}
		}
	}
	if isCompound {
		var combined [2][2]Mv
		for list := 0; list < 2; list++ {
			n := 0
			for i := 0; i < s.refIDCount[list]; i++ {
				combined[n][list] = s.refIDMvs[list][i]
				n++
			}
			for i := 0; i < s.refDiffCount[list] && n < 2; i++ {
				combined[n][list] = s.refDiffMvs[list][i]
				n++
			}
			for ; n < 2; n++ {
				combined[n][list] = s.globalMvs[list]
			}
		}
		if s.numMvFound == 1 {
			if combined[0][0] == s.stack[0][0] && combined[0][1] == s.stack[0][1] {
				s.stack[s.numMvFound] = combined[1]
			} else {
				s.stack[s.numMvFound] = combined[0]
			}
			s.weight[s.numMvFound] = 2
			s.numMvFound++
		} else {
			for i := 0; i < 2; i++ {
				s.stack[s.numMvFound] = combined[i]
				s.weight[s.numMvFound] = 2
				s.numMvFound++
			}
		}
		return
	}
	for idx := s.numMvFound; idx < 2; idx++ {
		s.stack[idx][0] = s.globalMvs[0]
	}
}

// addExtraMvCandidate is the add extra mv candidate process (7.10.2.13).
func (t *tile) addExtraMvCandidate(mvRow, mvCol int, isCompound bool) {
	b := &t.b
	s := &t.ms
	c := t.cell(mvRow, mvCol)
	bias := &t.fh.RefFrameSignBias
	for candList := 0; candList < 2; candList++ {
		candRef := int(c.refFrame[candList])
		if candRef <= header.IntraFrame {
			continue
		}
		if isCompound {
			for list := 0; list < 2; list++ {
				cand := c.mvs[candList]
				if candRef == b.refFrame[list] && s.refIDCount[list] < 2 {
					s.refIDMvs[list][s.refIDCount[list]] = cand
					s.refIDCount[list]++
				} else if s.refDiffCount[list] < 2 {
					if bias[candRef] != bias[b.refFrame[list]] {
						cand[0], cand[1] = -cand[0], -cand[1]
					}
					s.refDiffMvs[list][s.refDiffCount[list]] = cand
					s.refDiffCount[list]++
				}
			}
			continue
		}
		cand := c.mvs[candList]
		if bias[candRef] != bias[b.refFrame[0]] {
			cand[0], cand[1] = -cand[0], -cand[1]
		}
		idx := 0
		for ; idx < s.numMvFound; idx++ {
			if cand == s.stack[idx][0] {
				break
			}
		}
		if idx == s.numMvFound {
			s.stack[idx][0] = cand
			s.weight[idx] = 2
			s.numMvFound++
		}
	}
}

func clip3(lo, hi, v int32) int32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// clampMvRow is clamp_mv_row (5.11.53).
func (t *tile) clampMvRow(v int32, border int) int32 {
	bh4 := Num4x4BlocksHigh[t.b.size]
	top := -int32(t.b.r * 4 * 8)
	bottom := int32((t.miRows - bh4 - t.b.r) * 4 * 8)
	return clip3(top-int32(border), bottom+int32(border), v)
}

// clampMvCol is clamp_mv_col (5.11.54).
func (t *tile) clampMvCol(v int32, border int) int32 {
	bw4 := Num4x4BlocksWide[t.b.size]
	left := -int32(t.b.c * 4 * 8)
	right := int32((t.miCols - bw4 - t.b.c) * 4 * 8)
	return clip3(left-int32(border), right+int32(border), v)
}

// contextAndClamping is the context and clamping process (7.10.2.14).
func (t *tile) contextAndClamping(isCompound bool, numNew int) {
	b := &t.b
	s := &t.ms
	bw, bh := blockWidth(b.size), blockHeight(b.size)
	for idx := 0; idx < s.numMvFound; idx++ {
		z := 0
		if idx+1 < s.numMvFound {
			if s.weight[idx] >= refCatLevel {
				if s.weight[idx+1] < refCatLevel {
					z = 1
				}
			} else {
				z = 2
			}
		}
		s.drlCtx[idx] = z
	}
	for list := 0; list < 1+b2i(isCompound); list++ {
		for idx := 0; idx < s.numMvFound; idx++ {
			mv := &s.stack[idx][list]
			mv[0] = t.clampMvRow(mv[0], mvBorder+bh*8)
			mv[1] = t.clampMvCol(mv[1], mvBorder+bw*8)
		}
	}
	switch s.closeMatches {
	case 0:
		s.newMvCtx = min(s.totalMatches, 1)
		s.refMvCtx = s.totalMatches
	case 1:
		s.newMvCtx = 3 - min(numNew, 1)
		s.refMvCtx = 2 + s.totalMatches
	default:
		s.newMvCtx = 5 - min(numNew, 1)
		s.refMvCtx = 5
	}
}

// hasOverlappableCandidates is the process of 7.10.3.
func (t *tile) hasOverlappableCandidates() bool {
	b := &t.b
	if b.availU {
		w4 := Num4x4BlocksWide[b.size]
		for x4 := b.c; x4 < min(t.miCols, b.c+w4); x4 += 2 {
			if t.cell(b.r-1, x4|1).refFrame[0] > header.IntraFrame {
				return true
			}
		}
	}
	if b.availL {
		h4 := Num4x4BlocksHigh[b.size]
		for y4 := b.r; y4 < min(t.miRows, b.r+h4); y4 += 2 {
			if t.cell(y4|1, b.c-1).refFrame[0] > header.IntraFrame {
				return true
			}
		}
	}
	return false
}

// findWarpSamples is the find warp samples process (7.10.4). Only the sample
// count is kept: the syntax reads nothing else of it.
func (t *tile) findWarpSamples() {
	b := &t.b
	b.numSamples, b.numSamplesScanned = 0, 0
	w4, h4 := Num4x4BlocksWide[b.size], Num4x4BlocksHigh[b.size]
	doTopLeft, doTopRight := true, true
	if b.availU {
		srcW := Num4x4BlocksWide[t.cell(b.r-1, b.c).miSize]
		if w4 <= srcW {
			colOffset := -(b.c & (srcW - 1))
			if colOffset < 0 {
				doTopLeft = false
			}
			if colOffset+srcW > w4 {
				doTopRight = false
			}
			t.addSample(-1, 0)
		} else {
			for i := 0; i < min(w4, t.miCols-b.c); {
				srcW = Num4x4BlocksWide[t.cell(b.r-1, b.c+i).miSize]
				step := min(w4, srcW)
				t.addSample(-1, i)
				i += step
			}
		}
	}
	if b.availL {
		srcH := Num4x4BlocksHigh[t.cell(b.r, b.c-1).miSize]
		if h4 <= srcH {
			if -(b.r & (srcH - 1)) < 0 {
				doTopLeft = false
			}
			t.addSample(0, -1)
		} else {
			for i := 0; i < min(h4, t.miRows-b.r); {
				srcH = Num4x4BlocksHigh[t.cell(b.r+i, b.c-1).miSize]
				step := min(h4, srcH)
				t.addSample(i, -1)
				i += step
			}
		}
	}
	if doTopLeft {
		t.addSample(-1, -1)
	}
	if doTopRight && max(w4, h4) <= 16 {
		t.addSample(-1, w4)
	}
	if b.numSamples == 0 && b.numSamplesScanned > 0 {
		b.numSamples = 1
	}
}

// addSample is the add sample process (7.10.4.2).
func (t *tile) addSample(deltaRow, deltaCol int) {
	b := &t.b
	if b.numSamplesScanned >= lsSamplesMax {
		return
	}
	mvRow, mvCol := b.r+deltaRow, b.c+deltaCol
	if !t.inside(mvRow, mvCol) {
		return
	}
	c := t.cell(mvRow, mvCol)
	if !c.written || int(c.refFrame[0]) != b.refFrame[0] || c.refFrame[1] != refNone {
		return
	}
	threshold := int32(min(max(max(blockWidth(b.size), blockHeight(b.size)), 16), 112))
	diff := abs(int(c.mvs[0][0]-b.mv[0][0])) + abs(int(c.mvs[0][1]-b.mv[0][1]))
	valid := int32(diff) <= threshold
	// The spec also stores the first candidate when it is not valid (CandList),
	// which only the warp fit reads; the syntax needs the counts.
	b.numSamplesScanned++
	if !valid && b.numSamplesScanned > 1 {
		return
	}
	candH4, candW4 := Num4x4BlocksHigh[c.miSize], Num4x4BlocksWide[c.miSize]
	candRow, candCol := mvRow&^(candH4-1), mvCol&^(candW4-1)
	midY, midX := int32(candRow*4+candH4*2-1), int32(candCol*4+candW4*2-1)
	b.candList[b.numSamples] = [4]int32{midY * 8, midX * 8, midY*8 + c.mvs[0][0], midX*8 + c.mvs[0][1]}
	if valid {
		b.numSamples++
	}
}
