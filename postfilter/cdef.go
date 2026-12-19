package postfilter

import (
	"math/bits"

	"github.com/go-avkit/av1/header"
	"github.com/go-videodsp/kernels/cdef"
)

var (
	cdefDivTable = [9]int{0, 840, 420, 280, 210, 168, 140, 120, 105}
	cdefPriTaps  = [2][2]int{{4, 2}, {3, 3}}
	cdefSecTaps  = [2][2]int{{2, 1}, {2, 1}}
)

// CDEF is the CDEF process (7.15). src is CurrFrame (after deblocking) and is
// not modified; dst receives CdefFrame over the whole decoded area.
func CDEF(fh *header.FrameHeader, f Format, in *Info, src, dst *[3]Plane) {
	for plane := 0; plane < f.NumPlanes; plane++ {
		subX, subY := 0, 0
		if plane > 0 {
			subX, subY = f.SubX, f.SubY
		}
		w, h := (in.MiCols*4)>>uint(subX), (in.MiRows*4)>>uint(subY)
		s, d := &src[plane], &dst[plane]
		for y := 0; y < h; y++ {
			copy(d.Pix[y*d.Stride:y*d.Stride+w], s.Pix[y*s.Stride:y*s.Stride+w])
		}
	}
	for r := 0; r < in.MiRows; r += 2 {
		for c := 0; c < in.MiCols; c += 2 {
			idx := int(in.CdefIdx[(r>>4)*in.CdefStride+(c>>4)])
			cdefBlock(fh, f, in, src, dst, r, c, idx)
		}
	}
}

// cdefBlock is the CDEF block process (7.15.1); the copy is done by CDEF.
func cdefBlock(fh *header.FrameHeader, f Format, in *Info, src, dst *[3]Plane, r, c, idx int) {
	if idx == -1 {
		return
	}
	coeffShift := uint(f.BitDepth - 8)
	m := r*in.MiCols + c
	if in.Skip[m] && in.Skip[m+in.MiCols] && in.Skip[m+1] && in.Skip[m+in.MiCols+1] {
		return
	}
	yDir, variance := cdefDirection(f, in, &src[0], r, c)
	priStr := fh.Cdef.YPriStrength[idx] << coeffShift
	secStr := fh.Cdef.YSecStrength[idx] << coeffShift
	dir := 0
	if priStr != 0 {
		dir = yDir
	}
	varStr := 0
	if variance>>6 != 0 {
		varStr = min(floorLog2(variance>>6), 12)
	}
	if variance != 0 {
		priStr = (priStr*(4+varStr) + 8) >> 4
	} else {
		priStr = 0
	}
	damping := fh.Cdef.Damping + int(coeffShift)
	cdefFilter(f, in, src, dst, 0, r, c, priStr, secStr, damping, dir)
	if f.NumPlanes == 1 {
		return
	}
	priStr = fh.Cdef.UVPriStrength[idx] << coeffShift
	secStr = fh.Cdef.UVSecStrength[idx] << coeffShift
	dir = 0
	if priStr != 0 {
		dir = int(CdefUvDir[f.SubX][f.SubY][yDir])
	}
	damping = fh.Cdef.Damping + int(coeffShift) - 1
	cdefFilter(f, in, src, dst, 1, r, c, priStr, secStr, damping, dir)
	cdefFilter(f, in, src, dst, 2, r, c, priStr, secStr, damping, dir)
}

// cdefDirection is the CDEF direction process (7.15.2), run by the kernels
// module (AVX2 or NEON where available); cdefDirectionRef is the spec
// algorithm it must equal.
func cdefDirection(f Format, in *Info, p *Plane, r, c int) (yDir, variance int) {
	return cdef.Direction(p.Pix, (r<<2)*p.Stride+(c<<2), p.Stride, f.BitDepth)
}

// cdefDirectionRef is the CDEF direction process (7.15.2) written out as in
// the specification; it is the oracle of the routed cdefDirection.
func cdefDirectionRef(f Format, in *Info, p *Plane, r, c int) (yDir, variance int) {
	var cost [8]int
	var partial [8][15]int
	x0, y0 := c<<2, r<<2
	for i := 0; i < 8; i++ {
		for j := 0; j < 8; j++ {
			x := int(p.Pix[(y0+i)*p.Stride+x0+j])>>uint(f.BitDepth-8) - 128
			partial[0][i+j] += x
			partial[1][i+j/2] += x
			partial[2][i] += x
			partial[3][3+i-j/2] += x
			partial[4][7+i-j] += x
			partial[5][3-i/2+j] += x
			partial[6][j] += x
			partial[7][i/2+j] += x
		}
	}
	for i := 0; i < 8; i++ {
		cost[2] += partial[2][i] * partial[2][i]
		cost[6] += partial[6][i] * partial[6][i]
	}
	cost[2] *= cdefDivTable[8]
	cost[6] *= cdefDivTable[8]
	for i := 0; i < 7; i++ {
		cost[0] += (partial[0][i]*partial[0][i] + partial[0][14-i]*partial[0][14-i]) * cdefDivTable[i+1]
		cost[4] += (partial[4][i]*partial[4][i] + partial[4][14-i]*partial[4][14-i]) * cdefDivTable[i+1]
	}
	cost[0] += partial[0][7] * partial[0][7] * cdefDivTable[8]
	cost[4] += partial[4][7] * partial[4][7] * cdefDivTable[8]
	for i := 1; i < 8; i += 2 {
		for j := 0; j < 4+1; j++ {
			cost[i] += partial[i][3+j] * partial[i][3+j]
		}
		cost[i] *= cdefDivTable[8]
		for j := 0; j < 4-1; j++ {
			cost[i] += (partial[i][j]*partial[i][j] + partial[i][10-j]*partial[i][10-j]) * cdefDivTable[2*j+2]
		}
	}
	bestCost := 0
	for i := 0; i < 8; i++ {
		if cost[i] > bestCost {
			bestCost = cost[i]
			yDir = i
		}
	}
	return yDir, (bestCost - cost[(yDir+4)&7]) >> 10
}

// constrain is the constrain function of 7.15.3.
func constrain(diff, threshold, damping int) int {
	return constrainWith(diff, threshold, constrainShift(threshold, damping))
}

// cdefFilter is the CDEF filter process (7.15.3).
func cdefFilter(f Format, in *Info, src, dst *[3]Plane, plane, r, c, priStr, secStr, damping, dir int) {
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.SubX, f.SubY
	}
	x0, y0 := (c*4)>>uint(subX), (r*4)>>uint(subY)
	w, h := 8>>uint(subX), 8>>uint(subY)
	s, d := &src[plane], &dst[plane]

	// cdef_get_at: a sample is available when the mode info block holding it
	// lies inside the frame (is_inside_filter_region), which is the same as
	// the sample lying inside the decoded area of the plane. The block and its
	// 2 sample margin (the largest offset of CdefDirections) are copied once
	// into a tile where an unavailable sample holds cdefNA, so the taps need
	// no coordinate arithmetic.
	pw, ph := (in.MiCols*4)>>uint(subX), (in.MiRows*4)>>uint(subY)
	var tile [cdefTileStride * cdefTileStride]uint16
	for ty := 0; ty < h+2*cdefMargin; ty++ {
		y := y0 + ty - cdefMargin
		row := tile[ty*cdefTileStride : ty*cdefTileStride+w+2*cdefMargin]
		if y < 0 || y >= ph {
			for tx := range row {
				row[tx] = cdefNA
			}
			continue
		}
		// samples of the row inside [0, pw): tx from lo to hi
		lo, hi := max(0, cdefMargin-x0), min(w+2*cdefMargin, pw-x0+cdefMargin)
		for tx := 0; tx < lo; tx++ {
			row[tx] = cdefNA
		}
		if hi > lo {
			copy(row[lo:hi], s.Pix[y*s.Stride+x0+lo-cdefMargin:])
		}
		for tx := max(hi, lo); tx < len(row); tx++ {
			row[tx] = cdefNA
		}
	}

	// The filter itself (7.15.3, from the tile) is the kernel of
	// github.com/go-videodsp/kernels/cdef: NEON or AVX2 where the CPU has
	// them, the portable form elsewhere, the same output in every case.
	cdef.Filter(d.Pix, y0*d.Stride+x0, d.Stride, tile[:], w, h, &cdef.Params{
		PriStrength: priStr, SecStrength: secStr, Damping: damping, Dir: dir, BitDepth: f.BitDepth,
	})
}

// cdefMargin is the largest offset of a tap from the sample, cdefTileStride
// the row length of the tile (an 8 sample block plus a margin on both sides)
// and cdefNA marks an unavailable sample: no sample of 12 bits reaches it.
const (
	cdefMargin     = cdef.Margin
	cdefTileStride = cdef.TileStride
	cdefNA         = cdef.NA
)

// constrainShift is the damping adjustment of 7.15.3, which depends on the
// strength and the damping only.
func constrainShift(threshold, damping int) int {
	if threshold == 0 {
		return damping
	}
	return max(0, damping-(bits.Len(uint(threshold))-1))
}

// constrainWith is constrain with the adjustment already computed. A zero
// threshold needs no branch: the upper clip bound is then <= 0.
func constrainWith(diff, threshold, shift int) int {
	a := abs(diff)
	v := min(a, max(0, threshold-(a>>uint(shift))))
	if diff < 0 {
		return -v
	}
	return v
}
