package header

import (
	"fmt"

	"github.com/go-avkit/av1/internal/bits"
)

// refState is the per-slot state saved by the reference frame update process
// (7.20) that frame headers depend on.
type refState struct {
	written         bool // some frame was stored in the slot
	valid           bool // RefValid
	frameID         uint32
	upscaledW       int
	frameW          int
	frameH          int
	renderW         int
	renderH         int
	miCols          int
	miRows          int
	frameType       FrameType
	subX, subY      uint8
	bitDepth        int
	orderHint       uint32
	savedOrderHints [TotalRefsPerFrame]uint32
	gm              GlobalMotion
	lfRefDeltas     [TotalRefsPerFrame]int
	lfModeDeltas    [2]int
	featureEnabled  [MaxSegments][SegLvlMax]bool
	featureData     [MaxSegments][SegLvlMax]int
	film            FilmGrain
	showable        bool
}

func defaultLFRefDeltas() [TotalRefsPerFrame]int {
	var d [TotalRefsPerFrame]int
	d[IntraFrame] = 1
	d[GoldenFrame] = -1
	d[AltrefFrame] = -1
	d[Altref2Frame] = -1
	return d
}

// fparser holds the state of one uncompressed_header() parse.
type fparser struct {
	r        *bits.Reader
	s        *SequenceHeader
	h        *FrameHeader
	lim      Limits
	refs     *[NumRefFrames]refState
	tid, sid int

	orderHints *[TotalRefsPerFrame]uint32
	curFrameID *uint32
	prevGm     [TotalRefsPerFrame][6]int32
}

func (p *fparser) relDist(a, b uint32) int {
	s := p.s
	if !s.EnableOrderHint {
		return 0
	}
	diff := int(a) - int(b)
	m := 1 << uint(s.OrderHintBits-1)
	return (diff & (m - 1)) - (diff & m)
}

func (p *fparser) fail(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrSyntax, fmt.Sprintf(format, a...))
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

// uncompressedHeader parses uncompressed_header() (5.9.2).
func (p *fparser) uncompressedHeader() error {
	r, s, h := p.r, p.s, p.h
	idLen := 0
	if s.FrameIDNumbersPresent {
		idLen = s.IDLen()
	}
	const allFrames = 1<<NumRefFrames - 1
	if s.ReducedStillPictureHdr {
		h.FrameType = KeyFrame
		h.FrameIsIntra = true
		h.ShowFrame = true
	} else {
		h.ShowExistingFrame = r.Bool()
		if h.ShowExistingFrame {
			return p.showExisting(idLen)
		}
		h.FrameType = FrameType(r.F(2))
		h.FrameIsIntra = h.FrameType == IntraOnlyFrame || h.FrameType == KeyFrame
		h.ShowFrame = r.Bool()
		if h.ShowFrame && s.DecoderModelInfoPresent && !s.Timing.EqualPictureInterval {
			p.temporalPointInfo()
		}
		if h.ShowFrame {
			h.ShowableFrame = h.FrameType != KeyFrame
		} else {
			h.ShowableFrame = r.Bool()
		}
		if h.FrameType == SwitchFrame || (h.FrameType == KeyFrame && h.ShowFrame) {
			h.ErrorResilientMode = true
		} else {
			h.ErrorResilientMode = r.Bool()
		}
	}
	if h.FrameType == KeyFrame && h.ShowFrame {
		for i := range p.refs {
			p.refs[i].valid = false
			p.refs[i].orderHint = 0
		}
		for i := 0; i < RefsPerFrame; i++ {
			p.orderHints[LastFrame+i] = 0
		}
	}
	h.DisableCdfUpdate = r.Bool()
	if s.SeqForceScreenContentTools == SelectScreenContentTools {
		h.AllowScreenContentTools = r.Bool()
	} else {
		h.AllowScreenContentTools = s.SeqForceScreenContentTools != 0
	}
	if h.AllowScreenContentTools {
		if s.SeqForceIntegerMV == SelectIntegerMV {
			h.ForceIntegerMV = r.Bool()
		} else {
			h.ForceIntegerMV = s.SeqForceIntegerMV != 0
		}
	}
	if h.FrameIsIntra {
		h.ForceIntegerMV = true
	}
	if s.FrameIDNumbersPresent {
		h.CurrentFrameID = r.F(idLen)
		*p.curFrameID = h.CurrentFrameID
		p.markRefFrames(idLen)
	}
	switch {
	case h.FrameType == SwitchFrame:
		h.FrameSizeOverrideFlag = true
	case s.ReducedStillPictureHdr:
	default:
		h.FrameSizeOverrideFlag = r.Bool()
	}
	h.OrderHint = r.F(s.OrderHintBits)
	if h.FrameIsIntra || h.ErrorResilientMode {
		h.PrimaryRefFrame = PrimaryRefNone
	} else {
		h.PrimaryRefFrame = r.Int(3)
	}
	if s.DecoderModelInfoPresent {
		h.BufferRemovalTimeFlag = r.Bool()
		if h.BufferRemovalTimeFlag {
			n := len(s.OperatingPoints)
			h.BufferRemovalTimePresent = make([]bool, n)
			h.BufferRemovalTime = make([]uint32, n)
			for op := 0; op < n; op++ {
				o := &s.OperatingPoints[op]
				if !o.DecoderModelPresent {
					continue
				}
				inTemporal := (o.Idc>>uint(p.tid))&1 != 0
				inSpatial := (o.Idc>>uint(p.sid+8))&1 != 0
				if o.Idc == 0 || (inTemporal && inSpatial) {
					bitsN := int(s.DecoderModel.BufferRemovalTimeLengthMinus1) + 1
					h.BufferRemovalTime[op] = r.F(bitsN)
					h.BufferRemovalTimePresent[op] = true
				}
			}
		}
	}
	if h.FrameType == SwitchFrame || (h.FrameType == KeyFrame && h.ShowFrame) {
		h.RefreshFrameFlags = allFrames
	} else {
		h.RefreshFrameFlags = uint8(r.F(8))
	}
	if !h.FrameIsIntra || h.RefreshFrameFlags != allFrames {
		if h.ErrorResilientMode && s.EnableOrderHint {
			h.RefOrderHintsPresent = true
			for i := 0; i < NumRefFrames; i++ {
				v := r.F(s.OrderHintBits)
				h.RefOrderHintRead[i] = v
				if v != p.refs[i].orderHint {
					p.refs[i].valid = false
					// Annex C.5: the slot takes the signalled hint.
					p.refs[i].orderHint = v
				}
			}
		}
	}
	// A cut stream is reported by frameSize / frameSizeWithRefs, which
	// return the reader's error before any reference is looked at.
	if h.FrameIsIntra {
		if err := p.frameSize(); err != nil {
			return err
		}
		p.renderSize()
		if h.AllowScreenContentTools && h.UpscaledWidth == h.FrameWidth {
			h.AllowIntrabc = r.Bool()
		}
	} else {
		if s.EnableOrderHint {
			h.FrameRefsShortSignaling = r.Bool()
			if h.FrameRefsShortSignaling {
				h.LastFrameIdx = r.Int(3)
				h.GoldFrameIdx = r.Int(3)
				p.setFrameRefs()
			}
		}
		for i := 0; i < RefsPerFrame; i++ {
			if !h.FrameRefsShortSignaling {
				h.RefFrameIdx[i] = r.Int(3)
			}
			if s.FrameIDNumbersPresent {
				h.DeltaFrameIDMinus1[i] = r.F(int(s.DeltaFrameIDLengthMinus2) + 2)
			}
		}
		if h.FrameSizeOverrideFlag && !h.ErrorResilientMode {
			if err := p.frameSizeWithRefs(); err != nil {
				return err
			}
		} else {
			if err := p.frameSize(); err != nil {
				return err
			}
			p.renderSize()
		}
		if !h.ForceIntegerMV {
			h.AllowHighPrecisionMV = r.Bool()
		}
		h.IsFilterSwitchable = r.Bool()
		if h.IsFilterSwitchable {
			h.InterpolationFilter = Switchable
		} else {
			h.InterpolationFilter = r.Int(2)
		}
		h.IsMotionModeSwitchable = r.Bool()
		if !(h.ErrorResilientMode || !s.EnableRefFrameMvs) {
			h.UseRefFrameMvs = r.Bool()
		}
		for i := 0; i < RefsPerFrame; i++ {
			if !p.refs[h.RefFrameIdx[i]].written {
				return fmt.Errorf("%w: ref_frame_idx[%d] = %d", ErrMissingReference, i, h.RefFrameIdx[i])
			}
			refFrame := LastFrame + i
			hint := p.refs[h.RefFrameIdx[i]].orderHint
			p.orderHints[refFrame] = hint
			if s.EnableOrderHint {
				h.RefFrameSignBias[refFrame] = p.relDist(hint, h.OrderHint) > 0
			}
		}
	}
	h.OrderHints = *p.orderHints
	if s.ReducedStillPictureHdr || h.DisableCdfUpdate {
		h.DisableFrameEndUpdateCdf = true
	} else {
		h.DisableFrameEndUpdateCdf = r.Bool()
	}
	// setup_past_independence / load_previous.
	p.prevGm = identityGM().Params
	if h.PrimaryRefFrame == PrimaryRefNone {
		h.LF.DeltaEnabled = true
		h.LF.RefDeltas = defaultLFRefDeltas()
	} else {
		// primary_ref_frame is only read on inter frames, whose seven
		// reference slots were all checked as written above.
		prev := &p.refs[h.RefFrameIdx[h.PrimaryRefFrame]]
		p.prevGm = prev.gm.Params
		h.LF.RefDeltas = prev.lfRefDeltas
		h.LF.ModeDeltas = prev.lfModeDeltas
		h.Seg.FeatureEnabled = prev.featureEnabled
		h.Seg.FeatureData = prev.featureData
	}
	if err := p.tileInfo(); err != nil {
		return err
	}
	p.quantizationParams()
	p.segmentationParams()
	p.deltaQParams()
	p.deltaLFParams()
	p.lossless()
	p.loopFilterParams()
	p.cdefParams()
	p.lrParams()
	p.readTxMode()
	if !h.FrameIsIntra {
		h.ReferenceSelect = r.Bool()
	}
	p.skipModeParams()
	if !(h.FrameIsIntra || h.ErrorResilientMode || !s.EnableWarpedMotion) {
		h.AllowWarpedMotion = r.Bool()
	}
	h.ReducedTxSet = r.Bool()
	p.globalMotionParams()
	if err := p.filmGrainParams(); err != nil {
		return err
	}
	return r.Err()
}

func (p *fparser) temporalPointInfo() {
	n := int(p.s.DecoderModel.FramePresentationTimeLengthMinus1) + 1
	p.h.FramePresentationTime = p.r.F(n)
}

func (p *fparser) showExisting(idLen int) error {
	r, s, h := p.r, p.s, p.h
	h.FrameToShowMapIdx = r.Int(3)
	if s.DecoderModelInfoPresent && !s.Timing.EqualPictureInterval {
		p.temporalPointInfo()
	}
	if s.FrameIDNumbersPresent {
		h.DisplayFrameID = r.F(idLen)
	}
	if r.Err() != nil {
		return r.Err()
	}
	ref := &p.refs[h.FrameToShowMapIdx]
	if !ref.written {
		return fmt.Errorf("%w: show_existing_frame of slot %d", ErrMissingReference, h.FrameToShowMapIdx)
	}
	if !ref.showable {
		return fmt.Errorf("%w: slot %d holds a frame that is not showable", ErrSyntax, h.FrameToShowMapIdx)
	}
	h.FrameType = ref.frameType
	h.ShowFrame = true
	h.ShowableFrame = ref.showable
	h.FrameIsIntra = h.FrameType == KeyFrame || h.FrameType == IntraOnlyFrame
	if h.FrameType == KeyFrame {
		h.RefreshFrameFlags = 1<<NumRefFrames - 1
	}
	h.CurrentFrameID = ref.frameID
	h.UpscaledWidth, h.FrameWidth, h.FrameHeight = ref.upscaledW, ref.frameW, ref.frameH
	h.RenderWidth, h.RenderHeight = ref.renderW, ref.renderH
	h.MiCols, h.MiRows = ref.miCols, ref.miRows
	h.OrderHint = ref.orderHint
	h.OrderHints = ref.savedOrderHints
	h.GM = ref.gm
	if s.FilmGrainParamsPresent {
		h.FilmGrain = ref.film
	}
	h.LF.RefDeltas, h.LF.ModeDeltas = ref.lfRefDeltas, ref.lfModeDeltas
	h.Seg.FeatureEnabled, h.Seg.FeatureData = ref.featureEnabled, ref.featureData
	return nil
}

// markRefFrames is mark_ref_frames() (5.9.4).
func (p *fparser) markRefFrames(idLen int) {
	diffLen := int(p.s.DeltaFrameIDLengthMinus2) + 2
	cur := int64(p.h.CurrentFrameID)
	for i := range p.refs {
		id := int64(p.refs[i].frameID)
		if cur > 1<<uint(diffLen) {
			if id > cur || id < cur-(1<<uint(diffLen)) {
				p.refs[i].valid = false
			}
		} else {
			if id > cur && id < (1<<uint(idLen))+cur-(1<<uint(diffLen)) {
				p.refs[i].valid = false
			}
		}
	}
}

// frameSize is frame_size() (5.9.5).
func (p *fparser) frameSize() error {
	r, s, h := p.r, p.s, p.h
	if h.FrameSizeOverrideFlag {
		w := uint64(r.F(int(s.FrameWidthBitsMinus1)+1)) + 1
		ht := uint64(r.F(int(s.FrameHeightBitsMinus1)+1)) + 1
		if w > uint64(s.MaxFrameWidth()) {
			return &LimitError{"frame_width_minus_1+1", w, uint64(s.MaxFrameWidth())}
		}
		if ht > uint64(s.MaxFrameHeight()) {
			return &LimitError{"frame_height_minus_1+1", ht, uint64(s.MaxFrameHeight())}
		}
		h.FrameWidth, h.FrameHeight = int(w), int(ht)
	} else {
		h.FrameWidth, h.FrameHeight = int(s.MaxFrameWidth()), int(s.MaxFrameHeight())
	}
	return p.superresAndSize()
}

// superresAndSize is superres_params() then compute_image_size().
func (p *fparser) superresAndSize() error {
	r, s, h := p.r, p.s, p.h
	if s.EnableSuperres {
		h.UseSuperres = r.Bool()
	}
	if h.UseSuperres {
		h.SuperresDenom = r.Int(SuperresDenomBits) + SuperresDenomMin
	} else {
		h.SuperresDenom = SuperresNum
	}
	h.UpscaledWidth = h.FrameWidth
	h.FrameWidth = (h.UpscaledWidth*SuperresNum + h.SuperresDenom/2) / h.SuperresDenom
	if err := p.lim.checkSize(uint64(h.UpscaledWidth), uint64(h.FrameHeight)); err != nil {
		return err
	}
	h.MiCols = 2 * ((h.FrameWidth + 7) >> 3)
	h.MiRows = 2 * ((h.FrameHeight + 7) >> 3)
	return r.Err()
}

func (p *fparser) renderSize() {
	r, h := p.r, p.h
	h.RenderAndFrameSizeDifferent = r.Bool()
	if h.RenderAndFrameSizeDifferent {
		h.RenderWidth = r.Int(16) + 1
		h.RenderHeight = r.Int(16) + 1
	} else {
		h.RenderWidth, h.RenderHeight = h.UpscaledWidth, h.FrameHeight
	}
}

// frameSizeWithRefs is frame_size_with_refs() (5.9.7).
func (p *fparser) frameSizeWithRefs() error {
	r, h := p.r, p.h
	for i := 0; i < RefsPerFrame; i++ {
		if r.Bool() {
			h.FoundRef = true
			// An unwritten slot is refused by the reference check that
			// follows the size (all seven slots are checked).
			ref := &p.refs[h.RefFrameIdx[i]]
			h.UpscaledWidth = ref.upscaledW
			h.FrameWidth = h.UpscaledWidth
			h.FrameHeight = ref.frameH
			h.RenderWidth, h.RenderHeight = ref.renderW, ref.renderH
			break
		}
	}
	if !h.FoundRef {
		if err := p.frameSize(); err != nil {
			return err
		}
		p.renderSize()
		return r.Err()
	}
	return p.superresAndSize()
}

// setFrameRefs is the set frame refs process (7.8).
func (p *fparser) setFrameRefs() {
	h, s := p.h, p.s
	var idx [RefsPerFrame]int
	for i := range idx {
		idx[i] = -1
	}
	idx[0] = h.LastFrameIdx
	idx[GoldenFrame-LastFrame] = h.GoldFrameIdx
	var used [NumRefFrames]bool
	used[h.LastFrameIdx] = true
	used[h.GoldFrameIdx] = true
	curFrameHint := 1 << uint(s.OrderHintBits-1)
	var shifted [NumRefFrames]int
	for i := range shifted {
		shifted[i] = curFrameHint + p.relDist(p.refs[i].orderHint, h.OrderHint)
	}
	latestBackward := func() int {
		ref, latest := -1, 0
		for i := 0; i < NumRefFrames; i++ {
			hint := shifted[i]
			if !used[i] && hint >= curFrameHint && (ref < 0 || hint >= latest) {
				ref, latest = i, hint
			}
		}
		return ref
	}
	earliestBackward := func() int {
		ref, earliest := -1, 0
		for i := 0; i < NumRefFrames; i++ {
			hint := shifted[i]
			if !used[i] && hint >= curFrameHint && (ref < 0 || hint < earliest) {
				ref, earliest = i, hint
			}
		}
		return ref
	}
	latestForward := func() int {
		ref, latest := -1, 0
		for i := 0; i < NumRefFrames; i++ {
			hint := shifted[i]
			if !used[i] && hint < curFrameHint && (ref < 0 || hint >= latest) {
				ref, latest = i, hint
			}
		}
		return ref
	}
	if ref := latestBackward(); ref >= 0 {
		idx[AltrefFrame-LastFrame] = ref
		used[ref] = true
	}
	if ref := earliestBackward(); ref >= 0 {
		idx[BwdrefFrame-LastFrame] = ref
		used[ref] = true
	}
	if ref := earliestBackward(); ref >= 0 {
		idx[Altref2Frame-LastFrame] = ref
		used[ref] = true
	}
	for _, refFrame := range [...]int{Last2Frame, Last3Frame, BwdrefFrame, Altref2Frame, AltrefFrame} {
		if idx[refFrame-LastFrame] < 0 {
			if ref := latestForward(); ref >= 0 {
				idx[refFrame-LastFrame] = ref
				used[ref] = true
			}
		}
	}
	ref, earliest := -1, 0
	for i := 0; i < NumRefFrames; i++ {
		if hint := shifted[i]; ref < 0 || hint < earliest {
			ref, earliest = i, hint
		}
	}
	for i := range idx {
		if idx[i] < 0 {
			idx[i] = ref
		}
	}
	h.RefFrameIdx = idx
}

func tileLog2(blk, target int) int {
	k := 0
	for (blk << uint(k)) < target {
		k++
	}
	return k
}

// tileInfo is tile_info() (5.9.15).
func (p *fparser) tileInfo() error {
	r, s, h := p.r, p.s, p.h
	t := &h.Tile
	sbShift := 4
	if s.Use128x128Superblock {
		sbShift = 5
	}
	sbCols := (h.MiCols + (1 << uint(sbShift)) - 1) >> uint(sbShift)
	sbRows := (h.MiRows + (1 << uint(sbShift)) - 1) >> uint(sbShift)
	sbSize := sbShift + 2
	maxTileWidthSb := MaxTileWidth >> uint(sbSize)
	maxTileAreaSb := MaxTileArea >> uint(2*sbSize)
	minLog2TileCols := tileLog2(maxTileWidthSb, sbCols)
	maxLog2TileCols := tileLog2(1, min(sbCols, MaxTileColsSpec))
	maxLog2TileRows := tileLog2(1, min(sbRows, MaxTileRows))
	minLog2Tiles := max(minLog2TileCols, tileLog2(maxTileAreaSb, sbRows*sbCols))

	t.Uniform = r.Bool()
	if t.Uniform {
		t.ColsLog2 = minLog2TileCols
		for t.ColsLog2 < maxLog2TileCols {
			if r.Bool() {
				t.ColsLog2++
			} else {
				break
			}
		}
		tileWidthSb := (sbCols + (1 << uint(t.ColsLog2)) - 1) >> uint(t.ColsLog2)
		for start := 0; start < sbCols; start += tileWidthSb {
			t.MiColStarts = append(t.MiColStarts, start<<uint(sbShift))
		}
		t.Cols = len(t.MiColStarts)
		t.MiColStarts = append(t.MiColStarts, h.MiCols)

		minLog2TileRows := max(minLog2Tiles-t.ColsLog2, 0)
		t.RowsLog2 = minLog2TileRows
		for t.RowsLog2 < maxLog2TileRows {
			if r.Bool() {
				t.RowsLog2++
			} else {
				break
			}
		}
		tileHeightSb := (sbRows + (1 << uint(t.RowsLog2)) - 1) >> uint(t.RowsLog2)
		for start := 0; start < sbRows; start += tileHeightSb {
			t.MiRowStarts = append(t.MiRowStarts, start<<uint(sbShift))
		}
		t.Rows = len(t.MiRowStarts)
		t.MiRowStarts = append(t.MiRowStarts, h.MiRows)
	} else {
		widest := 0
		for start := 0; start < sbCols; {
			if len(t.MiColStarts) >= MaxTileColsSpec {
				return &LimitError{"tile columns", uint64(len(t.MiColStarts)) + 1, MaxTileColsSpec}
			}
			t.MiColStarts = append(t.MiColStarts, start<<uint(sbShift))
			maxWidth := min(sbCols-start, maxTileWidthSb)
			size := int(r.Ns(uint32(maxWidth))) + 1
			widest = max(size, widest)
			start += size
		}
		t.Cols = len(t.MiColStarts)
		t.MiColStarts = append(t.MiColStarts, h.MiCols)
		t.ColsLog2 = tileLog2(1, t.Cols)

		if minLog2Tiles > 0 {
			maxTileAreaSb = (sbRows * sbCols) >> uint(minLog2Tiles+1)
		} else {
			maxTileAreaSb = sbRows * sbCols
		}
		maxTileHeightSb := max(maxTileAreaSb/widest, 1)
		for start := 0; start < sbRows; {
			if len(t.MiRowStarts) >= MaxTileRows {
				return &LimitError{"tile rows", uint64(len(t.MiRowStarts)) + 1, MaxTileRows}
			}
			t.MiRowStarts = append(t.MiRowStarts, start<<uint(sbShift))
			maxHeight := min(sbRows-start, maxTileHeightSb)
			size := int(r.Ns(uint32(maxHeight))) + 1
			start += size
		}
		t.Rows = len(t.MiRowStarts)
		t.MiRowStarts = append(t.MiRowStarts, h.MiRows)
		t.RowsLog2 = tileLog2(1, t.Rows)
	}
	if t.Cols > p.lim.MaxTileCols {
		return &LimitError{"tile columns", uint64(t.Cols), uint64(p.lim.MaxTileCols)}
	}
	if t.Cols*t.Rows > p.lim.MaxTiles {
		return &LimitError{"tiles", uint64(t.Cols * t.Rows), uint64(p.lim.MaxTiles)}
	}
	if t.ColsLog2 > 0 || t.RowsLog2 > 0 {
		t.ContextUpdateTileID = r.Int(t.RowsLog2 + t.ColsLog2)
		t.TileSizeBytes = r.Int(2) + 1
		if t.ContextUpdateTileID >= t.Cols*t.Rows {
			return p.fail("context_update_tile_id %d >= %d tiles", t.ContextUpdateTileID, t.Cols*t.Rows)
		}
	}
	return r.Err()
}

func (p *fparser) readDeltaQ() int {
	if p.r.Bool() {
		return p.r.Su(7)
	}
	return 0
}

// quantizationParams is quantization_params() (5.9.12).
func (p *fparser) quantizationParams() {
	r, s, q := p.r, p.s, &p.h.Quant
	q.BaseQIdx = r.Int(8)
	q.DeltaQYDc = p.readDeltaQ()
	if s.Color.NumPlanes > 1 {
		if s.Color.SeparateUVDeltaQ {
			q.DiffUVDelta = r.Bool()
		}
		q.DeltaQUDc = p.readDeltaQ()
		q.DeltaQUAc = p.readDeltaQ()
		if q.DiffUVDelta {
			q.DeltaQVDc = p.readDeltaQ()
			q.DeltaQVAc = p.readDeltaQ()
		} else {
			q.DeltaQVDc = q.DeltaQUDc
			q.DeltaQVAc = q.DeltaQUAc
		}
	}
	q.UsingQMatrix = r.Bool()
	if q.UsingQMatrix {
		q.QMY = r.Int(4)
		q.QMU = r.Int(4)
		if !s.Color.SeparateUVDeltaQ {
			q.QMV = q.QMU
		} else {
			q.QMV = r.Int(4)
		}
	}
}

var (
	segFeatureBits   = [SegLvlMax]int{8, 6, 6, 6, 6, 3, 0, 0}
	segFeatureSigned = [SegLvlMax]bool{true, true, true, true, true, false, false, false}
	segFeatureMax    = [SegLvlMax]int{255, MaxLoopFilter, MaxLoopFilter, MaxLoopFilter, MaxLoopFilter, 7, 0, 0}
)

// segmentationParams is segmentation_params() (5.9.14).
func (p *fparser) segmentationParams() {
	r, h := p.r, p.h
	g := &h.Seg
	g.Enabled = r.Bool()
	if !g.Enabled {
		g.FeatureEnabled = [MaxSegments][SegLvlMax]bool{}
		g.FeatureData = [MaxSegments][SegLvlMax]int{}
	} else {
		if h.PrimaryRefFrame == PrimaryRefNone {
			g.UpdateMap, g.TemporalUpdate, g.UpdateData = true, false, true
		} else {
			g.UpdateMap = r.Bool()
			if g.UpdateMap {
				g.TemporalUpdate = r.Bool()
			}
			g.UpdateData = r.Bool()
		}
		if g.UpdateData {
			for i := 0; i < MaxSegments; i++ {
				for j := 0; j < SegLvlMax; j++ {
					en := r.Bool()
					g.FeatureEnabled[i][j] = en
					clipped := 0
					if en {
						n, lim := segFeatureBits[j], segFeatureMax[j]
						if segFeatureSigned[j] {
							clipped = clip3(-lim, lim, r.Su(1+n))
						} else {
							clipped = clip3(0, lim, int(r.F(n)))
						}
					}
					g.FeatureData[i][j] = clipped
				}
			}
		}
	}
	g.SegIDPreSkip, g.LastActiveSegID = false, 0
	for i := 0; i < MaxSegments; i++ {
		for j := 0; j < SegLvlMax; j++ {
			if g.FeatureEnabled[i][j] {
				g.LastActiveSegID = i
				if j >= SegLvlRefFrame {
					g.SegIDPreSkip = true
				}
			}
		}
	}
}

func (p *fparser) deltaQParams() {
	h := p.h
	if h.Quant.BaseQIdx > 0 {
		h.DeltaQ.Present = p.r.Bool()
	}
	if h.DeltaQ.Present {
		h.DeltaQ.Res = p.r.Int(2)
	}
}

func (p *fparser) deltaLFParams() {
	h := p.h
	if h.DeltaQ.Present {
		if !h.AllowIntrabc {
			h.DeltaLF.Present = p.r.Bool()
		}
		if h.DeltaLF.Present {
			h.DeltaLF.Res = p.r.Int(2)
			h.DeltaLF.Multi = p.r.Bool()
		}
	}
}

// lossless computes CodedLossless, LosslessArray, SegQMLevel and AllLossless.
func (p *fparser) lossless() {
	h := p.h
	q := &h.Quant
	h.CodedLossless = true
	for seg := 0; seg < MaxSegments; seg++ {
		qindex := q.BaseQIdx
		if h.Seg.Enabled && h.Seg.FeatureEnabled[seg][SegLvlAltQ] {
			qindex = clip3(0, 255, q.BaseQIdx+h.Seg.FeatureData[seg][SegLvlAltQ])
		}
		ll := qindex == 0 && q.DeltaQYDc == 0 && q.DeltaQUAc == 0 && q.DeltaQUDc == 0 && q.DeltaQVAc == 0 && q.DeltaQVDc == 0
		h.LosslessArray[seg] = ll
		if !ll {
			h.CodedLossless = false
		}
		if q.UsingQMatrix {
			if ll {
				h.SegQMLevel[0][seg], h.SegQMLevel[1][seg], h.SegQMLevel[2][seg] = 15, 15, 15
			} else {
				h.SegQMLevel[0][seg], h.SegQMLevel[1][seg], h.SegQMLevel[2][seg] = q.QMY, q.QMU, q.QMV
			}
		}
	}
	h.AllLossless = h.CodedLossless && h.FrameWidth == h.UpscaledWidth
}

// loopFilterParams is loop_filter_params() (5.9.11).
func (p *fparser) loopFilterParams() {
	r, h := p.r, p.h
	lf := &h.LF
	if h.CodedLossless || h.AllowIntrabc {
		lf.Level[0], lf.Level[1] = 0, 0
		lf.RefDeltas = defaultLFRefDeltas()
		lf.ModeDeltas = [2]int{}
		return
	}
	lf.Level[0] = r.Int(6)
	lf.Level[1] = r.Int(6)
	if p.s.Color.NumPlanes > 1 && (lf.Level[0] != 0 || lf.Level[1] != 0) {
		lf.Level[2] = r.Int(6)
		lf.Level[3] = r.Int(6)
	}
	lf.Sharpness = r.Int(3)
	lf.DeltaEnabled = r.Bool()
	if lf.DeltaEnabled {
		lf.DeltaUpdate = r.Bool()
		if lf.DeltaUpdate {
			for i := 0; i < TotalRefsPerFrame; i++ {
				if r.Bool() {
					lf.RefDeltas[i] = r.Su(7)
				}
			}
			for i := 0; i < 2; i++ {
				if r.Bool() {
					lf.ModeDeltas[i] = r.Su(7)
				}
			}
		}
	}
}

// cdefParams is cdef_params() (5.9.19).
func (p *fparser) cdefParams() {
	r, h := p.r, p.h
	c := &h.Cdef
	if h.CodedLossless || h.AllowIntrabc || !p.s.EnableCdef {
		c.Bits = 0
		c.Damping = 3
		return
	}
	c.Damping = r.Int(2) + 3
	c.Bits = r.Int(2)
	for i := 0; i < 1<<uint(c.Bits); i++ {
		c.YPriStrength[i] = r.Int(4)
		c.YSecStrength[i] = r.Int(2)
		if c.YSecStrength[i] == 3 {
			c.YSecStrength[i]++
		}
		if p.s.Color.NumPlanes > 1 {
			c.UVPriStrength[i] = r.Int(4)
			c.UVSecStrength[i] = r.Int(2)
			if c.UVSecStrength[i] == 3 {
				c.UVSecStrength[i]++
			}
		}
	}
}

var remapLrType = [4]uint8{RestoreNone, RestoreSwitchable, RestoreWiener, RestoreSgrproj}

// lrParams is lr_params() (5.9.20).
func (p *fparser) lrParams() {
	r, h, s := p.r, p.h, p.s
	l := &h.Lr
	if h.AllLossless || h.AllowIntrabc || !s.EnableRestoration {
		return
	}
	for i := 0; i < s.Color.NumPlanes; i++ {
		l.Type[i] = remapLrType[r.Int(2)]
		if l.Type[i] != RestoreNone {
			l.UsesLr = true
			if i > 0 {
				l.UsesChromaLr = true
			}
		}
	}
	if l.UsesLr {
		if s.Use128x128Superblock {
			l.UnitShift = r.Int(1) + 1
		} else {
			l.UnitShift = r.Int(1)
			if l.UnitShift != 0 {
				l.UnitShift += r.Int(1)
			}
		}
		l.LoopRestorationSize[0] = 256 >> uint(2-l.UnitShift)
		if s.Color.SubsamplingX != 0 && s.Color.SubsamplingY != 0 && l.UsesChromaLr {
			l.UVShift = r.Int(1)
		}
		l.LoopRestorationSize[1] = l.LoopRestorationSize[0] >> uint(l.UVShift)
		l.LoopRestorationSize[2] = l.LoopRestorationSize[0] >> uint(l.UVShift)
	}
}

func (p *fparser) readTxMode() {
	h := p.h
	switch {
	case h.CodedLossless:
		h.TxMode = Only4x4
	case p.r.Bool():
		h.TxMode = TxModeSelect
	default:
		h.TxMode = TxModeLargest
	}
}

// skipModeParams is skip_mode_params() (5.9.22).
func (p *fparser) skipModeParams() {
	h, s := p.h, p.s
	if !(h.FrameIsIntra || !h.ReferenceSelect || !s.EnableOrderHint) {
		forwardIdx, backwardIdx := -1, -1
		var forwardHint, backwardHint uint32
		for i := 0; i < RefsPerFrame; i++ {
			refHint := p.refs[h.RefFrameIdx[i]].orderHint
			if p.relDist(refHint, h.OrderHint) < 0 {
				if forwardIdx < 0 || p.relDist(refHint, forwardHint) > 0 {
					forwardIdx, forwardHint = i, refHint
				}
			} else if p.relDist(refHint, h.OrderHint) > 0 {
				if backwardIdx < 0 || p.relDist(refHint, backwardHint) < 0 {
					backwardIdx, backwardHint = i, refHint
				}
			}
		}
		switch {
		case forwardIdx < 0:
		case backwardIdx >= 0:
			h.SkipModeAllowed = true
			h.SkipModeFrame = [2]int{LastFrame + min(forwardIdx, backwardIdx), LastFrame + max(forwardIdx, backwardIdx)}
		default:
			secondForwardIdx := -1
			var secondForwardHint uint32
			for i := 0; i < RefsPerFrame; i++ {
				refHint := p.refs[h.RefFrameIdx[i]].orderHint
				if p.relDist(refHint, forwardHint) < 0 {
					if secondForwardIdx < 0 || p.relDist(refHint, secondForwardHint) > 0 {
						secondForwardIdx, secondForwardHint = i, refHint
					}
				}
			}
			if secondForwardIdx >= 0 {
				h.SkipModeAllowed = true
				h.SkipModeFrame = [2]int{LastFrame + min(forwardIdx, secondForwardIdx), LastFrame + max(forwardIdx, secondForwardIdx)}
			}
		}
	}
	if h.SkipModeAllowed {
		h.SkipModePresent = p.r.Bool()
	}
}

// globalMotionParams is global_motion_params() (5.9.24).
func (p *fparser) globalMotionParams() {
	r, h := p.r, p.h
	h.GM = identityGM()
	if h.FrameIsIntra {
		return
	}
	for ref := LastFrame; ref <= AltrefFrame; ref++ {
		typ := uint8(Identity)
		if r.Bool() { // is_global
			if r.Bool() { // is_rot_zoom
				typ = RotZoom
			} else if r.Bool() { // is_translation
				typ = Translation
			} else {
				typ = Affine
			}
		}
		h.GM.Type[ref] = typ
		if typ >= RotZoom {
			p.readGlobalParam(typ, ref, 2)
			p.readGlobalParam(typ, ref, 3)
			if typ == Affine {
				p.readGlobalParam(typ, ref, 4)
				p.readGlobalParam(typ, ref, 5)
			} else {
				h.GM.Params[ref][4] = -h.GM.Params[ref][3]
				h.GM.Params[ref][5] = h.GM.Params[ref][2]
			}
		}
		if typ >= Translation {
			p.readGlobalParam(typ, ref, 0)
			p.readGlobalParam(typ, ref, 1)
		}
	}
}

// Global motion constants (spec section 3).
const (
	gmAbsAlphaBits      = 12
	gmAlphaPrecBits     = 15
	gmAbsTransOnlyBits  = 9
	gmTransOnlyPrecBits = 3
	gmAbsTransBits      = 12
	gmTransPrecBits     = 6
)

func (p *fparser) readGlobalParam(typ uint8, ref, idx int) {
	h := p.h
	absBits, precBits := gmAbsAlphaBits, gmAlphaPrecBits
	if idx < 2 {
		if typ == Translation {
			hp := 0
			if !h.AllowHighPrecisionMV {
				hp = 1
			}
			absBits = gmAbsTransOnlyBits - hp
			precBits = gmTransOnlyPrecBits - hp
		} else {
			absBits, precBits = gmAbsTransBits, gmTransPrecBits
		}
	}
	precDiff := WarpedModelPrecBits - precBits
	round, sub := 0, 0
	if idx%3 == 2 {
		round = 1 << WarpedModelPrecBits
		sub = 1 << uint(precBits)
	}
	mx := 1 << uint(absBits)
	rr := (int(p.prevGm[ref][idx]) >> uint(precDiff)) - sub
	v := p.decodeSignedSubexpWithRef(-mx, mx+1, rr)
	h.GM.Params[ref][idx] = int32(v<<uint(precDiff) + round)
}

func (p *fparser) decodeSignedSubexpWithRef(low, high, r int) int {
	return p.decodeUnsignedSubexpWithRef(high-low, r-low) + low
}

func (p *fparser) decodeUnsignedSubexpWithRef(mx, r int) int {
	v := p.decodeSubexp(mx)
	if (r << 1) <= mx {
		return inverseRecenter(r, v)
	}
	return mx - 1 - inverseRecenter(mx-1-r, v)
}

func (p *fparser) decodeSubexp(numSyms int) int {
	i, mk, k := 0, 0, 3
	for p.r.Err() == nil {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << uint(b2)
		if numSyms <= mk+3*a {
			return int(p.r.Ns(uint32(numSyms-mk))) + mk
		}
		if p.r.Bool() {
			i++
			mk += a
		} else {
			return p.r.Int(b2) + mk
		}
	}
	return 0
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

// filmGrainParams is film_grain_params() (5.9.30).
func (p *fparser) filmGrainParams() error {
	r, h, s := p.r, p.h, p.s
	g := &h.FilmGrain
	if !s.FilmGrainParamsPresent || (!h.ShowFrame && !h.ShowableFrame) {
		*g = FilmGrain{}
		return nil
	}
	g.ApplyGrain = r.Bool()
	if !g.ApplyGrain {
		*g = FilmGrain{}
		return nil
	}
	g.GrainSeed = uint16(r.F(16))
	if h.FrameType == InterFrame {
		g.UpdateGrain = r.Bool()
	} else {
		g.UpdateGrain = true
	}
	if !g.UpdateGrain {
		g.FilmGrainParamsRefIdx = uint8(r.F(3))
		seed := g.GrainSeed
		ref := &p.refs[g.FilmGrainParamsRefIdx]
		if r.Err() != nil {
			return r.Err()
		}
		if !ref.written {
			return fmt.Errorf("%w: film_grain_params_ref_idx %d", ErrMissingReference, g.FilmGrainParamsRefIdx)
		}
		*g = ref.film
		g.GrainSeed = seed
		return nil
	}
	g.NumYPoints = uint8(r.F(4))
	if g.NumYPoints > 14 {
		return &LimitError{"num_y_points", uint64(g.NumYPoints), 14}
	}
	for i := 0; i < int(g.NumYPoints); i++ {
		g.PointYValue[i] = uint8(r.F(8))
		g.PointYScaling[i] = uint8(r.F(8))
	}
	if !s.Color.MonoChrome {
		g.ChromaScalingFromLuma = r.Bool()
	}
	if s.Color.MonoChrome || g.ChromaScalingFromLuma ||
		(s.Color.SubsamplingX == 1 && s.Color.SubsamplingY == 1 && g.NumYPoints == 0) {
		g.NumCbPoints, g.NumCrPoints = 0, 0
	} else {
		g.NumCbPoints = uint8(r.F(4))
		if g.NumCbPoints > 10 {
			return &LimitError{"num_cb_points", uint64(g.NumCbPoints), 10}
		}
		for i := 0; i < int(g.NumCbPoints); i++ {
			g.PointCbValue[i] = uint8(r.F(8))
			g.PointCbScaling[i] = uint8(r.F(8))
		}
		g.NumCrPoints = uint8(r.F(4))
		if g.NumCrPoints > 10 {
			return &LimitError{"num_cr_points", uint64(g.NumCrPoints), 10}
		}
		for i := 0; i < int(g.NumCrPoints); i++ {
			g.PointCrValue[i] = uint8(r.F(8))
			g.PointCrScaling[i] = uint8(r.F(8))
		}
	}
	g.GrainScalingMinus8 = uint8(r.F(2))
	g.ArCoeffLag = uint8(r.F(2))
	lag := int(g.ArCoeffLag)
	numPosLuma := 2 * lag * (lag + 1)
	numPosChroma := numPosLuma
	if g.NumYPoints != 0 {
		numPosChroma = numPosLuma + 1
		for i := 0; i < numPosLuma; i++ {
			g.ArCoeffsYPlus128[i] = uint8(r.F(8))
		}
	}
	if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
		for i := 0; i < numPosChroma; i++ {
			g.ArCoeffsCbPlus128[i] = uint8(r.F(8))
		}
	}
	if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
		for i := 0; i < numPosChroma; i++ {
			g.ArCoeffsCrPlus128[i] = uint8(r.F(8))
		}
	}
	g.ArCoeffShiftMinus6 = uint8(r.F(2))
	g.GrainScaleShift = uint8(r.F(2))
	if g.NumCbPoints != 0 {
		g.CbMult = uint8(r.F(8))
		g.CbLumaMult = uint8(r.F(8))
		g.CbOffset = uint16(r.F(9))
	}
	if g.NumCrPoints != 0 {
		g.CrMult = uint8(r.F(8))
		g.CrLumaMult = uint8(r.F(8))
		g.CrOffset = uint16(r.F(9))
	}
	g.OverlapFlag = r.Bool()
	g.ClipToRestrictedRange = r.Bool()
	return r.Err()
}
