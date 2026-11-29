package postfilter

import "github.com/go-avkit/av1/header"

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

// cdefDirection is the CDEF direction process (7.15.2).
func cdefDirection(f Format, in *Info, p *Plane, r, c int) (yDir, variance int) {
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
	// The spec returns 0 first when threshold is 0. That case needs no
	// branch: the Clip3 upper argument is then <= 0 and its lower bound is 0.
	dampingAdj := max(0, damping-floorLog2(threshold))
	v := clip3(0, abs(diff), threshold-(abs(diff)>>uint(dampingAdj)))
	if diff < 0 {
		return -v
	}
	return v
}

// cdefFilter is the CDEF filter process (7.15.3).
func cdefFilter(f Format, in *Info, src, dst *[3]Plane, plane, r, c, priStr, secStr, damping, dir int) {
	coeffShift := uint(f.BitDepth - 8)
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.SubX, f.SubY
	}
	x0, y0 := (c*4)>>uint(subX), (r*4)>>uint(subY)
	w, h := 8>>uint(subX), 8>>uint(subY)
	s, d := &src[plane], &dst[plane]
	// cdef_get_at: a sample is available when the mode info block holding it
	// lies inside the frame (is_inside_filter_region).
	get := func(i, j, dir, k, sign int) (int, bool) {
		y := y0 + i + sign*int(CdefDirections[dir][k][0])
		x := x0 + j + sign*int(CdefDirections[dir][k][1])
		cr, cc := (y<<uint(subY))>>2, (x<<uint(subX))>>2
		if cc >= 0 && cc < in.MiCols && cr >= 0 && cr < in.MiRows {
			return int(s.Pix[y*s.Stride+x]), true
		}
		return 0, false
	}
	t := (priStr >> coeffShift) & 1
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			sum := 0
			x := int(s.Pix[(y0+i)*s.Stride+x0+j])
			mx, mn := x, x
			for k := 0; k < 2; k++ {
				for sign := -1; sign <= 1; sign += 2 {
					if p, ok := get(i, j, dir, k, sign); ok {
						sum += cdefPriTaps[t][k] * constrain(p-x, priStr, damping)
						mx, mn = max(p, mx), min(p, mn)
					}
					for dirOff := -2; dirOff <= 2; dirOff += 4 {
						if sv, ok := get(i, j, (dir+dirOff)&7, k, sign); ok {
							sum += cdefSecTaps[t][k] * constrain(sv-x, secStr, damping)
							mx, mn = max(sv, mx), min(sv, mn)
						}
					}
				}
			}
			neg := 0
			if sum < 0 {
				neg = 1
			}
			d.Pix[(y0+i)*d.Stride+x0+j] = uint16(clip3(mn, mx, x+((8+sum-neg)>>4)))
		}
	}
}
