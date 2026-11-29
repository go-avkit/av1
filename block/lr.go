package block

import (
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/postfilter"
)

func countUnits(unitSize, frameSize int) int {
	return max((frameSize+(unitSize>>1))/unitSize, 1)
}

func round2(x, n int) int {
	if n == 0 {
		return x
	}
	return (x + (1 << (n - 1))) >> n
}

// readLR is read_lr (5.11.57), run per superblock before decode_partition.
func (t *tile) readLR(r, c, bSize int) {
	if t.fh.AllowIntrabc {
		return
	}
	w, h := Num4x4BlocksWide[bSize], Num4x4BlocksHigh[bSize]
	for plane := 0; plane < t.numPlanes; plane++ {
		if t.fh.Lr.Type[plane] == header.RestoreNone {
			continue
		}
		sx, sy := 0, 0
		if plane > 0 {
			sx, sy = t.subX, t.subY
		}
		unitSize := t.fh.Lr.LoopRestorationSize[plane]
		unitRows := countUnits(unitSize, round2(t.fh.FrameHeight, sy))
		unitCols := countUnits(unitSize, round2(t.fh.UpscaledWidth, sx))
		unitRowStart := (r*(4>>sy) + unitSize - 1) / unitSize
		unitRowEnd := min(unitRows, ((r+h)*(4>>sy)+unitSize-1)/unitSize)
		numerator, denominator := 4>>sx, unitSize
		if t.fh.UseSuperres {
			numerator = (4 >> sx) * t.fh.SuperresDenom
			denominator = unitSize * superresNum
		}
		unitColStart := (c*numerator + denominator - 1) / denominator
		unitColEnd := min(unitCols, ((c+w)*numerator+denominator-1)/denominator)
		for ur := unitRowStart; ur < unitRowEnd; ur++ {
			for uc := unitColStart; uc < unitColEnd; uc++ {
				t.readLRUnit(plane, ur, uc)
			}
		}
	}
}

// readLRUnit is read_lr_unit (5.11.58). The unit's parameters are not needed
// for entropy decoding beyond the reference values they update.
func (t *tile) readLRUnit(plane, ur, uc int) {
	var unit *postfilter.LRUnit
	if t.f != nil && t.f.info != nil {
		if lp := &t.f.info.LR[plane]; ur < lp.UnitRows && uc < lp.UnitCols && len(lp.Units) == lp.UnitRows*lp.UnitCols {
			unit = &lp.Units[ur*lp.UnitCols+uc]
		}
	}
	var typ int
	switch t.fh.Lr.Type[plane] {
	case header.RestoreWiener:
		if t.d.Symbol(t.cdf.UseWiener[:]) != 0 {
			typ = header.RestoreWiener
		}
	case header.RestoreSgrproj:
		if t.d.Symbol(t.cdf.UseSgrproj[:]) != 0 {
			typ = header.RestoreSgrproj
		}
	default:
		typ = t.d.Symbol(t.cdf.RestorationType[:])
	}
	switch typ {
	case header.RestoreWiener:
		for pass := 0; pass < 2; pass++ {
			first := 0
			if plane > 0 {
				first = 1
			}
			for j := first; j < 3; j++ {
				v := t.subexpRef(WienerTapsMin[j], WienerTapsMax[j]+1, WienerTapsK[j], t.refLrWiener[plane][pass][j])
				t.refLrWiener[plane][pass][j] = v
				if unit != nil {
					unit.Wiener[pass][j] = int8(v)
				}
			}
		}
	case header.RestoreSgrproj:
		set := t.d.Literal(sgrprojParamBits)
		for i := 0; i < 2; i++ {
			var v int
			if sgrRadius(set, i) {
				v = t.subexpRef(SgrprojXqdMin[i], SgrprojXqdMax[i]+1, sgrprojPrjSubexp, t.refSgrXqd[plane][i])
			} else if i == 1 {
				v = min(max((1<<sgrprojPrjBits)-t.refSgrXqd[plane][0], SgrprojXqdMin[1]), SgrprojXqdMax[1])
			}
			t.refSgrXqd[plane][i] = v
			if unit != nil {
				unit.SgrXqd[i] = int8(v)
			}
		}
		if unit != nil {
			unit.SgrSet = uint8(set)
		}
	}
	if unit != nil {
		unit.Type = uint8(typ)
	}
}

// subexpRef is decode_signed_subexp_with_ref_bool.
func (t *tile) subexpRef(low, high, k, r int) int {
	return signedSubexp(low, high, r, t.subexpBool(high-low, k))
}

// signedSubexp maps the subexponential code v to a value in [low, high)
// recentred on the reference r (decode_unsigned_subexp_with_ref_bool plus low).
func signedSubexp(low, high, r, v int) int {
	mx, rr := high-low, r-low
	if (rr << 1) <= mx {
		return inverseRecenter(rr, v) + low
	}
	return mx - 1 - inverseRecenter(mx-1-rr, v) + low
}

func (t *tile) subexpBool(numSyms, k int) int {
	i, mk := 0, 0
	for {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return t.ns(numSyms-mk) + mk
		}
		if t.d.Literal(1) != 0 {
			i++
			mk += a
		} else {
			return t.d.Literal(b2) + mk
		}
	}
}

func inverseRecenter(r, v int) int {
	switch {
	case v > 2*r:
		return v
	case v&1 != 0:
		return r - ((v + 1) >> 1)
	}
	return r + (v >> 1)
}
