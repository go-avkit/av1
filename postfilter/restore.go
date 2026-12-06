package postfilter

import "github.com/go-avkit/av1/header"

// Constants of 3 (loop restoration).
const (
	sgrprojPrjBits    = 7
	sgrprojRstBits    = 4
	sgrprojMtableBits = 20
	sgrprojRecipBits  = 12
	sgrprojSgrBits    = 8
)

// Restorer holds the scratch arrays of the loop restoration process so that
// restoring a frame allocates nothing after the first frame of a size.
type Restorer struct {
	a, b, flt0, flt1, inter []int32
	win, vs, vq             []int32
}

func growI32(s []int32, n int) []int32 {
	if cap(s) < n {
		return make([]int32, n)
	}
	return s[:n]
}

// lrBlock is the state shared by the sample fetches of one block (7.17.1).
type lrBlock struct {
	cur, cdef            *Plane
	planeEndX, planeEndY int
	stripeStart          int
	stripeEnd            int
	bitDepth             int
}

// source is the get source sample process (7.17.6).
func (b *lrBlock) source(x, y int) int {
	x = max(0, min(b.planeEndX, x))
	y = max(0, min(b.planeEndY, y))
	if y < b.stripeStart {
		y = max(b.stripeStart-2, y)
		return int(b.cur.Pix[y*b.cur.Stride+x])
	} else if y > b.stripeEnd {
		y = min(b.stripeEnd+2, y)
		return int(b.cur.Pix[y*b.cur.Stride+x])
	}
	return int(b.cdef.Pix[y*b.cdef.Stride+x])
}

// Restore is the loop restoration process (7.17). upCurr is UpscaledCurrFrame,
// upCdef is UpscaledCdefFrame and lr receives LrFrame, which is first set to a
// copy of upCdef. The spec's loop over 4x4 blocks is run over blocks that are
// one stripe high and one restoration unit wide, which the note in 7.17.1
// states gives the same output.
func (r *Restorer) Restore(fh *header.FrameHeader, f Format, in *Info, upCurr, upCdef, lr *[3]Plane) {
	for plane := 0; plane < f.NumPlanes; plane++ {
		w, h := PlaneDims(fh, f, plane)
		s, d := &upCdef[plane], &lr[plane]
		for y := 0; y < h; y++ {
			copy(d.Pix[y*d.Stride:y*d.Stride+w], s.Pix[y*s.Stride:y*s.Stride+w])
		}
	}
	if !fh.Lr.UsesLr {
		return
	}
	for plane := 0; plane < f.NumPlanes; plane++ {
		if fh.Lr.Type[plane] == header.RestoreNone {
			continue
		}
		subY := 0
		if plane > 0 {
			subY = f.SubY
		}
		planeW, planeH := PlaneDims(fh, f, plane)
		lp := &in.LR[plane]
		blk := lrBlock{cur: &upCurr[plane], cdef: &upCdef[plane], planeEndX: planeW - 1, planeEndY: planeH - 1, bitDepth: f.BitDepth}
		for stripe := 0; ; stripe++ {
			blk.stripeStart = (-8 + stripe*64) >> uint(subY)
			blk.stripeEnd = blk.stripeStart + (64 >> uint(subY)) - 1
			y0 := max(0, blk.stripeStart)
			if y0 > blk.planeEndY {
				break
			}
			y1 := min(blk.planeEndY, blk.stripeEnd)
			unitRow := min(lp.UnitRows-1, (y0+(8>>uint(subY)))/lp.UnitSize)
			for uc := 0; uc < lp.UnitCols; uc++ {
				x0 := uc * lp.UnitSize
				x1 := min(blk.planeEndX, (uc+1)*lp.UnitSize-1)
				if uc == lp.UnitCols-1 {
					x1 = blk.planeEndX
				}
				u := &lp.Units[unitRow*lp.UnitCols+uc]
				switch u.Type {
				case header.RestoreWiener:
					r.wiener(&blk, &lr[plane], u, x0, y0, x1-x0+1, y1-y0+1)
				case header.RestoreSgrproj:
					r.selfGuided(&blk, &lr[plane], u, x0, y0, x1-x0+1, y1-y0+1)
				}
			}
		}
	}
}

// wienerCoeff is the Wiener coefficient process (7.17.5).
func wienerCoeff(c [3]int8) (filter [7]int) {
	filter[3] = 128
	for i := 0; i < 3; i++ {
		filter[i] = int(c[i])
		filter[6-i] = int(c[i])
		filter[3] -= 2 * int(c[i])
	}
	return
}

// wiener is the Wiener filter process (7.17.4).
func (r *Restorer) wiener(b *lrBlock, out *Plane, u *LRUnit, x, y, w, h int) {
	round0, round1 := uint(3), uint(11)
	if b.bitDepth == 12 {
		round0, round1 = 5, 9
	}
	vfilter, hfilter := wienerCoeff(u.Wiener[0]), wienerCoeff(u.Wiener[1])
	r.inter = growI32(r.inter, (h+6)*w)
	offset := 1 << (uint(b.bitDepth) + filterBits - round0 - 1)
	limit := 1<<(uint(b.bitDepth)+1+filterBits-round0) - 1
	for rr := 0; rr < h+6; rr++ {
		for c := 0; c < w; c++ {
			s := 0
			for t := 0; t < 7; t++ {
				s += hfilter[t] * b.source(x+c+t-3, y+rr-3)
			}
			r.inter[rr*w+c] = int32(clip3(-offset, limit-offset, round2(s, round0)))
		}
	}
	maxV := 1<<uint(b.bitDepth) - 1
	for rr := 0; rr < h; rr++ {
		for c := 0; c < w; c++ {
			s := 0
			for t := 0; t < 7; t++ {
				s += vfilter[t] * int(r.inter[(rr+t)*w+c])
			}
			out.Pix[(y+rr)*out.Stride+x+c] = uint16(clip3(0, maxV, round2(s, round1)))
		}
	}
}

// selfGuided is the self guided filter process (7.17.2).
func (r *Restorer) selfGuided(b *lrBlock, out *Plane, u *LRUnit, x, y, w, h int) {
	set := int(u.SgrSet)
	r0, r1 := int(SgrParams[set][0]), int(SgrParams[set][2])
	r.flt0 = growI32(r.flt0, h*w)
	r.flt1 = growI32(r.flt1, h*w)
	if r0 != 0 {
		r.boxFilter(b, x, y, w, h, set, 0, r.flt0)
	}
	if r1 != 0 {
		r.boxFilter(b, x, y, w, h, set, 1, r.flt1)
	}
	w0, w1 := int(u.SgrXqd[0]), int(u.SgrXqd[1])
	w2 := 1<<sgrprojPrjBits - w0 - w1
	maxV := 1<<uint(b.bitDepth) - 1
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			uu := int(b.cdef.Pix[(y+i)*b.cdef.Stride+x+j]) << sgrprojRstBits
			v := w1 * uu
			if r0 != 0 {
				v += w0 * int(r.flt0[i*w+j])
			} else {
				v += w0 * uu
			}
			if r1 != 0 {
				v += w2 * int(r.flt1[i*w+j])
			} else {
				v += w2 * uu
			}
			s := round2(v, sgrprojRstBits+sgrprojPrjBits)
			out.Pix[(y+i)*out.Stride+x+j] = uint16(clip3(0, maxV, s))
		}
	}
}

// boxFilter is the box filter process (7.17.3); it writes the h x w output F.
func (r *Restorer) boxFilter(b *lrBlock, x, y, w, h, set, pass int, F []int32) {
	rad := int(SgrParams[set][pass*2])
	eps := int64(SgrParams[set][pass*2+1])
	aw := w + 2
	r.a = growI32(r.a, (h+2)*aw)
	r.b = growI32(r.b, (h+2)*aw)
	n := int64((2*rad + 1) * (2*rad + 1))
	n2e := n * n * eps
	s := ((1 << sgrprojMtableBits) + n2e/2) / n2e
	oneOverN := ((1 << sgrprojRecipBits) + n/2) / n
	bd := uint(b.bitDepth - 8)
	// The source samples of the whole window (the block, a margin of 1 for the
	// a and b arrays, and rad more for the box) are fetched once; the box sums
	// are then running sums, a vertical one per column and a horizontal one on
	// it, instead of (2*rad+1)^2 fetches per position. Sums of up to 25 squares
	// of 12 bit samples fit in an int32.
	span := 2*rad + 1
	ww, wh := w+2+2*rad, h+2+2*rad
	r.win = growI32(r.win, ww*wh)
	r.vs = growI32(r.vs, ww)
	r.vq = growI32(r.vq, ww)
	win, vs, vq := r.win, r.vs, r.vq
	for yy := 0; yy < wh; yy++ {
		row := win[yy*ww : (yy+1)*ww]
		for xx := range row {
			row[xx] = int32(b.source(x+xx-1-rad, y+yy-1-rad))
		}
	}
	for ri := 0; ri < h+2; ri++ {
		if ri == 0 {
			clear(vs)
			clear(vq)
			for d := 0; d < span; d++ {
				for c, v := range win[d*ww : (d+1)*ww] {
					vs[c] += v
					vq[c] += v * v
				}
			}
		} else {
			add := win[(ri+2*rad)*ww : (ri+2*rad+1)*ww]
			sub := win[(ri-1)*ww : ri*ww]
			for c := range vs {
				vs[c] += add[c] - sub[c]
				vq[c] += add[c]*add[c] - sub[c]*sub[c]
			}
		}
		// pass 0 reads the a and b rows i with i odd only (row ri = i+1)
		if pass == 0 && ri&1 == 1 {
			continue
		}
		var sb, sq int32
		for c := 0; c < span; c++ {
			sb += vs[c]
			sq += vq[c]
		}
		for j := 0; j < w+2; j++ {
			if j > 0 {
				sb += vs[j+2*rad] - vs[j-1]
				sq += vq[j+2*rad] - vq[j-1]
			}
			bb := int64(sb)
			a := (int64(sq) + 1<<(2*bd)>>1) >> (2 * bd)
			d := (bb + 1<<bd>>1) >> bd
			p := max(0, a*n-d*d)
			z := (p*s + 1<<(sgrprojMtableBits-1)) >> sgrprojMtableBits
			var a2 int64
			switch {
			case z >= 255:
				a2 = 256
			case z == 0:
				a2 = 1
			default:
				a2 = ((z << sgrprojSgrBits) + z/2) / (z + 1)
			}
			b2 := ((1 << sgrprojSgrBits) - a2) * bb * oneOverN
			r.a[ri*aw+j] = int32(a2)
			r.b[ri*aw+j] = int32((b2 + 1<<(sgrprojRecipBits-1)) >> sgrprojRecipBits)
		}
	}
	for i := 0; i < h; i++ {
		shift := uint(5)
		if pass == 0 && i&1 == 1 {
			shift = 4
		}
		for j := 0; j < w; j++ {
			var a, bb int64
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					var weight int64
					if pass == 0 {
						if (i+dy)&1 != 0 {
							weight = 5
							if dx == 0 {
								weight = 6
							}
						}
					} else {
						weight = 3
						if dx == 0 || dy == 0 {
							weight = 4
						}
					}
					a += weight * int64(r.a[(i+dy+1)*aw+j+dx+1])
					bb += weight * int64(r.b[(i+dy+1)*aw+j+dx+1])
				}
			}
			v := a*int64(b.cdef.Pix[(y+i)*b.cdef.Stride+x+j]) + bb
			sh := sgrprojSgrBits + shift - sgrprojRstBits
			F[i*w+j] = int32((v + 1<<(sh-1)) >> sh)
		}
	}
}
