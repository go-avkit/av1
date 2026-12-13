package postfilter

import (
	"fmt"

	"github.com/go-avkit/av1/header"
	"github.com/go-videodsp/kernels/looprestoration"
)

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
	win     []uint16 // the (w+6) x (h+6) source window of a block
	tmp     []int16  // Wiener intermediate
	scratch []int32  // self guided a and b arrays
}

// checkRestorationUnits refuses a restoration unit size
// other than 32, 64, 128 or 256 (5.9.20) for a plane that is restored. The
// last unit of a row or column is at most 1.5 times the size (5.9.20, 7.17), which is the
// 384 samples the kernels accept; a larger size would panic in them.
func checkRestorationUnits(fh *header.FrameHeader, f Format, in *Info) error {
	if !fh.Lr.UsesLr {
		return nil
	}
	for pl := 0; pl < f.NumPlanes; pl++ {
		if fh.Lr.Type[pl] == header.RestoreNone {
			continue
		}
		if s := in.LR[pl].UnitSize; s != 32 && s != 64 && s != 128 && s != RestorationTileSizeMax {
			return fmt.Errorf("%w: plane %d has %d", ErrRestorationUnit, pl, s)
		}
		lp := &in.LR[pl]
		w, _ := PlaneDims(fh, f, pl)
		if lp.UnitCols < 1 || lp.UnitRows < 1 {
			return fmt.Errorf("%w: plane %d has %dx%d units", ErrRestorationUnit, pl, lp.UnitCols, lp.UnitRows)
		}
		// The last unit of a row runs to the plane edge. UnitCols-1 is compared
		// with w/UnitSize first so that the product below is at most w and cannot
		// wrap a 32-bit int.
		if lp.UnitCols-1 > w/lp.UnitSize {
			return fmt.Errorf("%w: plane %d last unit starts past the plane edge (%d columns of %d)", ErrRestorationUnit, pl, lp.UnitCols, lp.UnitSize)
		}
		if last := w - (lp.UnitCols-1)*lp.UnitSize; last < 1 || last > looprestoration.WienerMaxWidth {
			return fmt.Errorf("%w: plane %d last unit is %d samples wide", ErrRestorationUnit, pl, last)
		}
		if lp.UnitRows > len(lp.Units)/lp.UnitCols {
			return fmt.Errorf("%w: plane %d has %dx%d units in a table of %d", ErrRestorationUnit, pl, lp.UnitCols, lp.UnitRows, len(lp.Units))
		}
		for i := range lp.Units[:lp.UnitRows*lp.UnitCols] {
			if err := checkUnitContents(&lp.Units[i], pl); err != nil {
				return fmt.Errorf("%w: plane %d unit %d: %v", ErrRestorationUnit, pl, i, err)
			}
		}
	}
	return nil
}

// Ranges of the unit coefficients (5.11.58): Wiener_Taps_Min/Max and
// Sgrproj_Xqd_Min/Max; the self guided set takes SGRPROJ_PARAMS_BITS = 4 bits.
var (
	wienerTapsMin = [3]int8{-5, -23, -17}
	wienerTapsMax = [3]int8{10, 8, 46}
	sgrXqdMin     = [2]int8{-96, -32}
	sgrXqdMax     = [2]int8{31, 95}
)

// checkUnitContents refuses a unit whose type is not RESTORE_NONE,
// RESTORE_WIENER or RESTORE_SGRPROJ (the mapped LrType) or whose coefficients
// for that type are outside the ranges the bitstream can code; the kernels
// index tables with them and would panic. It also refuses what read_lr_unit
// (5.11.58) never produces: tap 0 of a chroma Wiener filter is always 0, and
// the first weight is 0 for a self guided set whose r0 is 0 (sets 10 to 13),
// and the second weight is the derived clip3(-32, 95, 128 - first) when r1 is
// 0 (sets 14 and 15).
func checkUnitContents(u *LRUnit, plane int) error {
	switch u.Type {
	case header.RestoreNone:
	case header.RestoreWiener:
		for pass := range u.Wiener {
			for j, v := range u.Wiener[pass] {
				if v < wienerTapsMin[j] || v > wienerTapsMax[j] {
					return fmt.Errorf("wiener tap [%d][%d] is %d, outside %d..%d", pass, j, v, wienerTapsMin[j], wienerTapsMax[j])
				}
			}
			if plane > 0 && u.Wiener[pass][0] != 0 {
				return fmt.Errorf("chroma wiener tap [%d][0] is %d, not 0", pass, u.Wiener[pass][0])
			}
		}
	case header.RestoreSgrproj:
		if int(u.SgrSet) >= len(SgrParams) {
			return fmt.Errorf("self guided set %d", u.SgrSet)
		}
		if SgrParams[u.SgrSet][0] == 0 && u.SgrXqd[0] != 0 {
			return fmt.Errorf("self guided set %d has r0 = 0 and a first weight of %d, not 0", u.SgrSet, u.SgrXqd[0])
		}
		for i, v := range u.SgrXqd {
			if v < sgrXqdMin[i] || v > sgrXqdMax[i] {
				return fmt.Errorf("self guided weight %d is %d, outside %d..%d", i, v, sgrXqdMin[i], sgrXqdMax[i])
			}
		}
		if SgrParams[u.SgrSet][2] == 0 {
			// r1 = 0: the second weight is derived, not read (5.11.58).
			want := min(max((1<<sgrprojPrjBits)-int(u.SgrXqd[0]), int(sgrXqdMin[1])), int(sgrXqdMax[1]))
			if int(u.SgrXqd[1]) != want {
				return fmt.Errorf("self guided set %d has r1 = 0 and a second weight of %d, not the derived %d", u.SgrSet, u.SgrXqd[1], want)
			}
		}
	default:
		return fmt.Errorf("unit type %d", u.Type)
	}
	return nil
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

// window fills win, of (w+6) columns and (h+6) rows, with the samples
// source(x+c-3, y+r-3): the window the looprestoration kernels filter. It is
// source applied to a whole row at a time, the row clamped and its plane chosen
// once and the columns that need no clamping copied.
func (b *lrBlock) window(win []uint16, x, y, w, h int) {
	n := w + 6
	left := min(n, max(0, 3-x))
	right := max(left, min(n, b.planeEndX-(x-3)+1))
	for r := 0; r < h+6; r++ {
		yy := max(0, min(b.planeEndY, y+r-3))
		p := b.cdef
		if yy < b.stripeStart {
			yy = max(b.stripeStart-2, yy)
			p = b.cur
		} else if yy > b.stripeEnd {
			yy = min(b.stripeEnd+2, yy)
			p = b.cur
		}
		row := p.Pix[yy*p.Stride : yy*p.Stride+b.planeEndX+1]
		d := win[r*n : (r+1)*n]
		for i := 0; i < left; i++ {
			d[i] = row[0]
		}
		copy(d[left:right], row[x-3+left:x-3+right])
		for i := right; i < n; i++ {
			d[i] = row[b.planeEndX]
		}
	}
}

// Restore is the loop restoration process (7.17). upCurr is UpscaledCurrFrame,
// upCdef is UpscaledCdefFrame and lr receives LrFrame, which is first set to a
// copy of upCdef. The spec's loop over 4x4 blocks is run over blocks that are
// one stripe high and one restoration unit wide, which the note in 7.17.1
// states gives the same output.
//
// Precondition: the unit size of every restored plane is in
// 32, 64, 128 or 256 and its unit table covers the plane; Pipeline.Run checks it and returns
// ErrRestorationUnit, Restore itself panics (in the kernels) otherwise.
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

// fillWindow sizes r.win for a w x h block at (x, y), fills it and returns it.
func (r *Restorer) fillWindow(b *lrBlock, x, y, w, h int) []uint16 {
	n := (w + 6) * (h + 6)
	if cap(r.win) < n {
		r.win = make([]uint16, n)
	}
	r.win = r.win[:n]
	b.window(r.win, x, y, w, h)
	return r.win
}

// wiener is the Wiener filter process (7.17.4), run by the looprestoration
// kernel on the block's source window. The samples of the window come from the
// decoded frame, below 1 << BitDepth, which the kernel requires.
func (r *Restorer) wiener(b *lrBlock, out *Plane, u *LRUnit, x, y, w, h int) {
	vf, hf := wienerCoeff(u.Wiener[0]), wienerCoeff(u.Wiener[1])
	p := looprestoration.WienerParams{BitDepth: b.bitDepth}
	for i := range vf {
		p.VFilter[i], p.HFilter[i] = int16(vf[i]), int16(hf[i])
	}
	if need := (h + 6) * w; cap(r.tmp) < need {
		r.tmp = make([]int16, need)
	}
	win := r.fillWindow(b, x, y, w, h)
	looprestoration.Wiener(out.Pix[y*out.Stride+x:], out.Stride, win, w+6, w, h, &p, r.tmp)
}

// selfGuided is the self guided filter process (7.17.2), run by the
// looprestoration kernel on the block's source window.
func (r *Restorer) selfGuided(b *lrBlock, out *Plane, u *LRUnit, x, y, w, h int) {
	set := int(u.SgrSet)
	p := looprestoration.SelfGuidedParams{
		Radius:   [2]int{int(SgrParams[set][0]), int(SgrParams[set][2])},
		Eps:      [2]int{int(SgrParams[set][1]), int(SgrParams[set][3])},
		W0:       int(u.SgrXqd[0]),
		W1:       int(u.SgrXqd[1]),
		BitDepth: b.bitDepth,
	}
	if need := looprestoration.SelfGuidedScratch(w, h); cap(r.scratch) < need {
		r.scratch = make([]int32, need)
	}
	win := r.fillWindow(b, x, y, w, h)
	looprestoration.SelfGuided(out.Pix[y*out.Stride+x:], out.Stride, win, w+6, w, h, &p, r.scratch)
}
