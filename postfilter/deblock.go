package postfilter

import (
	"github.com/go-avkit/av1/header"
	"github.com/go-videodsp/kernels/lf"
)

// segLvlAltLfYV is SEG_LVL_ALT_LF_Y_V.
const segLvlAltLfYV = 1

// txWidth and txHeight are Tx_Width and Tx_Height indexed by TX_SIZE.
var (
	txWidth  = [19]int{4, 8, 16, 32, 64, 4, 8, 8, 16, 16, 32, 32, 64, 4, 16, 8, 32, 16, 64}
	txHeight = [19]int{4, 8, 16, 32, 64, 8, 4, 16, 8, 32, 16, 64, 32, 16, 4, 32, 8, 64, 16}
)

// TxWidth returns Tx_Width[txSz].
func TxWidth(txSz int) int { return txWidth[txSz] }

// TxHeight returns Tx_Height[txSz].
func TxHeight(txSz int) int { return txHeight[txSz] }

// Deblock is the loop filter process (7.14.1). It filters planes in place.
func Deblock(fh *header.FrameHeader, f Format, in *Info, planes *[3]Plane) {
	for plane := 0; plane < f.NumPlanes; plane++ {
		if plane != 0 && fh.LF.Level[1+plane] == 0 {
			continue
		}
		rowStep, colStep := 1, 1
		if plane != 0 {
			rowStep, colStep = 1<<uint(f.SubY), 1<<uint(f.SubX)
		}
		for pass := 0; pass < 2; pass++ {
			for row := 0; row < in.MiRows; row += rowStep {
				for col := 0; col < in.MiCols; col += colStep {
					loopFilterEdge(fh, f, in, &planes[plane], plane, pass, row, col)
				}
			}
		}
	}
}

// loopFilterEdge is the edge loop filter process (7.14.2).
func loopFilterEdge(fh *header.FrameHeader, f Format, in *Info, p *Plane, plane, pass, row, col int) {
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.SubX, f.SubY
	}
	dx, dy := 1, 0
	if pass == 1 {
		dx, dy = 0, 1
	}
	x, y := col*4, row*4
	row |= subY
	col |= subX
	if x >= fh.FrameWidth || y >= fh.FrameHeight || (pass == 0 && x == 0) || (pass == 1 && y == 0) {
		return
	}
	xP, yP := x>>uint(subX), y>>uint(subY)
	prevRow, prevCol := row-(dy<<uint(subY)), col-(dx<<uint(subX))
	mi := row*in.MiCols + col
	k := 0
	if plane > 0 {
		k = 1
	}
	txSz := int(in.TxSize[plane][(row>>uint(subY))*in.MiCols+(col>>uint(subX))])
	prevTxSz := int(in.TxSize[plane][(prevRow>>uint(subY))*in.MiCols+(prevCol>>uint(subX))])
	skip, isIntra := in.Skip[mi], in.Intra[mi]
	isBlockEdge, isTxEdge := false, false
	if pass == 0 {
		isBlockEdge = xP%(int(in.BlockW4[k][mi])*4) == 0
		isTxEdge = xP%txWidth[txSz] == 0
	} else {
		isBlockEdge = yP%(int(in.BlockH4[k][mi])*4) == 0
		isTxEdge = yP%txHeight[txSz] == 0
	}
	if !isTxEdge || !(isBlockEdge || !skip || isIntra) {
		return
	}
	// Filter size process (7.14.3).
	baseSize := min(txWidth[prevTxSz], txWidth[txSz])
	if pass == 1 {
		baseSize = min(txHeight[prevTxSz], txHeight[txSz])
	}
	filterSize := min(16, baseSize)
	if plane > 0 {
		filterSize = min(8, baseSize)
	}
	lvl, limit, blimit, thresh := filterStrength(fh, in, row, col, plane, pass)
	if lvl == 0 {
		lvl, limit, blimit, thresh = filterStrength(fh, in, prevRow, prevCol, plane, pass)
	}
	if lvl == 0 {
		return
	}
	filterEdge(p, f.BitDepth, xP, yP, plane, limit, blimit, thresh, dx, dy, filterSize)
}

// filterEdge filters the four lines of one 4-sample edge unit. The kernels
// module does it for all four lines at once when the whole filter window lies
// inside the plane; otherwise (a window the kernel refuses) the specification
// code of sampleFilter runs line by line, so the behaviour on a short plane
// is unchanged.
func filterEdge(p *Plane, bitDepth, xP, yP, plane, limit, blimit, thresh, dx, dy, filterSize int) {
	if edgeWindowFits(p, xP, yP, dx, filterSize, plane > 0) {
		edgeKernel(p.Pix, yP*p.Stride+xP, p.Stride, dx == 1, filterSize, plane > 0, 4, limit, blimit, thresh, bitDepth)
		return
	}
	filterEdgeRef(p, bitDepth, xP, yP, plane, limit, blimit, thresh, dx, dy, filterSize)
}

// edgeKernel is the kernels call; a variable only so that a test can count
// the calls and prove the routed path is the one taken.
var edgeKernel = lf.AV1Edge

// filterEdgeRef is the line-by-line specification form of filterEdge.
func filterEdgeRef(p *Plane, bitDepth, xP, yP, plane, limit, blimit, thresh, dx, dy, filterSize int) {
	for i := 0; i < 4; i++ {
		sampleFilter(p, bitDepth, xP+dy*i, yP+dx*i, plane, limit, blimit, thresh, dx, dy, filterSize)
	}
}

// edgeWindowFits reports whether the samples lf.AV1Edge reads for the edge
// unit at (xP, yP) are all inside the plane's slice and, along a row, inside
// the stride. dx is 1 for a vertical edge (pass 0).
func edgeWindowFits(p *Plane, xP, yP, dx, filterSize int, chroma bool) bool {
	r := 2 // samples read on each side of the edge
	switch {
	case filterSize == 16:
		r = 7
	case filterSize == 8 && chroma:
		r = 3
	case filterSize == 8:
		r = 4
	}
	if filterSize != 4 && filterSize != 8 && filterSize != 16 || chroma && filterSize == 16 {
		return false
	}
	var first, last int // slice indices of the first and last sample read
	if dx == 1 {
		if xP < r || xP+r > p.Stride {
			return false
		}
		first = yP*p.Stride + xP - r
		last = (yP+3)*p.Stride + xP + r - 1
	} else {
		if xP+4 > p.Stride || yP < r {
			return false
		}
		first = (yP-r)*p.Stride + xP
		last = (yP+r-1)*p.Stride + xP + 3
	}
	return yP >= 0 && xP >= 0 && first >= 0 && last < len(p.Pix)
}

// filterStrength is the adaptive filter strength process (7.14.4) with the
// selection process (7.14.5) inlined.
func filterStrength(fh *header.FrameHeader, in *Info, row, col, plane, pass int) (lvl, limit, blimit, thresh int) {
	mi := row*in.MiCols + col
	segment := int(in.SegID[mi])
	ref := int(in.RefFrame[mi])
	modeType := int(in.ModeType[mi])
	i := pass
	if plane != 0 {
		i = plane + 1
	}
	deltaLF := int(in.DeltaLF[mi][0])
	if fh.DeltaLF.Multi {
		deltaLF = int(in.DeltaLF[mi][i])
	}
	lvlSeg := clip3(0, header.MaxLoopFilter, deltaLF+fh.LF.Level[i])
	if feature := segLvlAltLfYV + i; seg(fh, segment, feature) {
		lvlSeg = clip3(0, header.MaxLoopFilter, fh.Seg.FeatureData[segment&7][feature]+lvlSeg)
	}
	if fh.LF.DeltaEnabled {
		nShift := uint(lvlSeg >> 5)
		if ref == header.IntraFrame {
			lvlSeg += fh.LF.RefDeltas[header.IntraFrame] << nShift
		} else {
			lvlSeg += fh.LF.RefDeltas[ref]<<nShift + fh.LF.ModeDeltas[modeType]<<nShift
		}
		lvlSeg = clip3(0, header.MaxLoopFilter, lvlSeg)
	}
	lvl = lvlSeg
	shift := uint(0)
	if fh.LF.Sharpness > 4 {
		shift = 2
	} else if fh.LF.Sharpness > 0 {
		shift = 1
	}
	if fh.LF.Sharpness > 0 {
		limit = clip3(1, 9-fh.LF.Sharpness, lvl>>shift)
	} else {
		limit = max(1, lvl>>shift)
	}
	blimit = 2*(lvl+2) + limit
	thresh = lvl >> 4
	return
}

// sampleFilter is the sample filtering process (7.14.6).
func sampleFilter(p *Plane, bitDepth, x, y, plane, limit, blimit, thresh, dx, dy, filterSize int) {
	step := dx + dy*p.Stride
	at := y*p.Stride + x
	pix := p.Pix
	q := func(k int) int { return int(pix[at+k*step]) }
	pp := func(k int) int { return int(pix[at-(k+1)*step]) }
	bd := uint(bitDepth - 8)
	q0, q1, p0, p1 := q(0), q(1), pp(0), pp(1)

	hev := abs(p1-p0) > thresh<<bd || abs(q1-q0) > thresh<<bd
	filterLen := 16
	switch {
	case filterSize == 4:
		filterLen = 4
	case plane != 0:
		filterLen = 6
	case filterSize == 8:
		filterLen = 8
	}
	limitBd, blimitBd := limit<<bd, blimit<<bd
	mask := abs(p1-p0) > limitBd || abs(q1-q0) > limitBd || abs(p0-q0)*2+abs(p1-q1)/2 > blimitBd
	var q2, q3, p2, p3 int
	if filterLen >= 6 {
		q2, p2 = q(2), pp(2)
		mask = mask || abs(p2-p1) > limitBd || abs(q2-q1) > limitBd
	}
	if filterLen >= 8 {
		q3, p3 = q(3), pp(3)
		mask = mask || abs(p3-p2) > limitBd || abs(q3-q2) > limitBd
	}
	if mask {
		return
	}
	thresholdBd := 1 << bd
	flat := false
	if filterSize >= 8 {
		m := abs(p1-p0) > thresholdBd || abs(q1-q0) > thresholdBd || abs(p2-p0) > thresholdBd || abs(q2-q0) > thresholdBd
		if filterLen >= 8 {
			m = m || abs(p3-p0) > thresholdBd || abs(q3-q0) > thresholdBd
		}
		flat = !m
	}
	flat2 := false
	if filterSize >= 16 {
		flat2 = !(abs(pp(6)-p0) > thresholdBd || abs(q(6)-q0) > thresholdBd ||
			abs(pp(5)-p0) > thresholdBd || abs(q(5)-q0) > thresholdBd ||
			abs(pp(4)-p0) > thresholdBd || abs(q(4)-q0) > thresholdBd)
	}
	switch {
	case filterSize == 4 || !flat:
		narrowFilter(pix, at, step, bitDepth, hev, p1, p0, q0, q1)
	case filterSize == 8 || !flat2:
		wideFilter(pix, at, step, plane, 3)
	default:
		wideFilter(pix, at, step, plane, 4)
	}
}

// narrowFilter is the narrow filter process (7.14.6.3).
func narrowFilter(pix []uint16, at, step, bitDepth int, hev bool, p1, p0, q0, q1 int) {
	lo, hi := -(1 << uint(bitDepth-1)), 1<<uint(bitDepth-1)-1
	c := func(v int) int { return clip3(lo, hi, v) }
	off := 0x80 << uint(bitDepth-8)
	ps1, ps0, qs0, qs1 := p1-off, p0-off, q0-off, q1-off
	filter := 0
	if hev {
		filter = c(ps1 - qs1)
	}
	filter = c(filter + 3*(qs0-ps0))
	filter1 := c(filter+4) >> 3
	filter2 := c(filter+3) >> 3
	pix[at] = uint16(c(qs0-filter1) + off)
	pix[at-step] = uint16(c(ps0+filter2) + off)
	if !hev {
		filter = round2(filter1, 1)
		pix[at+step] = uint16(c(qs1-filter) + off)
		pix[at-2*step] = uint16(c(ps1+filter) + off)
	}
}

// wideFilter is the wide filter process (7.14.6.4).
func wideFilter(pix []uint16, at, step, plane int, log2Size uint) {
	n, n2 := 6, 1
	if log2Size == 3 {
		if plane == 0 {
			n, n2 = 3, 0
		} else {
			n = 2
		}
	}
	var F [12]int
	for i := -n; i < n; i++ {
		t := 0
		for j := -n; j <= n; j++ {
			p := clip3(-(n + 1), n, i+j)
			tap := 1
			if abs(j) <= n2 {
				tap = 2
			}
			t += int(pix[at+p*step]) * tap
		}
		F[i+n] = round2(t, log2Size)
	}
	for i := -n; i < n; i++ {
		pix[at+i*step] = uint16(F[i+n])
	}
}
