package header

import (
	"fmt"

	"github.com/go-avkit/av1/internal/bits"
	"github.com/go-avkit/av1/obu"
)

// Result is what Decode extracted from one OBU. Fields not relevant to the
// OBU type are nil.
type Result struct {
	// Dropped is true when the OBU is outside the selected operating point
	// (5.3.1) and was ignored.
	Dropped bool
	Seq     *SequenceHeader
	// Frame is set for frame header, frame and redundant frame header OBUs.
	Frame *FrameHeader
	// FrameCopy is true when Frame repeats the header already seen
	// (frame_header_copy(), 5.9.1).
	FrameCopy bool
	// Tiles is set for tile group and frame OBUs.
	Tiles *TileGroup
}

// Decoder tracks the state needed to parse headers across OBUs: the active
// sequence header and the reference slots written by the reference frame
// update process (7.20).
type Decoder struct {
	Limits Limits
	// OperatingPoint selects the operating point (default 0).
	OperatingPoint int

	seq        *SequenceHeader
	refs       [NumRefFrames]refState
	orderHints [TotalRefsPerFrame]uint32
	curFrameID uint32
	seenHeader bool
	frame      *FrameHeader
	nextTile   int
}

// Sequence returns the active sequence header, or nil.
func (d *Decoder) Sequence() *SequenceHeader { return d.seq }

// Decode parses one OBU. Tile data is located, not decoded.
func (d *Decoder) Decode(o obu.OBU) (Result, error) {
	var res Result
	switch o.Type {
	case obu.TypeSequenceHeader:
		s, err := ParseSequenceHeader(o.Payload, d.Limits)
		if err != nil {
			return res, err
		}
		d.seq = s
		res.Seq = s
		return res, nil
	case obu.TypeTemporalDelimiter:
		d.seenHeader = false
		return res, nil
	case obu.TypeFrameHeader, obu.TypeFrame, obu.TypeRedundantFrameHeader, obu.TypeTileGroup:
	default:
		return res, nil
	}
	if d.seq == nil {
		return res, ErrNoSequenceHeader
	}
	if d.OperatingPoint < 0 || d.OperatingPoint >= len(d.seq.OperatingPoints) {
		return res, fmt.Errorf("%w: operating point %d of %d", ErrSyntax, d.OperatingPoint, len(d.seq.OperatingPoints))
	}
	idc := d.seq.OperatingPoints[d.OperatingPoint].Idc
	if o.ExtensionFlag && idc != 0 {
		in := (idc>>uint(o.TemporalID))&1 != 0 && (idc>>uint(o.SpatialID+8))&1 != 0
		if !in {
			res.Dropped = true
			return res, nil
		}
	}
	switch o.Type {
	case obu.TypeTileGroup:
		// seenHeader implies d.frame != nil (they are set together).
		if !d.seenHeader {
			return res, fmt.Errorf("%w: tile group without a frame header", ErrSyntax)
		}
		tg, err := d.parseTileGroup(o.Payload, 0)
		if err != nil {
			return res, err
		}
		res.Frame, res.Tiles = d.frame, tg
		return res, nil
	}
	// frame_header_obu() (5.9.1).
	r := bits.New(o.Payload)
	if d.seenHeader {
		res.Frame, res.FrameCopy = d.frame, true
		if o.Type == obu.TypeFrame {
			return res, fmt.Errorf("%w: OBU_FRAME after a frame header", ErrSyntax)
		}
		return res, nil
	}
	h := &FrameHeader{}
	p := &fparser{r: r, s: d.seq, h: h, lim: d.Limits.norm(), refs: &d.refs,
		tid: int(o.TemporalID), sid: int(o.SpatialID),
		orderHints: &d.orderHints, curFrameID: &d.curFrameID}
	if err := p.uncompressedHeader(); err != nil {
		return res, err
	}
	// uncompressedHeader returns the reader's sticky error on every path.
	h.HeaderBits = r.Pos()
	if h.ShowExistingFrame {
		d.seenHeader = false
		d.frame = nil
	} else {
		d.seenHeader = true
		d.frame = h
		d.nextTile = 0
	}
	if o.Type == obu.TypeFrame {
		if h.ShowExistingFrame {
			return res, fmt.Errorf("%w: show_existing_frame in OBU_FRAME", ErrSyntax)
		}
	}
	if o.Type == obu.TypeFrame {
		// frame_obu() ends the header with byte_alignment() (5.10); a
		// frame_header_obu() is followed by trailing_bits() instead, which
		// the OBU framing already delimits.
		if !r.ByteAlign() {
			return res, r.Err()
		}
		h.HeaderBytes = int(r.Pos() / 8)
	} else {
		h.HeaderBytes = int((h.HeaderBits + 7) / 8)
	}
	d.updateRefs(h)
	res.Frame = h
	if o.Type == obu.TypeFrame {
		tg, err := d.parseTileGroup(o.Payload, h.HeaderBytes)
		if err != nil {
			return res, err
		}
		res.Tiles = tg
	}
	return res, nil
}

// parseTileGroup is tile_group_obu() (5.11.1), locating each tile.
func (d *Decoder) parseTileGroup(payload []byte, off int) (*TileGroup, error) {
	h := d.frame
	numTiles := h.Tile.Cols * h.Tile.Rows
	r := bits.New(payload[off:])
	tg := &TileGroup{}
	tgStart, tgEnd := 0, numTiles-1
	if numTiles > 1 {
		tg.StartAndEndPresent = r.Bool()
	}
	if tg.StartAndEndPresent {
		n := h.Tile.ColsLog2 + h.Tile.RowsLog2
		tgStart = r.Int(n)
		tgEnd = r.Int(n)
	}
	if !r.ByteAlign() {
		return nil, r.Err()
	}
	if tgStart > tgEnd || tgEnd >= numTiles {
		return nil, fmt.Errorf("%w: tile group %d..%d of %d tiles", ErrSyntax, tgStart, tgEnd, numTiles)
	}
	if tgStart != d.nextTile {
		return nil, fmt.Errorf("%w: tile group starts at tile %d, expected %d", ErrSyntax, tgStart, d.nextTile)
	}
	tg.Start, tg.End = tgStart, tgEnd
	pos := off + int(r.Pos()/8)
	end := len(payload)
	for t := tgStart; t <= tgEnd; t++ {
		size := end - pos
		if t != tgEnd {
			n := h.Tile.TileSizeBytes
			if pos+n > end {
				return nil, ErrTruncated
			}
			v := 0
			for i := 0; i < n; i++ {
				v |= int(payload[pos+i]) << (8 * uint(i))
			}
			size = v + 1
			pos += n
			if size > end-pos {
				return nil, fmt.Errorf("%w: tile %d size %d exceeds the %d bytes left", ErrTruncated, t, size, end-pos)
			}
		}
		tg.Tiles = append(tg.Tiles, TileData{TileNum: t, Offset: pos, Size: size})
		pos += size
	}
	d.nextTile = tgEnd + 1
	if tgEnd == numTiles-1 {
		tg.LastOfFrame = true
		d.seenHeader = false
	}
	return tg, nil
}

// updateRefs is the reference frame update process (7.20), restricted to the
// state frame headers depend on.
func (d *Decoder) updateRefs(h *FrameHeader) {
	if h.ShowExistingFrame {
		if h.FrameType == KeyFrame {
			// 7.21: reference frame loading, then refresh all slots.
			src := d.refs[h.FrameToShowMapIdx]
			src.valid = true
			for i := range d.refs {
				d.refs[i] = src
			}
			d.orderHints = src.savedOrderHints
		}
		return
	}
	var st refState
	st.written, st.valid = true, true
	st.frameID = h.CurrentFrameID
	st.upscaledW, st.frameW, st.frameH = h.UpscaledWidth, h.FrameWidth, h.FrameHeight
	st.renderW, st.renderH = h.RenderWidth, h.RenderHeight
	st.miCols, st.miRows = h.MiCols, h.MiRows
	st.frameType = h.FrameType
	st.subX, st.subY = d.seq.Color.SubsamplingX, d.seq.Color.SubsamplingY
	st.bitDepth = int(d.seq.Color.BitDepth)
	st.orderHint = h.OrderHint
	st.savedOrderHints = h.OrderHints
	st.gm = h.GM
	st.lfRefDeltas, st.lfModeDeltas = h.LF.RefDeltas, h.LF.ModeDeltas
	st.featureEnabled, st.featureData = h.Seg.FeatureEnabled, h.Seg.FeatureData
	st.film = h.FilmGrain
	st.showable = h.ShowableFrame
	for i := 0; i < NumRefFrames; i++ {
		if (h.RefreshFrameFlags>>uint(i))&1 != 0 {
			d.refs[i] = st
		}
	}
}
