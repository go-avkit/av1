package recon

// Intra prediction modes, in specification numbering.
const (
	DC_PRED = iota
	V_PRED
	H_PRED
	D45_PRED
	D135_PRED
	D113_PRED
	D157_PRED
	D203_PRED
	D67_PRED
	SMOOTH_PRED
	SMOOTH_V_PRED
	SMOOTH_H_PRED
	PAETH_PRED
	UV_CFL_PRED
)

// IsDirectional is is_directional_mode of the specification.
func IsDirectional(mode int) bool { return mode >= V_PRED && mode <= D67_PRED }

// IntraParams carries the inputs of predict_intra (7.11.2.1) that are not the
// frame itself. FilterType is the output of the intra filter type process
// (7.11.2.8), which needs mode-info the caller owns.
type IntraParams struct {
	X, Y                          int // top-left sample of the transform block
	Log2W, Log2H                  int
	MaxX, MaxY                    int // largest valid coordinates of the plane
	Mode                          int
	AngleDelta                    int // AngleDeltaY or AngleDeltaUV
	UseFilterIntra                bool
	FilterIntraMode               int
	EnableEdgeFilter              bool
	FilterType                    int
	HaveLeft, HaveAbove           bool
	HaveAboveRight, HaveBelowLeft bool
	BitDepth                      int
}

// The edge arrays hold AboveRow and LeftCol with the specification's negative
// indices: index i of the specification is at edgeOff+i. The process reads
// indices -2 .. w+h (at most 129) of an edge, and an upsampled edge only
// exists for w+h <= 16, so edgeLen covers every case with a margin.
const (
	edgeOff = 16
	edgeLen = edgeOff + 129 + 15
)

type edgeBuf [edgeLen]int32

func round2s(x int, n uint) int {
	if x >= 0 {
		return (x + (1<<n)>>1) >> n
	}
	return -((-x + (1<<n)>>1) >> n)
}

func rnd2(x int, n uint) int { return (x + (1<<n)>>1) >> n }

func smWeights(log2 int) []uint8 {
	switch log2 {
	case 2:
		return SmWeightsTx4x4[:]
	case 3:
		return SmWeightsTx8x8[:]
	case 4:
		return SmWeightsTx16x16[:]
	case 5:
		return SmWeightsTx32x32[:]
	}
	return SmWeightsTx64x64[:]
}

// PredictIntra is predict_intra: it predicts the w x h block at (p.X, p.Y) of
// the plane pl (row stride stride) and writes the prediction into it. The
// caller supplies reconstructed neighbours in pl exactly as CurrFrame holds
// them. For plane > 0, filter intra is never used: pass UseFilterIntra false.
func PredictIntra[P Pixel](pl []P, stride int, p IntraParams) {
	w, h := 1<<p.Log2W, 1<<p.Log2H
	x, y := p.X, p.Y
	bd := p.BitDepth
	maxV := 1<<bd - 1

	var above, left edgeBuf
	n := w + h
	ab := above[edgeOff : edgeOff+n]
	lf := left[edgeOff : edgeOff+n]
	switch {
	case !p.HaveAbove && p.HaveLeft:
		v := int32(pl[y*stride+x-1])
		for i := range ab {
			ab[i] = v
		}
	case !p.HaveAbove:
		v := int32(1<<(bd-1) - 1)
		for i := range ab {
			ab[i] = v
		}
	default:
		ext := w
		if p.HaveAboveRight {
			ext = 2 * w
		}
		lim := min(p.MaxX, x+ext-1)
		row := pl[(y-1)*stride:]
		m := min(n, lim-x+1)
		for i := 0; i < m; i++ {
			ab[i] = int32(row[x+i])
		}
		v := int32(row[lim])
		for i := m; i < n; i++ {
			ab[i] = v
		}
	}
	switch {
	case !p.HaveLeft && p.HaveAbove:
		v := int32(pl[(y-1)*stride+x])
		for i := range lf {
			lf[i] = v
		}
	case !p.HaveLeft:
		v := int32(1<<(bd-1) + 1)
		for i := range lf {
			lf[i] = v
		}
	default:
		ext := h
		if p.HaveBelowLeft {
			ext = 2 * h
		}
		lim := min(p.MaxY, y+ext-1)
		m := min(n, lim-y+1)
		for i := 0; i < m; i++ {
			lf[i] = int32(pl[(y+i)*stride+x-1])
		}
		v := int32(pl[lim*stride+x-1])
		for i := m; i < n; i++ {
			lf[i] = v
		}
	}
	var tl int32
	switch {
	case p.HaveAbove && p.HaveLeft:
		tl = int32(pl[(y-1)*stride+x-1])
	case p.HaveAbove:
		tl = int32(pl[(y-1)*stride+x])
	case p.HaveLeft:
		tl = int32(pl[y*stride+x-1])
	default:
		tl = 1 << (bd - 1)
	}
	above[edgeOff-1], left[edgeOff-1] = tl, tl

	switch {
	case p.UseFilterIntra:
		recursive(pl, stride, p, w, h, &above, &left)
	case IsDirectional(p.Mode):
		directional(pl, stride, p, w, h, &above, &left)
	case p.Mode == SMOOTH_PRED:
		wx, wy := smWeights(p.Log2W), smWeights(p.Log2H)
		bl, tr := int(lf[h-1]), int(ab[w-1])
		for i := 0; i < h; i++ {
			row := pl[(y+i)*stride+x : (y+i)*stride+x+w]
			wyi, li := int(wy[i]), int(lf[i])
			c := (256-wyi)*bl + 256
			for j := range row {
				wxj := int(wx[j])
				s := wyi*int(ab[j]) + c + wxj*li + (256-wxj)*tr
				row[j] = P(s >> 9)
			}
		}
	case p.Mode == SMOOTH_V_PRED:
		wy := smWeights(p.Log2H)
		bl := int(lf[h-1])
		for i := 0; i < h; i++ {
			row := pl[(y+i)*stride+x : (y+i)*stride+x+w]
			wyi := int(wy[i])
			c := (256-wyi)*bl + 128
			for j := range row {
				row[j] = P((wyi*int(ab[j]) + c) >> 8)
			}
		}
	case p.Mode == SMOOTH_H_PRED:
		wx := smWeights(p.Log2W)
		tr := int(ab[w-1])
		for i := 0; i < h; i++ {
			row := pl[(y+i)*stride+x : (y+i)*stride+x+w]
			li := int(lf[i])
			for j := range row {
				wxj := int(wx[j])
				row[j] = P((wxj*li + (256-wxj)*tr + 128) >> 8)
			}
		}
	case p.Mode == DC_PRED:
		v := 1 << (bd - 1)
		sum := 0
		switch {
		case p.HaveLeft && p.HaveAbove:
			for k := 0; k < h; k++ {
				sum += int(lf[k])
			}
			for k := 0; k < w; k++ {
				sum += int(ab[k])
			}
			v = (sum + (w+h)>>1) / (w + h)
		case p.HaveLeft:
			for k := 0; k < h; k++ {
				sum += int(lf[k])
			}
			v = min(maxV, (sum+h>>1)>>p.Log2H)
		case p.HaveAbove:
			for k := 0; k < w; k++ {
				sum += int(ab[k])
			}
			v = min(maxV, (sum+w>>1)>>p.Log2W)
		}
		for i := 0; i < h; i++ {
			row := pl[(y+i)*stride+x : (y+i)*stride+x+w]
			for j := range row {
				row[j] = P(v)
			}
		}
	default: // PAETH_PRED
		t := int(tl)
		for i := 0; i < h; i++ {
			row := pl[(y+i)*stride+x : (y+i)*stride+x+w]
			li := int(lf[i])
			for j := range row {
				aj := int(ab[j])
				base := aj + li - t
				pL, pT, pTL := iabs(base-li), iabs(base-aj), iabs(base-t)
				switch {
				case pL <= pT && pL <= pTL:
					row[j] = P(li)
				case pT <= pTL:
					row[j] = P(aj)
				default:
					row[j] = P(t)
				}
			}
		}
	}
}

func iabs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// recursive is 7.11.2.3.
func recursive[P Pixel](pl []P, stride int, p IntraParams, w, h int, above, left *edgeBuf) {
	maxV := 1<<p.BitDepth - 1
	taps := &IntraFilterTaps[p.FilterIntraMode]
	for i2 := 0; i2 < h>>1; i2++ {
		y0 := p.Y + i2<<1
		for j4 := 0; j4 < w>>2; j4++ {
			x0 := p.X + j4<<2
			var pp [7]int
			if i2 == 0 {
				for i := 0; i < 5; i++ {
					pp[i] = int(above[edgeOff+j4<<2+i-1])
				}
			} else {
				r := pl[(y0-1)*stride:]
				for i := 0; i < 5; i++ {
					if j4 == 0 && i == 0 {
						pp[0] = int(left[edgeOff+i2<<1-1])
					} else {
						pp[i] = int(r[x0+i-1])
					}
				}
			}
			if j4 == 0 {
				pp[5] = int(left[edgeOff+i2<<1])
				pp[6] = int(left[edgeOff+i2<<1+1])
			} else {
				pp[5] = int(pl[y0*stride+x0-1])
				pp[6] = int(pl[(y0+1)*stride+x0-1])
			}
			for i1 := 0; i1 < 2; i1++ {
				row := pl[(y0+i1)*stride+x0 : (y0+i1)*stride+x0+4]
				for j1 := 0; j1 < 4; j1++ {
					t := &taps[i1<<2+j1]
					pr := int(t[0])*pp[0] + int(t[1])*pp[1] + int(t[2])*pp[2] + int(t[3])*pp[3] +
						int(t[4])*pp[4] + int(t[5])*pp[5] + int(t[6])*pp[6]
					row[j1] = P(min(maxV, max(0, round2s(pr, 4))))
				}
			}
		}
	}
}

func edgeStrength(w, h, filterType, delta int) int {
	d, wh := iabs(delta), w+h
	s := 0
	if filterType == 0 {
		switch {
		case wh <= 8:
			if d >= 56 {
				s = 1
			}
		case wh <= 16:
			if d >= 40 {
				s = 1
			}
		case wh <= 24:
			if d >= 8 {
				s = 1
			}
			if d >= 16 {
				s = 2
			}
			if d >= 32 {
				s = 3
			}
		case wh <= 32:
			s = 1
			if d >= 4 {
				s = 2
			}
			if d >= 32 {
				s = 3
			}
		default:
			s = 3
		}
		return s
	}
	switch {
	case wh <= 8:
		if d >= 40 {
			s = 1
		}
		if d >= 64 {
			s = 2
		}
	case wh <= 16:
		if d >= 20 {
			s = 1
		}
		if d >= 48 {
			s = 2
		}
	case wh <= 24:
		if d >= 4 {
			s = 3
		}
	default:
		s = 3
	}
	return s
}

func useUpsample(w, h, filterType, delta int) int {
	d, wh := iabs(delta), w+h
	switch {
	case d <= 0 || d >= 40:
		return 0
	case filterType == 0:
		if wh <= 16 {
			return 1
		}
	default:
		if wh <= 8 {
			return 1
		}
	}
	return 0
}

// edgeFilter is 7.11.2.12 on buf, whose index -1 is at edgeOff-1.
func edgeFilter(buf *edgeBuf, sz, strength int) {
	if strength == 0 {
		return
	}
	var edge [edgeLen]int32
	copy(edge[:sz], buf[edgeOff-1:edgeOff-1+sz])
	k := &IntraEdgeKernel[strength-1]
	k0, k1, k2, k3, k4 := int32(k[0]), int32(k[1]), int32(k[2]), int32(k[3]), int32(k[4])
	for i := 1; i < sz; i++ {
		a, b := max(0, i-2), max(0, i-1)
		d, e := min(sz-1, i+1), min(sz-1, i+2)
		s := k0*edge[a] + k1*edge[b] + k2*edge[i] + k3*edge[d] + k4*edge[e]
		buf[edgeOff+i-1] = (s + 8) >> 4
	}
}

// edgeUpsample is 7.11.2.11.
func edgeUpsample(buf *edgeBuf, numPx int, maxV int32) {
	var dup [edgeLen]int32
	dup[0] = buf[edgeOff-1]
	for i := -1; i < numPx; i++ {
		dup[i+2] = buf[edgeOff+i]
	}
	dup[numPx+2] = buf[edgeOff+numPx-1]
	buf[edgeOff-2] = dup[0]
	for i := 0; i < numPx; i++ {
		s := -dup[i] + 9*dup[i+1] + 9*dup[i+2] - dup[i+3]
		s = min(maxV, max(0, (s+8)>>4))
		buf[edgeOff+2*i-1] = s
		buf[edgeOff+2*i] = dup[i+2]
	}
}

// directional is 7.11.2.4.
func directional[P Pixel](pl []P, stride int, p IntraParams, w, h int, above, left *edgeBuf) {
	pAngle := int(ModeToAngle[p.Mode]) + p.AngleDelta*3
	upA, upL := 0, 0
	maxV := int32(1)<<p.BitDepth - 1
	if p.EnableEdgeFilter {
		if pAngle != 90 && pAngle != 180 {
			if pAngle > 90 && pAngle < 180 && w+h >= 24 {
				s := left[edgeOff]*5 + above[edgeOff-1]*6 + above[edgeOff]*5
				c := (s + 8) >> 4
				left[edgeOff-1], above[edgeOff-1] = c, c
			}
			if p.HaveAbove {
				st := edgeStrength(w, h, p.FilterType, pAngle-90)
				numPx := min(w, p.MaxX-p.X+1) + 1
				if pAngle < 90 {
					numPx += h
				}
				edgeFilter(above, numPx, st)
			}
			if p.HaveLeft {
				st := edgeStrength(w, h, p.FilterType, pAngle-180)
				numPx := min(h, p.MaxY-p.Y+1) + 1
				if pAngle > 180 {
					numPx += w
				}
				edgeFilter(left, numPx, st)
			}
		}
		upA = useUpsample(w, h, p.FilterType, pAngle-90)
		if upA == 1 {
			n := w
			if pAngle < 90 {
				n += h
			}
			edgeUpsample(above, n, maxV)
		}
		upL = useUpsample(w, h, p.FilterType, pAngle-180)
		if upL == 1 {
			n := h
			if pAngle > 180 {
				n += w
			}
			edgeUpsample(left, n, maxV)
		}
	}
	var dx, dy int
	if pAngle < 90 {
		dx = int(DrIntraDerivative[pAngle])
	} else if pAngle > 90 && pAngle < 180 {
		dx = int(DrIntraDerivative[180-pAngle])
	}
	if pAngle > 90 && pAngle < 180 {
		dy = int(DrIntraDerivative[pAngle-90])
	} else if pAngle > 180 {
		dy = int(DrIntraDerivative[270-pAngle])
	}
	ab := above[edgeOff-2:] // ab[k+2] is AboveRow[k]
	lf := left[edgeOff-2:]
	switch {
	case pAngle < 90:
		maxBase := (w + h - 1) << upA
		fill := P(ab[maxBase+2])
		for i := 0; i < h; i++ {
			idx := (i + 1) * dx
			base := idx >> (6 - upA)
			shift := int32((idx << upA >> 1) & 0x1F)
			row := pl[(p.Y+i)*stride+p.X : (p.Y+i)*stride+p.X+w]
			j := 0
			for ; j < w && base < maxBase; j++ {
				row[j] = P((ab[base+2]*(32-shift) + ab[base+3]*shift + 16) >> 5)
				base += 1 << upA
			}
			for ; j < w; j++ {
				row[j] = fill
			}
		}
	case pAngle > 90 && pAngle < 180:
		for i := 0; i < h; i++ {
			row := pl[(p.Y+i)*stride+p.X : (p.Y+i)*stride+p.X+w]
			ix := -(i + 1) * dx
			for j := range row {
				idx := j<<6 + ix
				base := idx >> (6 - upA)
				if base >= -(1 << upA) {
					shift := int32((idx << upA >> 1) & 0x1F)
					row[j] = P((ab[base+2]*(32-shift) + ab[base+3]*shift + 16) >> 5)
				} else {
					idy := i<<6 - (j+1)*dy
					base = idy >> (6 - upL)
					shift := int32((idy << upL >> 1) & 0x1F)
					row[j] = P((lf[base+2]*(32-shift) + lf[base+3]*shift + 16) >> 5)
				}
			}
		}
	case pAngle > 180:
		var bj [64]int
		var sj [64]int32
		for j := 0; j < w; j++ {
			idx := (j + 1) * dy
			bj[j] = idx >> (6 - upL)
			sj[j] = int32((idx << upL >> 1) & 0x1F)
		}
		for i := 0; i < h; i++ {
			row := pl[(p.Y+i)*stride+p.X : (p.Y+i)*stride+p.X+w]
			io := i << upL
			for j := range row {
				b, s := bj[j]+io, sj[j]
				row[j] = P((lf[b+2]*(32-s) + lf[b+3]*s + 16) >> 5)
			}
		}
	case pAngle == 90:
		for i := 0; i < h; i++ {
			row := pl[(p.Y+i)*stride+p.X : (p.Y+i)*stride+p.X+w]
			for j := range row {
				row[j] = P(ab[j+2])
			}
		}
	default:
		for i := 0; i < h; i++ {
			row := pl[(p.Y+i)*stride+p.X : (p.Y+i)*stride+p.X+w]
			v := P(lf[i+2])
			for j := range row {
				row[j] = v
			}
		}
	}
}
