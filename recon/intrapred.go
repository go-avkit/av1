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

const (
	edgeOff = 16 // AboveRow[-16..] addressable; the process uses down to -2
	edgeLen = edgeOff + 2*128 + 32
)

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
	at := func(r, c int) int { return int(pl[r*stride+c]) }

	var above, left [edgeLen]int
	n := w + h
	switch {
	case !p.HaveAbove && p.HaveLeft:
		for i := 0; i < n; i++ {
			above[edgeOff+i] = at(y, x-1)
		}
	case !p.HaveAbove:
		for i := 0; i < n; i++ {
			above[edgeOff+i] = 1<<(bd-1) - 1
		}
	default:
		ext := w
		if p.HaveAboveRight {
			ext = 2 * w
		}
		lim := min(p.MaxX, x+ext-1)
		for i := 0; i < n; i++ {
			above[edgeOff+i] = at(y-1, min(lim, x+i))
		}
	}
	switch {
	case !p.HaveLeft && p.HaveAbove:
		for i := 0; i < n; i++ {
			left[edgeOff+i] = at(y-1, x)
		}
	case !p.HaveLeft:
		for i := 0; i < n; i++ {
			left[edgeOff+i] = 1<<(bd-1) + 1
		}
	default:
		ext := h
		if p.HaveBelowLeft {
			ext = 2 * h
		}
		lim := min(p.MaxY, y+ext-1)
		for i := 0; i < n; i++ {
			left[edgeOff+i] = at(min(lim, y+i), x-1)
		}
	}
	switch {
	case p.HaveAbove && p.HaveLeft:
		above[edgeOff-1] = at(y-1, x-1)
	case p.HaveAbove:
		above[edgeOff-1] = at(y-1, x)
	case p.HaveLeft:
		above[edgeOff-1] = at(y, x-1)
	default:
		above[edgeOff-1] = 1 << (bd - 1)
	}
	left[edgeOff-1] = above[edgeOff-1]

	put := func(i, j, v int) { pl[(y+i)*stride+x+j] = P(v) }
	A := func(i int) int { return above[edgeOff+i] }
	L := func(i int) int { return left[edgeOff+i] }

	switch {
	case p.UseFilterIntra:
		recursive(pl, stride, p, w, h, A, L)
	case IsDirectional(p.Mode):
		directional(pl, stride, p, w, h, &above, &left)
	case p.Mode == SMOOTH_PRED:
		wx, wy := smWeights(p.Log2W), smWeights(p.Log2H)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				s := int(wy[i])*A(j) + (256-int(wy[i]))*L(h-1) + int(wx[j])*L(i) + (256-int(wx[j]))*A(w-1)
				put(i, j, rnd2(s, 9))
			}
		}
	case p.Mode == SMOOTH_V_PRED:
		wy := smWeights(p.Log2H)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				put(i, j, rnd2(int(wy[i])*A(j)+(256-int(wy[i]))*L(h-1), 8))
			}
		}
	case p.Mode == SMOOTH_H_PRED:
		wx := smWeights(p.Log2W)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				put(i, j, rnd2(int(wx[j])*L(i)+(256-int(wx[j]))*A(w-1), 8))
			}
		}
	case p.Mode == DC_PRED:
		v := 1 << (bd - 1)
		sum := 0
		switch {
		case p.HaveLeft && p.HaveAbove:
			for k := 0; k < h; k++ {
				sum += L(k)
			}
			for k := 0; k < w; k++ {
				sum += A(k)
			}
			v = (sum + (w+h)>>1) / (w + h)
		case p.HaveLeft:
			for k := 0; k < h; k++ {
				sum += L(k)
			}
			v = min(maxV, (sum+h>>1)>>p.Log2H)
		case p.HaveAbove:
			for k := 0; k < w; k++ {
				sum += A(k)
			}
			v = min(maxV, (sum+w>>1)>>p.Log2W)
		}
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				put(i, j, v)
			}
		}
	default: // PAETH_PRED
		tl := A(-1)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				base := A(j) + L(i) - tl
				pL, pT, pTL := iabs(base-L(i)), iabs(base-A(j)), iabs(base-tl)
				switch {
				case pL <= pT && pL <= pTL:
					put(i, j, L(i))
				case pT <= pTL:
					put(i, j, A(j))
				default:
					put(i, j, tl)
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
func recursive[P Pixel](pl []P, stride int, p IntraParams, w, h int, A, L func(int) int) {
	maxV := 1<<p.BitDepth - 1
	pred := func(i, j int) int { return int(pl[(p.Y+i)*stride+p.X+j]) }
	for i2 := 0; i2 < h>>1; i2++ {
		for j4 := 0; j4 < w>>2; j4++ {
			var pp [7]int
			for i := 0; i < 7; i++ {
				if i < 5 {
					switch {
					case i2 == 0:
						pp[i] = A(j4<<2 + i - 1)
					case j4 == 0 && i == 0:
						pp[i] = L(i2<<1 - 1)
					default:
						pp[i] = pred(i2<<1-1, j4<<2+i-1)
					}
				} else if j4 == 0 {
					pp[i] = L(i2<<1 + i - 5)
				} else {
					pp[i] = pred(i2<<1+i-5, j4<<2-1)
				}
			}
			for i1 := 0; i1 < 2; i1++ {
				for j1 := 0; j1 < 4; j1++ {
					pr := 0
					for i := 0; i < 7; i++ {
						pr += int(IntraFilterTaps[p.FilterIntraMode][i1<<2+j1][i]) * pp[i]
					}
					v := min(maxV, max(0, round2s(pr, 4)))
					pl[(p.Y+i2<<1+i1)*stride+p.X+j4<<2+j1] = P(v)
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
func edgeFilter(buf *[edgeLen]int, sz, strength int) {
	if strength == 0 {
		return
	}
	var edge [edgeLen]int
	for i := 0; i < sz; i++ {
		edge[i] = buf[edgeOff+i-1]
	}
	for i := 1; i < sz; i++ {
		s := 0
		for j := 0; j < 5; j++ {
			k := min(sz-1, max(0, i-2+j))
			s += int(IntraEdgeKernel[strength-1][j]) * edge[k]
		}
		buf[edgeOff+i-1] = (s + 8) >> 4
	}
}

// edgeUpsample is 7.11.2.11.
func edgeUpsample(buf *[edgeLen]int, numPx, maxV int) {
	var dup [edgeLen]int
	dup[0] = buf[edgeOff-1]
	for i := -1; i < numPx; i++ {
		dup[i+2] = buf[edgeOff+i]
	}
	dup[numPx+2] = buf[edgeOff+numPx-1]
	buf[edgeOff-2] = dup[0]
	for i := 0; i < numPx; i++ {
		s := -dup[i] + 9*dup[i+1] + 9*dup[i+2] - dup[i+3]
		s = min(maxV, max(0, rnd2(s, 4)))
		buf[edgeOff+2*i-1] = s
		buf[edgeOff+2*i] = dup[i+2]
	}
}

// directional is 7.11.2.4.
func directional[P Pixel](pl []P, stride int, p IntraParams, w, h int, above, left *[edgeLen]int) {
	pAngle := int(ModeToAngle[p.Mode]) + p.AngleDelta*3
	upA, upL := 0, 0
	maxV := 1<<p.BitDepth - 1
	if p.EnableEdgeFilter {
		if pAngle != 90 && pAngle != 180 {
			if pAngle > 90 && pAngle < 180 && w+h >= 24 {
				s := left[edgeOff]*5 + above[edgeOff-1]*6 + above[edgeOff]*5
				c := rnd2(s, 4)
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
	A := func(i int) int { return above[edgeOff+i] }
	L := func(i int) int { return left[edgeOff+i] }
	put := func(i, j, v int) { pl[(p.Y+i)*stride+p.X+j] = P(v) }
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			switch {
			case pAngle < 90:
				idx := (i + 1) * dx
				base := idx>>(6-upA) + j<<upA
				shift := (idx << upA >> 1) & 0x1F
				maxBase := (w + h - 1) << upA
				if base < maxBase {
					put(i, j, rnd2(A(base)*(32-shift)+A(base+1)*shift, 5))
				} else {
					put(i, j, A(maxBase))
				}
			case pAngle > 90 && pAngle < 180:
				idx := j<<6 - (i+1)*dx
				base := idx >> (6 - upA)
				if base >= -(1 << upA) {
					shift := (idx << upA >> 1) & 0x1F
					put(i, j, rnd2(A(base)*(32-shift)+A(base+1)*shift, 5))
				} else {
					idx = i<<6 - (j+1)*dy
					base = idx >> (6 - upL)
					shift := (idx << upL >> 1) & 0x1F
					put(i, j, rnd2(L(base)*(32-shift)+L(base+1)*shift, 5))
				}
			case pAngle > 180:
				idx := (j + 1) * dy
				base := idx>>(6-upL) + i<<upL
				shift := (idx << upL >> 1) & 0x1F
				put(i, j, rnd2(L(base)*(32-shift)+L(base+1)*shift, 5))
			case pAngle == 90:
				put(i, j, A(j))
			default:
				put(i, j, L(i))
			}
		}
	}
}
