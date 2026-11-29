package block

import "github.com/go-avkit/av1/entropy"

// Motion vector syntax (5.11.31, 5.11.32). The inter block parser (S2) builds
// on these; they are here so that every motion vector CDF has a read site.

const (
	mvJointZero    = 0
	mvJointHnzvz   = 1
	mvJointHzvnz   = 2
	mvJointHnzvnz  = 3
	mvIntrabcCtx   = 1
	mvClass0Size   = 2
	mvClass0       = 0
	mvMaxClassBits = 10
)

// readMvDiff is read_mv without the predictor: it returns diffMv.
func readMvDiff(d *entropy.Decoder, cdf *entropy.CDFs, intrabc, forceInteger, allowHP bool) (diff [2]int) {
	ctx := 0
	if intrabc {
		ctx = mvIntrabcCtx
	}
	joint := d.Symbol(cdf.MvJoint[ctx][:])
	if joint == mvJointHzvnz || joint == mvJointHnzvnz {
		diff[0] = readMvComponent(d, cdf, ctx, 0, forceInteger, allowHP)
	}
	if joint == mvJointHnzvz || joint == mvJointHnzvnz {
		diff[1] = readMvComponent(d, cdf, ctx, 1, forceInteger, allowHP)
	}
	return diff
}

// readMvComponent is read_mv_component (5.11.32).
func readMvComponent(d *entropy.Decoder, cdf *entropy.CDFs, ctx, comp int, forceInteger, allowHP bool) int {
	sign := d.Symbol(cdf.MvSign[ctx][comp][:])
	class := d.Symbol(cdf.MvClass[ctx][comp][:])
	var mag int
	if class == mvClass0 {
		bit := d.Symbol(cdf.MvClass0Bit[ctx][comp][:])
		fr, hp := 3, 1
		if !forceInteger {
			fr = d.Symbol(cdf.MvClass0Fr[ctx][comp][bit][:])
		}
		if allowHP {
			hp = d.Symbol(cdf.MvClass0Hp[ctx][comp][:])
		}
		mag = (bit<<3 | fr<<1 | hp) + 1
	} else {
		dd := 0
		for i := 0; i < class && i < mvMaxClassBits; i++ {
			dd |= d.Symbol(cdf.MvBit[ctx][comp][i][:]) << i
		}
		mag = mvClass0Size << (class + 2)
		fr, hp := 3, 1
		if !forceInteger {
			fr = d.Symbol(cdf.MvFr[ctx][comp][:])
		}
		if allowHP {
			hp = d.Symbol(cdf.MvHp[ctx][comp][:])
		}
		mag += (dd<<3 | fr<<1 | hp) + 1
	}
	if sign != 0 {
		return -mag
	}
	return mag
}
