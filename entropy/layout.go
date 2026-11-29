package entropy

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"reflect"
	"strings"
)

// LayoutID names the serialisation of the saved CDF state that the S1 goldens
// hash (spec/S1-cdf-tables.md section 3).
const LayoutID = "s1-cdf-layout-v1"

// layoutNames lists the saved tables in layout order: the arrays initialised
// by init_non_coeff_cdfs in the order that process lists them, then those of
// init_coeff_cdfs. A name ending in [0] is the MvCtx = 0 slice of a motion
// vector array.
var layoutNames = [...]string{
	"YModeCdf", "UVModeCflNotAllowedCdf", "UVModeCflAllowedCdf", "AngleDeltaCdf",
	"IntrabcCdf",
	"PartitionW8Cdf", "PartitionW16Cdf", "PartitionW32Cdf", "PartitionW64Cdf", "PartitionW128Cdf",
	"SegmentIdCdf", "SegmentIdPredictedCdf",
	"Tx8x8Cdf", "Tx16x16Cdf", "Tx32x32Cdf", "Tx64x64Cdf", "TxfmSplitCdf",
	"FilterIntraModeCdf", "FilterIntraCdf", "InterpFilterCdf", "MotionModeCdf",
	"NewMvCdf", "ZeroMvCdf", "RefMvCdf", "CompoundModeCdf", "DrlModeCdf",
	"IsInterCdf", "CompModeCdf", "SkipModeCdf", "SkipCdf",
	"CompRefCdf", "CompBwdRefCdf", "SingleRefCdf",
	"MvJointCdf[0]", "MvClassCdf[0]", "MvClass0BitCdf[0]", "MvFrCdf[0]", "MvClass0FrCdf[0]",
	"MvClass0HpCdf[0]", "MvSignCdf[0]", "MvBitCdf[0]", "MvHpCdf[0]",
	"PaletteYModeCdf", "PaletteUVModeCdf", "PaletteYSizeCdf", "PaletteUVSizeCdf",
	"PaletteSize2YColorCdf", "PaletteSize2UVColorCdf", "PaletteSize3YColorCdf", "PaletteSize3UVColorCdf",
	"PaletteSize4YColorCdf", "PaletteSize4UVColorCdf", "PaletteSize5YColorCdf", "PaletteSize5UVColorCdf",
	"PaletteSize6YColorCdf", "PaletteSize6UVColorCdf", "PaletteSize7YColorCdf", "PaletteSize7UVColorCdf",
	"PaletteSize8YColorCdf", "PaletteSize8UVColorCdf",
	"DeltaQCdf", "DeltaLFCdf", "DeltaLFMultiCdf",
	"IntraTxTypeSet1Cdf", "IntraTxTypeSet2Cdf", "InterTxTypeSet1Cdf", "InterTxTypeSet2Cdf", "InterTxTypeSet3Cdf",
	"UseObmcCdf", "InterIntraCdf", "CompRefTypeCdf", "CflSignCdf", "UniCompRefCdf",
	"WedgeInterIntraCdf", "CompGroupIdxCdf", "CompoundIdxCdf", "CompoundTypeCdf",
	"InterIntraModeCdf", "WedgeIndexCdf", "CflAlphaCdf",
	"UseWienerCdf", "UseSgrprojCdf", "RestorationTypeCdf",
	"TxbSkipCdf", "EobPt16Cdf", "EobPt32Cdf", "EobPt64Cdf", "EobPt128Cdf", "EobPt256Cdf",
	"EobPt512Cdf", "EobPt1024Cdf", "EobExtraCdf", "DcSignCdf",
	"CoeffBaseEobCdf", "CoeffBaseCdf", "CoeffBrCdf",
}

// LayoutNames returns the saved table names in layout order.
func LayoutNames() []string { return append([]string(nil), layoutNames[:]...) }

// fieldOf maps a saved table name to the field of CDFs that holds it.
func fieldOf(saved string) string {
	f := strings.TrimSuffix(strings.TrimSuffix(saved, "[0]"), "Cdf")
	switch f {
	case "DeltaLF":
		return "DeltaLf"
	case "DeltaLFMulti":
		return "DeltaLFMulti"
	}
	f = strings.ReplaceAll(f, "UVMode", "UvMode")
	f = strings.ReplaceAll(f, "UVSize", "UvSize")
	f = strings.ReplaceAll(f, "UVColor", "UvColor")
	return f
}

// hashed reports whether the CDF at the outer indices path of the saved table
// is part of the hash (the Excluded column of spec/S1-cdf-tables.md).
func hashed(saved string, path []int) bool {
	in := func(v int, set ...int) bool {
		for _, s := range set {
			if s == v {
				return true
			}
		}
		return false
	}
	switch saved {
	case "IntrabcCdf":
		return false
	case "MotionModeCdf", "UseObmcCdf":
		// 4x4, 4x8, 8x4, 4x16, 16x4
		return !in(path[0], 0, 1, 2, 16, 17)
	case "WedgeInterIntraCdf":
		return path[0] >= 3 && path[0] <= 9
	case "CompoundTypeCdf", "WedgeIndexCdf":
		return in(path[0], 3, 4, 5, 6, 7, 8, 9, 18, 19)
	case "CoeffBaseCdf":
		return path[2] != 41
	case "CoeffBrCdf":
		return path[0] != 4
	}
	return true
}

// walk calls f on every innermost CDF of v with its outer indices.
func walk(v reflect.Value, path []int, f func(path []int, cdf []uint16)) {
	if v.Type().Elem().Kind() == reflect.Uint16 {
		f(path, v.Slice(0, v.Len()).Interface().([]uint16))
		return
	}
	for i := 0; i < v.Len(); i++ {
		walk(v.Index(i), append(path, i), f)
	}
}

// TableHash is the digest of one saved table.
type TableHash struct {
	Name string // saved table name, e.g. "YModeCdf" or "MvJointCdf[0]"
	Hash string // first 16 hex digits of the SHA-256 of the table's bytes
	CDFs int    // number of CDFs serialised
}

// serialise appends the layout bytes of every table to visit, in layout order.
func (c *CDFs) serialise(visit func(name string, b []byte, n int)) {
	rv := reflect.ValueOf(c).Elem()
	var buf []byte
	for _, saved := range layoutNames {
		fv := rv.FieldByName(fieldOf(saved))
		if !fv.IsValid() {
			panic("entropy: no CDFs field for " + saved)
		}
		var path0 []int
		if strings.HasSuffix(saved, "[0]") {
			fv = fv.Index(0)
		}
		buf = buf[:0]
		n := 0
		if fv.Kind() == reflect.Array && fv.Type().Elem().Kind() == reflect.Uint16 {
			// a table with no outer index: a single CDF
			path0 = []int{}
			buf, n = appendCDF(buf, n, saved, path0, fv.Slice(0, fv.Len()).Interface().([]uint16))
		} else {
			walk(fv, path0, func(path []int, cdf []uint16) {
				buf, n = appendCDF(buf, n, saved, path, cdf)
			})
		}
		visit(saved, buf, n)
	}
}

func appendCDF(buf []byte, n int, saved string, path []int, cdf []uint16) ([]byte, int) {
	if !hashed(saved, path) {
		return buf, n
	}
	for _, v := range cdf[:len(cdf)-1] { // the counter is not serialised
		buf = binary.LittleEndian.AppendUint16(buf, v)
	}
	return buf, n + 1
}

// TableHashes returns the per-table digests of the saved state, in layout
// order (saved_cdfs.tables of the goldens).
func (c *CDFs) TableHashes() []TableHash {
	var out []TableHash
	c.serialise(func(name string, b []byte, n int) {
		s := sha256.Sum256(b)
		out = append(out, TableHash{Name: name, Hash: hex.EncodeToString(s[:8]), CDFs: n})
	})
	return out
}

// Hash returns the SHA-256 (hex) of the saved state under layout
// s1-cdf-layout-v1 (saved_cdfs.sha256 of the goldens). The adaptation
// counters, the intra-frame y-mode table and the excluded CDFs are not
// part of it.
func (c *CDFs) Hash() string {
	h := sha256.New()
	c.serialise(func(_ string, b []byte, _ int) { h.Write(b) })
	return hex.EncodeToString(h.Sum(nil))
}
