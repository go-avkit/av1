package recon

import (
	"math/rand"
	"testing"
)

// The oracle below is a second transcription of 7.11.2, written from the
// specification text with maps for the negatively indexed arrays and no
// shared helper with the implementation.

type oracle struct {
	frame        func(r, c int) int
	AboveRow     map[int]int
	LeftCol      map[int]int
	pred         map[[2]int]int
	p            IntraParams
	w, h         int
	bitDepth     int
	smoothTables map[int][]int
}

func oClip1(o *oracle, v int) int { return min(max(v, 0), 1<<o.bitDepth-1) }
func oR2(x int, n uint) int       { return (x + (1 << n >> 1)) >> n }

func oSmooth(l int) []int {
	var out []int
	switch l {
	case 2:
		for _, v := range SmWeightsTx4x4 {
			out = append(out, int(v))
		}
	case 3:
		for _, v := range SmWeightsTx8x8 {
			out = append(out, int(v))
		}
	case 4:
		for _, v := range SmWeightsTx16x16 {
			out = append(out, int(v))
		}
	case 5:
		for _, v := range SmWeightsTx32x32 {
			out = append(out, int(v))
		}
	default:
		for _, v := range SmWeightsTx64x64 {
			out = append(out, int(v))
		}
	}
	return out
}

func runOracle(frame func(r, c int) int, p IntraParams) map[[2]int]int {
	o := &oracle{frame: frame, p: p, w: 1 << p.Log2W, h: 1 << p.Log2H, bitDepth: p.BitDepth,
		AboveRow: map[int]int{}, LeftCol: map[int]int{}, pred: map[[2]int]int{}}
	w, h, x, y, bd := o.w, o.h, p.X, p.Y, p.BitDepth
	for i := 0; i <= w+h-1; i++ {
		if !p.HaveAbove && p.HaveLeft {
			o.AboveRow[i] = frame(y, x-1)
		} else if !p.HaveAbove && !p.HaveLeft {
			o.AboveRow[i] = (1 << (bd - 1)) - 1
		} else {
			lim := x + w - 1
			if p.HaveAboveRight {
				lim = x + 2*w - 1
			}
			lim = min(p.MaxX, lim)
			o.AboveRow[i] = frame(y-1, min(lim, x+i))
		}
		if !p.HaveLeft && p.HaveAbove {
			o.LeftCol[i] = frame(y-1, x)
		} else if !p.HaveLeft && !p.HaveAbove {
			o.LeftCol[i] = (1 << (bd - 1)) + 1
		} else {
			lim := y + h - 1
			if p.HaveBelowLeft {
				lim = y + 2*h - 1
			}
			lim = min(p.MaxY, lim)
			o.LeftCol[i] = frame(min(lim, y+i), x-1)
		}
	}
	switch {
	case p.HaveAbove && p.HaveLeft:
		o.AboveRow[-1] = frame(y-1, x-1)
	case p.HaveAbove:
		o.AboveRow[-1] = frame(y-1, x)
	case p.HaveLeft:
		o.AboveRow[-1] = frame(y, x-1)
	default:
		o.AboveRow[-1] = 1 << (bd - 1)
	}
	o.LeftCol[-1] = o.AboveRow[-1]
	switch {
	case p.UseFilterIntra:
		o.recursive()
	case p.Mode >= 1 && p.Mode <= 8:
		o.directional()
	case p.Mode == SMOOTH_PRED || p.Mode == SMOOTH_V_PRED || p.Mode == SMOOTH_H_PRED:
		o.smooth()
	case p.Mode == DC_PRED:
		o.dc()
	default:
		o.paeth()
	}
	return o.pred
}

func (o *oracle) paeth() {
	for i := 0; i < o.h; i++ {
		for j := 0; j < o.w; j++ {
			base := o.AboveRow[j] + o.LeftCol[i] - o.AboveRow[-1]
			pLeft := abs(base - o.LeftCol[i])
			pTop := abs(base - o.AboveRow[j])
			pTopLeft := abs(base - o.AboveRow[-1])
			if pLeft <= pTop && pLeft <= pTopLeft {
				o.pred[[2]int{i, j}] = o.LeftCol[i]
			} else if pTop <= pTopLeft {
				o.pred[[2]int{i, j}] = o.AboveRow[j]
			} else {
				o.pred[[2]int{i, j}] = o.AboveRow[-1]
			}
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (o *oracle) recursive() {
	w4, h2 := o.w>>2, o.h>>1
	for i2 := 0; i2 < h2; i2++ {
		for j4 := 0; j4 < w4; j4++ {
			p := make([]int, 7)
			for i := 0; i < 7; i++ {
				if i < 5 {
					if i2 == 0 {
						p[i] = o.AboveRow[(j4<<2)+i-1]
					} else if j4 == 0 && i == 0 {
						p[i] = o.LeftCol[(i2<<1)-1]
					} else {
						p[i] = o.pred[[2]int{(i2 << 1) - 1, (j4 << 2) + i - 1}]
					}
				} else {
					if j4 == 0 {
						p[i] = o.LeftCol[(i2<<1)+i-5]
					} else {
						p[i] = o.pred[[2]int{(i2 << 1) + i - 5, (j4 << 2) - 1}]
					}
				}
			}
			for i1 := 0; i1 < 2; i1++ {
				for j1 := 0; j1 < 4; j1++ {
					pr := 0
					for i := 0; i < 7; i++ {
						pr += int(IntraFilterTaps[o.p.FilterIntraMode][(i1<<2)+j1][i]) * p[i]
					}
					var r int
					if pr < 0 {
						r = -oR2(-pr, 4)
					} else {
						r = oR2(pr, 4)
					}
					o.pred[[2]int{(i2 << 1) + i1, (j4 << 2) + j1}] = oClip1(o, r)
				}
			}
		}
	}
}

func (o *oracle) dc() {
	w, h := o.w, o.h
	var v int
	switch {
	case o.p.HaveLeft && o.p.HaveAbove:
		sum := 0
		for k := 0; k < h; k++ {
			sum += o.LeftCol[k]
		}
		for k := 0; k < w; k++ {
			sum += o.AboveRow[k]
		}
		sum += (w + h) >> 1
		v = sum / (w + h)
	case o.p.HaveLeft:
		sum := 0
		for k := 0; k < h; k++ {
			sum += o.LeftCol[k]
		}
		v = oClip1(o, (sum+(h>>1))>>o.p.Log2H)
	case o.p.HaveAbove:
		sum := 0
		for k := 0; k < w; k++ {
			sum += o.AboveRow[k]
		}
		v = oClip1(o, (sum+(w>>1))>>o.p.Log2W)
	default:
		v = 1 << (o.bitDepth - 1)
	}
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			o.pred[[2]int{i, j}] = v
		}
	}
}

func (o *oracle) smooth() {
	w, h := o.w, o.h
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			var v int
			switch o.p.Mode {
			case SMOOTH_PRED:
				sx, sy := oSmooth(o.p.Log2W), oSmooth(o.p.Log2H)
				s := sy[i]*o.AboveRow[j] + (256-sy[i])*o.LeftCol[h-1] + sx[j]*o.LeftCol[i] + (256-sx[j])*o.AboveRow[w-1]
				v = oR2(s, 9)
			case SMOOTH_V_PRED:
				s := oSmooth(o.p.Log2H)
				v = oR2(s[i]*o.AboveRow[j]+(256-s[i])*o.LeftCol[h-1], 8)
			default:
				s := oSmooth(o.p.Log2W)
				v = oR2(s[j]*o.LeftCol[i]+(256-s[j])*o.AboveRow[w-1], 8)
			}
			o.pred[[2]int{i, j}] = v
		}
	}
}

func (o *oracle) strength(delta int) int {
	d := abs(delta)
	blkWh := o.w + o.h
	strength := 0
	if o.p.FilterType == 0 {
		if blkWh <= 8 {
			if d >= 56 {
				strength = 1
			}
		} else if blkWh <= 12 {
			if d >= 40 {
				strength = 1
			}
		} else if blkWh <= 16 {
			if d >= 40 {
				strength = 1
			}
		} else if blkWh <= 24 {
			if d >= 8 {
				strength = 1
			}
			if d >= 16 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		} else if blkWh <= 32 {
			strength = 1
			if d >= 4 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		} else {
			strength = 3
		}
	} else {
		if blkWh <= 8 {
			if d >= 40 {
				strength = 1
			}
			if d >= 64 {
				strength = 2
			}
		} else if blkWh <= 16 {
			if d >= 20 {
				strength = 1
			}
			if d >= 48 {
				strength = 2
			}
		} else if blkWh <= 24 {
			if d >= 4 {
				strength = 3
			}
		} else {
			strength = 3
		}
	}
	return strength
}

func (o *oracle) upsampleSel(delta int) int {
	d := abs(delta)
	blkWh := o.w + o.h
	if d <= 0 || d >= 40 {
		return 0
	} else if o.p.FilterType == 0 {
		if blkWh <= 16 {
			return 1
		}
		return 0
	}
	if blkWh <= 8 {
		return 1
	}
	return 0
}

func (o *oracle) filter(buf map[int]int, sz, strength int) {
	if strength == 0 {
		return
	}
	edge := make([]int, sz)
	for i := 0; i < sz; i++ {
		edge[i] = buf[i-1]
	}
	for i := 1; i < sz; i++ {
		s := 0
		for j := 0; j < 5; j++ {
			k := min(max(i-2+j, 0), sz-1)
			s += int(IntraEdgeKernel[strength-1][j]) * edge[k]
		}
		buf[i-1] = (s + 8) >> 4
	}
}

func (o *oracle) upsample(buf map[int]int, numPx int) {
	dup := make([]int, numPx+3)
	dup[0] = buf[-1]
	for i := -1; i < numPx; i++ {
		dup[i+2] = buf[i]
	}
	dup[numPx+2] = buf[numPx-1]
	buf[-2] = dup[0]
	for i := 0; i < numPx; i++ {
		s := -dup[i] + 9*dup[i+1] + 9*dup[i+2] - dup[i+3]
		s = oClip1(o, oR2(s, 4))
		buf[2*i-1] = s
		buf[2*i] = dup[i+2]
	}
}

func (o *oracle) directional() {
	p, w, h := o.p, o.w, o.h
	pAngle := int(ModeToAngle[p.Mode]) + p.AngleDelta*3
	upA, upL := 0, 0
	if p.EnableEdgeFilter {
		if pAngle != 90 && pAngle != 180 {
			if pAngle > 90 && pAngle < 180 && w+h >= 24 {
				c := oR2(o.LeftCol[0]*5+o.AboveRow[-1]*6+o.AboveRow[0]*5, 4)
				o.LeftCol[-1], o.AboveRow[-1] = c, c
			}
			if p.HaveAbove {
				st := o.strength(pAngle - 90)
				n := min(w, p.MaxX-p.X+1) + 1
				if pAngle < 90 {
					n += h
				}
				o.filter(o.AboveRow, n, st)
			}
			if p.HaveLeft {
				st := o.strength(pAngle - 180)
				n := min(h, p.MaxY-p.Y+1) + 1
				if pAngle > 180 {
					n += w
				}
				o.filter(o.LeftCol, n, st)
			}
		}
		upA = o.upsampleSel(pAngle - 90)
		n := w
		if pAngle < 90 {
			n += h
		}
		if upA == 1 {
			o.upsample(o.AboveRow, n)
		}
		upL = o.upsampleSel(pAngle - 180)
		n = h
		if pAngle > 180 {
			n += w
		}
		if upL == 1 {
			o.upsample(o.LeftCol, n)
		}
	}
	dx, dy := 0, 0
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
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			k := [2]int{i, j}
			if pAngle < 90 {
				idx := (i + 1) * dx
				base := (idx >> (6 - upA)) + (j << upA)
				shift := ((idx << upA) >> 1) & 0x1F
				maxBaseX := (w + h - 1) << upA
				if base < maxBaseX {
					o.pred[k] = oR2(o.AboveRow[base]*(32-shift)+o.AboveRow[base+1]*shift, 5)
				} else {
					o.pred[k] = o.AboveRow[maxBaseX]
				}
			} else if pAngle > 90 && pAngle < 180 {
				idx := (j << 6) - (i+1)*dx
				base := idx >> (6 - upA)
				if base >= -(1 << upA) {
					shift := ((idx << upA) >> 1) & 0x1F
					o.pred[k] = oR2(o.AboveRow[base]*(32-shift)+o.AboveRow[base+1]*shift, 5)
				} else {
					idx = (i << 6) - (j+1)*dy
					base = idx >> (6 - upL)
					shift := ((idx << upL) >> 1) & 0x1F
					o.pred[k] = oR2(o.LeftCol[base]*(32-shift)+o.LeftCol[base+1]*shift, 5)
				}
			} else if pAngle > 180 {
				idx := (j + 1) * dy
				base := (idx >> (6 - upL)) + (i << upL)
				shift := ((idx << upL) >> 1) & 0x1F
				o.pred[k] = oR2(o.LeftCol[base]*(32-shift)+o.LeftCol[base+1]*shift, 5)
			} else if pAngle == 90 {
				o.pred[k] = o.AboveRow[j]
			} else {
				o.pred[k] = o.LeftCol[i]
			}
		}
	}
}

func TestPredictIntraAgainstOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	const W, H = 320, 320
	iters := 4000
	if testing.Short() {
		iters = 600
	}
	for it := 0; it < iters; it++ {
		bd := []int{8, 10}[rng.Intn(2)]
		pl := make([]uint16, W*H)
		smooth := rng.Intn(3) == 0 // smooth content exercises the edge filters
		for i := range pl {
			if smooth {
				pl[i] = uint16((i%W + i/W) * 3 % (1 << bd))
			} else {
				pl[i] = uint16(rng.Intn(1 << bd))
			}
		}
		l2w, l2h := 2+rng.Intn(5), 2+rng.Intn(5)
		if l2w-l2h > 2 || l2h-l2w > 2 {
			l2h = l2w
		}
		w, h := 1<<l2w, 1<<l2h
		p := IntraParams{
			X: 1 + rng.Intn(W-2*w-1), Y: 1 + rng.Intn(H-2*h-1), Log2W: l2w, Log2H: l2h,
			Mode: rng.Intn(13), BitDepth: bd, EnableEdgeFilter: rng.Intn(4) != 0,
			FilterType: rng.Intn(2), HaveLeft: rng.Intn(4) != 0, HaveAbove: rng.Intn(4) != 0,
			HaveAboveRight: rng.Intn(2) == 0, HaveBelowLeft: rng.Intn(2) == 0,
			AngleDelta: rng.Intn(7) - 3, FilterIntraMode: rng.Intn(5),
		}
		if rng.Intn(3) == 0 {
			p.MaxX, p.MaxY = p.X+w+rng.Intn(w), p.Y+h+rng.Intn(h)
		} else {
			p.MaxX, p.MaxY = W-1, H-1
		}
		if p.Mode >= V_PRED && p.Mode <= D67_PRED && !(p.Mode == V_PRED || p.Mode == H_PRED) && rng.Intn(2) == 0 {
			p.AngleDelta = 0
		}
		p.UseFilterIntra = p.Mode == DC_PRED && rng.Intn(2) == 0
		frame := func(r, c int) int { return int(pl[r*W+c]) }
		want := runOracle(frame, p)
		PredictIntra(pl, W, p)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				if got := int(pl[(p.Y+i)*W+p.X+j]); got != want[[2]int{i, j}] {
					t.Fatalf("iter %d %+v: pred[%d][%d] = %d, oracle %d", it, p, i, j, got, want[[2]int{i, j}])
				}
			}
		}
	}
}
