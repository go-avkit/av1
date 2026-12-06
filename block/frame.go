package block

import (
	"errors"
	"fmt"

	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/postfilter"
)

// Mv is a motion vector: [0] is the row (y) and [1] the column (x), in 1/8
// luma samples.
type Mv [2]int32

// FrameState is what the reference frame update process (7.20) keeps of a
// decoded frame for later frames, restricted to the syntax state: the motion
// field (7.19) and the segmentation map.
type FrameState struct {
	MiRows, MiCols  int
	UpscaledWidth   int // RefUpscaledWidth
	FrameHeight     int // RefFrameHeight
	BitDepth        int // of the sequence the frame was decoded under
	FrameType       header.FrameType
	OrderHint       uint32
	SavedOrderHints [header.TotalRefsPerFrame]uint32
	MfRefFrames     []int8 // MiRows*MiCols; -1 is NONE
	MfMvs           []Mv   // MiRows*MiCols
	SegmentIDs      []uint8

	// Pix and Stride are FrameStore: the post-filter samples of each plane
	// (origin at index 0, UpscaledWidth by FrameHeight, subsampled for chroma).
	Pix    [3][]uint16
	Stride [3]int
}

// Frame is the frame-level state tile decoding reads and writes: the
// references, the motion field estimated from them and the block data the
// reference frame update needs.
type Frame struct {
	seq *header.SequenceHeader
	fh  *header.FrameHeader

	refs    [header.RefsPerFrame]*FrameState // by ref_frame_idx, LAST_FRAME first
	prevSeg []uint8
	// mfmv is MotionFieldMvs[ref] on the 8x8 grid (w8 columns).
	mfmv [header.TotalRefsPerFrame][]Mv
	w8   int

	refFrames []int8  // RefFrames: 2 per mi unit
	mvs       []Mv    // Mvs: 2 per mi unit
	segIDs    []uint8 // SegmentIds

	// planes is CurrFrame: the reconstructed samples before the loop filter,
	// one array per plane at every bit depth. Each is padded by planePad
	// samples to the right and below, since a transform block that starts
	// inside the frame is written whole.
	planes  [3][]uint16
	pstride [3]int
	pheight [3]int

	// info is the side information the post-filters read, filled while the
	// tiles are decoded.
	info *postfilter.Info
}

// Info returns the mode info, CDEF indices and loop restoration parameters
// the post-filters need. It is complete once every tile is decoded.
func (f *Frame) Info() *postfilter.Info { return f.info }

// planePad is the padding of a CurrFrame plane: a prediction block is at most
// 128 samples wide and starts inside the frame.
const planePad = 128

// Plane returns CurrFrame[p]: the samples, the stride, and the width and
// height of the decoded area ((MiCols*4)>>subX by (MiRows*4)>>subY). It is nil
// for a plane the frame does not have.
func (f *Frame) Plane(p int) (pix []uint16, stride, w, h int) {
	if p < 0 || p > 2 || f.planes[p] == nil {
		return nil, 0, 0, 0
	}
	sx, sy := 0, 0
	if p > 0 {
		sx, sy = int(f.seq.Color.SubsamplingX), int(f.seq.Color.SubsamplingY)
	}
	return f.planes[p], f.pstride[p], (f.fh.MiCols * 4) >> sx, (f.fh.MiRows * 4) >> sy
}

// ErrNoReference is returned when an inter frame names a reference slot that
// holds no decoded frame.
var ErrNoReference = errors.New("block: reference slot is empty")

// ErrBadReference is returned when a reference slot's samples do not fit the
// sequence (a stream whose format changed without a key frame).
var ErrBadReference = errors.New("block: reference frame does not match the sequence")

// holdsPlanes reports whether the state keeps every plane of seq's format, so
// that prediction may read up to its last row and column, at seq's bit depth.
func (st *FrameState) holdsPlanes(seq *header.SequenceHeader) bool {
	if st.BitDepth != seq.Color.BitDepth {
		return false
	}
	for p := 0; p < seq.Color.NumPlanes && p < 3; p++ {
		sx, sy := 0, 0
		if p > 0 {
			sx, sy = int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
		}
		w, h := (st.UpscaledWidth+sx)>>uint(sx), (st.FrameHeight+sy)>>uint(sy)
		if st.Stride[p] < w || w <= 0 || h <= 0 || len(st.Pix[p]) < (h-1)*st.Stride[p]+w {
			return false
		}
	}
	return true
}

// scaleInBounds is the reference-scale conformance requirement of 7.21 /
// 5.9.7: the reference may be at most 2x larger and 16x smaller than the frame.
func scaleInBounds(fh *header.FrameHeader, st *FrameState) bool {
	return 2*fh.FrameWidth >= st.UpscaledWidth && 2*fh.FrameHeight >= st.FrameHeight &&
		fh.FrameWidth <= 16*st.UpscaledWidth && fh.FrameHeight <= 16*st.FrameHeight
}

// HoldsPlanesFor reports whether the state keeps planes of seq's format sized
// to the frame header's upscaled width and height.
func (st *FrameState) HoldsPlanesFor(seq *header.SequenceHeader, fh *header.FrameHeader) bool {
	return st != nil && st.BitDepth == seq.Color.BitDepth && st.UpscaledWidth == fh.UpscaledWidth && st.FrameHeight == fh.FrameHeight && st.holdsPlanes(seq)
}

// relDist is get_relative_dist (7.12.3).
func relDist(seq *header.SequenceHeader, a, b uint32) int {
	if !seq.EnableOrderHint {
		return 0
	}
	diff := int(a) - int(b)
	m := 1 << uint(seq.OrderHintBits-1)
	return (diff & (m - 1)) - (diff & m)
}

// NewFrame prepares the decoding of one frame. slots holds the reference slots
// (nil for an empty slot); it is read only for inter frames.
func NewFrame(seq *header.SequenceHeader, fh *header.FrameHeader, slots [header.NumRefFrames]*FrameState) (*Frame, error) {
	if fh.MiRows <= 0 || fh.MiCols <= 0 || int64(fh.MiRows)*int64(fh.MiCols) > maxMiUnits ||
		fh.MiRows > maxMiDim || fh.MiCols > maxMiDim {
		return nil, fmt.Errorf("block: frame of %dx%d mi units exceeds the caps", fh.MiCols, fh.MiRows)
	}
	f := &Frame{seq: seq, fh: fh}
	n := fh.MiRows * fh.MiCols
	f.refFrames = make([]int8, 2*n)
	f.mvs = make([]Mv, 2*n)
	f.segIDs = make([]uint8, n)
	f.info = postfilter.NewInfo(fh.MiRows, fh.MiCols)
	if fh.Lr.UsesLr && !fh.AllowIntrabc {
		for p := 0; p < seq.Color.NumPlanes && p < 3; p++ {
			if fh.Lr.Type[p] == header.RestoreNone {
				continue
			}
			sx, sy := 0, 0
			if p > 0 {
				sx, sy = int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
			}
			size := fh.Lr.LoopRestorationSize[p]
			lp := &f.info.LR[p]
			lp.UnitSize = size
			lp.UnitRows = countUnits(size, round2(fh.FrameHeight, sy))
			lp.UnitCols = countUnits(size, round2(fh.UpscaledWidth, sx))
			lp.Units = make([]postfilter.LRUnit, lp.UnitRows*lp.UnitCols)
		}
	}
	for p := 0; p < seq.Color.NumPlanes && p < 3; p++ {
		sx, sy := 0, 0
		if p > 0 {
			sx, sy = int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
		}
		f.pstride[p] = (fh.MiCols*4)>>sx + planePad
		f.pheight[p] = (fh.MiRows*4)>>sy + planePad
		f.planes[p] = make([]uint16, f.pstride[p]*f.pheight[p])
	}
	if !fh.FrameIsIntra {
		for i := range f.refs {
			idx := fh.RefFrameIdx[i]
			if idx < 0 || idx >= header.NumRefFrames || slots[idx] == nil {
				return nil, ErrNoReference
			}
			if !slots[idx].holdsPlanes(seq) || !scaleInBounds(fh, slots[idx]) {
				return nil, ErrBadReference
			}
			f.refs[i] = slots[idx]
		}
	}
	// load_previous_segment_ids (6.8.2).
	f.prevSeg = make([]uint8, n)
	if fh.PrimaryRefFrame != header.PrimaryRefNone && fh.PrimaryRefFrame < header.RefsPerFrame && !fh.FrameIsIntra &&
		fh.Seg.Enabled {
		if p := f.refs[fh.PrimaryRefFrame]; p.MiRows == fh.MiRows && p.MiCols == fh.MiCols && len(p.SegmentIDs) == n {
			copy(f.prevSeg, p.SegmentIDs)
		}
	} else if fh.PrimaryRefFrame != header.PrimaryRefNone && fh.PrimaryRefFrame < header.RefsPerFrame && fh.Seg.Enabled {
		if idx := fh.RefFrameIdx[fh.PrimaryRefFrame]; idx >= 0 && idx < header.NumRefFrames {
			if p := slots[idx]; p != nil && p.MiRows == fh.MiRows && p.MiCols == fh.MiCols && len(p.SegmentIDs) == n {
				copy(f.prevSeg, p.SegmentIDs)
			}
		}
	}
	if fh.UseRefFrameMvs && !fh.FrameIsIntra {
		f.motionFieldEstimation()
	}
	return f, nil
}

// motionFieldEstimation is the motion field estimation process (7.9).
func (f *Frame) motionFieldEstimation() {
	fh := f.fh
	w8, h8 := fh.MiCols>>1, fh.MiRows>>1
	f.w8 = w8
	for ref := header.LastFrame; ref <= header.AltrefFrame; ref++ {
		m := make([]Mv, w8*h8)
		for i := range m {
			m[i] = Mv{invalidMv, invalidMv}
		}
		f.mfmv[ref] = m
	}
	curGold := fh.OrderHints[header.GoldenFrame]
	lastAlt := f.refs[0].SavedOrderHints[header.AltrefFrame]
	if lastAlt != curGold {
		f.project(header.LastFrame, -1)
	}
	refStamp := mfmvStackSize - 2
	if relDist(f.seq, fh.OrderHints[header.BwdrefFrame], fh.OrderHint) > 0 {
		if f.project(header.BwdrefFrame, 1) {
			refStamp--
		}
	}
	if relDist(f.seq, fh.OrderHints[header.Altref2Frame], fh.OrderHint) > 0 {
		if f.project(header.Altref2Frame, 1) {
			refStamp--
		}
	}
	if relDist(f.seq, fh.OrderHints[header.AltrefFrame], fh.OrderHint) > 0 && refStamp >= 0 {
		if f.project(header.AltrefFrame, 1) {
			refStamp--
		}
	}
	if refStamp >= 0 {
		f.project(header.Last2Frame, -1)
	}
}

func round2Signed(x int64, n uint) int64 {
	if x >= 0 {
		return (x + (1 << (n - 1))) >> n
	}
	return -((-x + (1 << (n - 1))) >> n)
}

// mvProjection is the get mv projection process (7.9.3).
func mvProjection(mv Mv, num, den int) Mv {
	cd := min(maxFrameDistance, den)
	cn := min(max(num, -maxFrameDistance), maxFrameDistance)
	var out Mv
	for i := 0; i < 2; i++ {
		s := round2Signed(int64(mv[i])*int64(cn)*int64(divMult[cd]), 14)
		out[i] = int32(min(max(s, -(1<<14)+1), (1<<14)-1))
	}
	return out
}

// projectPos is project of the get block position process (7.9.4).
func projectPos(v8, delta, dstSign, max8, maxOff8 int) (int, bool) {
	base8 := (v8 >> 3) << 3
	var off int
	if delta >= 0 {
		off = delta >> (3 + 1 + 2)
	} else {
		off = -((-delta) >> (3 + 1 + 2))
	}
	v8 += dstSign * off
	ok := !(v8 < 0 || v8 >= max8 || v8 < base8-maxOff8 || v8 >= base8+8+maxOff8)
	return v8, ok
}

// project is the projection process (7.9.2).
func (f *Frame) project(src, dstSign int) bool {
	fh := f.fh
	s := f.refs[src-header.LastFrame]
	w8, h8 := fh.MiCols>>1, fh.MiRows>>1
	if s.MiRows != fh.MiRows || s.MiCols != fh.MiCols || s.FrameType == header.IntraOnlyFrame ||
		s.FrameType == header.KeyFrame || len(s.MfRefFrames) != fh.MiRows*fh.MiCols {
		return false
	}
	for y8 := 0; y8 < h8; y8++ {
		for x8 := 0; x8 < w8; x8++ {
			row, col := 2*y8+1, 2*x8+1
			srcRef := int(s.MfRefFrames[row*fh.MiCols+col])
			if srcRef <= header.IntraFrame {
				continue
			}
			refToCur := relDist(f.seq, fh.OrderHints[src], fh.OrderHint)
			refOffset := relDist(f.seq, fh.OrderHints[src], s.SavedOrderHints[srcRef])
			if abs(refToCur) > maxFrameDistance || abs(refOffset) > maxFrameDistance || refOffset <= 0 {
				continue
			}
			mv := s.MfMvs[row*fh.MiCols+col]
			proj := mvProjection(mv, refToCur*dstSign, refOffset)
			py, ok1 := projectPos(y8, int(proj[0]), dstSign, h8, maxOffsetHeight)
			px, ok2 := projectPos(x8, int(proj[1]), dstSign, w8, maxOffsetWidth)
			if !ok1 || !ok2 {
				continue
			}
			for dst := header.LastFrame; dst <= header.AltrefFrame; dst++ {
				refToDst := relDist(f.seq, fh.OrderHint, fh.OrderHints[dst])
				f.mfmv[dst][py*w8+px] = mvProjection(mv, refToDst, refOffset)
			}
		}
	}
	return true
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// State runs the motion field motion vector storage process (7.19) and
// returns what the reference frame update process (7.20) saves. Call it after
// every tile of the frame is decoded.
func (f *Frame) State() *FrameState { return f.StateInto(nil) }

// StateInto is State into st, reusing its arrays when they are large enough
// (st may be nil, or a state no reference slot holds any more).
func (f *Frame) StateInto(st *FrameState) *FrameState {
	fh := f.fh
	n := fh.MiRows * fh.MiCols
	if st == nil {
		st = &FrameState{}
	}
	*st = FrameState{
		MiRows: fh.MiRows, MiCols: fh.MiCols, UpscaledWidth: fh.UpscaledWidth, FrameHeight: fh.FrameHeight,
		BitDepth:  f.seq.Color.BitDepth,
		FrameType: fh.FrameType, OrderHint: fh.OrderHint,
		SavedOrderHints: fh.OrderHints,
		MfRefFrames:     grow(st.MfRefFrames, n),
		MfMvs:           grow(st.MfMvs, n),
		SegmentIDs:      grow(st.SegmentIDs, n),
		Pix:             st.Pix,
	}
	clear(st.MfMvs)
	for i := 0; i < n; i++ {
		st.MfRefFrames[i] = refNone
		for list := 0; list < 2; list++ {
			r := int(f.refFrames[2*i+list])
			if r <= header.IntraFrame {
				continue
			}
			if relDist(f.seq, fh.OrderHints[r], fh.OrderHint) < 0 {
				mv := f.mvs[2*i+list]
				if abs(int(mv[0])) <= refMvsLimit && abs(int(mv[1])) <= refMvsLimit {
					st.MfRefFrames[i] = int8(r)
					st.MfMvs[i] = mv
				}
			}
		}
	}
	if fh.Seg.Enabled && !fh.Seg.UpdateMap {
		copy(st.SegmentIDs, f.prevSeg)
	} else {
		copy(st.SegmentIDs, f.segIDs)
	}
	return st
}

// grow returns s resized to n elements, reusing its array when it can.
func grow[T any](s []T, n int) []T {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]T, n)
}

// StorePixels saves the post-filter picture src (numPlanes planes) as the
// samples of the reference, reusing the arrays it holds.
func (st *FrameState) StorePixels(src *[3]postfilter.Plane, numPlanes int) {
	for p := 0; p < 3; p++ {
		if p >= numPlanes {
			st.Pix[p], st.Stride[p] = st.Pix[p][:0], 0
			continue
		}
		pl := &src[p]
		st.Stride[p] = pl.W
		st.Pix[p] = grow(st.Pix[p], pl.W*pl.H)
		for y := 0; y < pl.H; y++ {
			copy(st.Pix[p][y*pl.W:(y+1)*pl.W], pl.Pix[y*pl.Stride:y*pl.Stride+pl.W])
		}
	}
}
