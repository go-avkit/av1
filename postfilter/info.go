// Package postfilter implements the AV1 in-loop and output filters that run
// after a frame is reconstructed: the deblocking filter (spec 7.14), CDEF
// (7.15), superres upscaling (7.16), loop restoration (7.17) and film grain
// synthesis (7.18.3). Every process is a literal transcription of the
// specification text, which is the reference.
package postfilter

import "github.com/go-avkit/av1/header"

// Plane is one plane of samples. Pix holds Stride samples per row; W and H
// are the dimensions of the plane in samples. The storage may extend past W
// and H (padding), which the filters never read unless the spec does.
type Plane struct {
	Pix    []uint16
	Stride int
	W, H   int
}

// Format describes the picture layout shared by every filter.
type Format struct {
	NumPlanes  int
	SubX, SubY int
	BitDepth   int
}

// Info is the per-frame side information the filters read: values the
// specification stores in arrays indexed by mode info position (MiSizes,
// Skips, RefFrames, YModes, SegmentIds, DeltaLFs, LoopfilterTxSizes) plus the
// CDEF and loop restoration parameters. The block decoder fills it while it
// decodes the tiles.
type Info struct {
	MiRows, MiCols int

	// Per mode info position, row-major with stride MiCols.
	Skip     []bool
	Intra    []bool  // RefFrames[][][0] <= INTRA_FRAME
	RefFrame []int8  // RefFrames[][][0]
	ModeType []uint8 // 1 when YModes is a non-global inter mode (7.14.4)
	SegID    []uint8
	DeltaLF  [][4]int8
	// BlockW4[k] and BlockH4[k] are Block_Width and Block_Height of
	// get_plane_residual_size(MiSizes[][], plane) divided by 4, for luma
	// (k = 0) and chroma (k = 1).
	BlockW4, BlockH4 [2][]uint8
	// TxSize[plane] is LoopfilterTxSizes[plane][row][col] with stride MiCols.
	TxSize [3][]uint8

	// CdefIdx is cdef_idx per 64x64 luma block, stride CdefStride; -1 means
	// no filtering.
	CdefIdx    []int8
	CdefStride int

	// Loop restoration parameters per restoration unit of each plane.
	LR [3]LRPlane
}

// LRPlane holds the loop restoration units of one plane (5.11.58).
type LRPlane struct {
	UnitSize           int
	UnitRows, UnitCols int
	Units              []LRUnit // row-major, UnitCols per row
}

// LRUnit is LrType, LrWiener, LrSgrSet and LrSgrXqd of one unit.
type LRUnit struct {
	Type   uint8 // RESTORE_NONE, RESTORE_WIENER or RESTORE_SGRPROJ (after mapping)
	Wiener [2][3]int8
	SgrSet uint8
	SgrXqd [2]int8
}

// NewInfo returns an Info for a frame of miRows x miCols mode info units.
func NewInfo(miRows, miCols int) *Info {
	n := miRows * miCols
	in := &Info{MiRows: miRows, MiCols: miCols,
		Skip: make([]bool, n), Intra: make([]bool, n), RefFrame: make([]int8, n),
		ModeType: make([]uint8, n), SegID: make([]uint8, n), DeltaLF: make([][4]int8, n)}
	for k := 0; k < 2; k++ {
		in.BlockW4[k], in.BlockH4[k] = make([]uint8, n), make([]uint8, n)
	}
	for p := range in.TxSize {
		in.TxSize[p] = make([]uint8, n)
	}
	in.CdefStride = (miCols + 15) >> 4
	in.CdefIdx = make([]int8, in.CdefStride*((miRows+15)>>4))
	for i := range in.CdefIdx {
		in.CdefIdx[i] = -1
	}
	return in
}

// seg reports seg_feature_active_idx (5.9.14).
func seg(fh *header.FrameHeader, segment, feature int) bool {
	return fh.Seg.Enabled && fh.Seg.FeatureEnabled[segment&7][feature]
}

func clip3(lo, hi, v int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// round2 is Round2(x, n); for n = 0 the shift 1<<(n-1) wraps to 0 in Go, which
// gives x, as the spec defines.
func round2(x int, n uint) int { return (x + 1<<(n-1)) >> n }

func floorLog2(x int) int {
	s := 0
	for x > 1 {
		x >>= 1
		s++
	}
	return s
}
