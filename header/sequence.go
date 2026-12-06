// Package header parses the AV1 sequence header (spec 5.5) and the frame
// header (spec 5.9), tracking the reference state the frame header depends on.
package header

import (
	"errors"
	"fmt"

	"github.com/go-avkit/av1/internal/bits"
	"github.com/go-avkit/av1/obu"
)

// Errors. Match with errors.Is.
var (
	ErrTruncated   = obu.ErrTruncated
	ErrSyntax      = obu.ErrSyntax
	ErrLimit       = obu.ErrLimit
	ErrUnsupported = errors.New("av1: unsupported feature")
	// ErrNoSequenceHeader: a frame header arrived before any sequence header.
	ErrNoSequenceHeader = errors.New("av1: no sequence header seen")
	// ErrMissingReference: a header refers to a reference slot never written.
	ErrMissingReference = errors.New("av1: reference slot was never written")
)

// LimitError is the typed refusal for values above a bound.
type LimitError struct {
	What  string
	Value uint64
	Max   uint64
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("av1: %s %d exceeds limit %d", e.What, e.Value, e.Max)
}

// Is makes errors.Is(err, ErrLimit) true.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// Limits bounds the picture and tile sizes accepted. The zero value means
// DefaultLimits, which are the level 6.3 maxima of spec Annex A.
type Limits struct {
	MaxPicSize  uint64 // UpscaledWidth * FrameHeight
	MaxHSize    uint64 // UpscaledWidth
	MaxVSize    uint64 // FrameHeight
	MaxTiles    int    // TileCols * TileRows
	MaxTileCols int
}

// DefaultLimits is level 6.3.
var DefaultLimits = Limits{MaxPicSize: 35651584, MaxHSize: 16384, MaxVSize: 8704, MaxTiles: 128, MaxTileCols: 16}

// RelaxedLimits lifts the level 6.3 caps up to the limits of the format itself:
// frame_width_minus_1 and frame_height_minus_1 have 16 bits (spec 5.5.1), and a
// frame has at most MAX_TILE_COLS x MAX_TILE_ROWS tiles (spec 3). It is meant
// for conformance streams, which deliberately exceed the levels. The picture
// area stays bounded, at 2^27 samples (about 11585 x 11585), because the
// decoder allocates a frame, its reference slots and the post-filter planes in
// proportion to it.
var RelaxedLimits = Limits{MaxPicSize: 1 << 27, MaxHSize: 1 << 16, MaxVSize: 1 << 16, MaxTiles: MaxTileColsSpec * MaxTileRows, MaxTileCols: MaxTileColsSpec}

func (l Limits) norm() Limits {
	d := DefaultLimits
	if l.MaxPicSize == 0 {
		l.MaxPicSize = d.MaxPicSize
	}
	if l.MaxHSize == 0 {
		l.MaxHSize = d.MaxHSize
	}
	if l.MaxVSize == 0 {
		l.MaxVSize = d.MaxVSize
	}
	if l.MaxTiles == 0 {
		l.MaxTiles = d.MaxTiles
	}
	if l.MaxTileCols == 0 {
		l.MaxTileCols = d.MaxTileCols
	}
	return l
}

func (l Limits) checkSize(w, h uint64) error {
	if w > l.MaxHSize {
		return &LimitError{"frame width", w, l.MaxHSize}
	}
	if h > l.MaxVSize {
		return &LimitError{"frame height", h, l.MaxVSize}
	}
	if w*h > l.MaxPicSize {
		return &LimitError{"picture size", w * h, l.MaxPicSize}
	}
	return nil
}

// Colour constants used by color_config.
const (
	cpBT709       = 1
	cpUnspecified = 2
	tcUnspecified = 2
	tcSRGB        = 13
	mcIdentity    = 0
	mcUnspecified = 2
)

// Special values of the sequence header.
const (
	SelectScreenContentTools = 2
	SelectIntegerMV          = 2
)

// MaxOperatingPoints is the largest operating_points_cnt_minus_1 + 1.
const MaxOperatingPoints = 32

// OperatingPoint is one entry of the operating point table.
type OperatingPoint struct {
	Idc                        uint16
	SeqLevelIdx                uint8
	SeqTier                    uint8
	DecoderModelPresent        bool
	DecoderBufferDelay         uint32
	EncoderBufferDelay         uint32
	LowDelayMode               bool
	InitialDisplayDelayPresent bool
	InitialDisplayDelayMinus1  uint8
}

// TimingInfo is timing_info() (5.5.3).
type TimingInfo struct {
	NumUnitsInDisplayTick    uint32
	TimeScale                uint32
	EqualPictureInterval     bool
	NumTicksPerPictureMinus1 uint32
}

// DecoderModelInfo is decoder_model_info() (5.5.4).
type DecoderModelInfo struct {
	BufferDelayLengthMinus1           uint8
	NumUnitsInDecodingTick            uint32
	BufferRemovalTimeLengthMinus1     uint8
	FramePresentationTimeLengthMinus1 uint8
}

// ColorConfig is color_config() (5.5.2).
type ColorConfig struct {
	HighBitdepth            bool
	TwelveBit               bool
	BitDepth                int
	MonoChrome              bool
	NumPlanes               int
	ColorDescriptionPresent bool
	ColorPrimaries          uint8
	TransferCharacteristics uint8
	MatrixCoefficients      uint8
	ColorRange              bool
	SubsamplingX            uint8
	SubsamplingY            uint8
	ChromaSamplePosition    uint8
	SeparateUVDeltaQ        bool
}

// SequenceHeader is sequence_header_obu() (5.5).
type SequenceHeader struct {
	SeqProfile                 uint8
	StillPicture               bool
	ReducedStillPictureHdr     bool
	TimingInfoPresent          bool
	Timing                     TimingInfo
	DecoderModelInfoPresent    bool
	DecoderModel               DecoderModelInfo
	InitialDisplayDelayPresent bool
	OperatingPoints            []OperatingPoint

	FrameWidthBitsMinus1  uint8
	FrameHeightBitsMinus1 uint8
	MaxFrameWidthMinus1   uint32
	MaxFrameHeightMinus1  uint32

	FrameIDNumbersPresent         bool
	DeltaFrameIDLengthMinus2      uint8
	AdditionalFrameIDLengthMinus1 uint8

	Use128x128Superblock       bool
	EnableFilterIntra          bool
	EnableIntraEdgeFilter      bool
	EnableInterintraCompound   bool
	EnableMaskedCompound       bool
	EnableWarpedMotion         bool
	EnableDualFilter           bool
	EnableOrderHint            bool
	EnableJntComp              bool
	EnableRefFrameMvs          bool
	SeqForceScreenContentTools uint8
	SeqForceIntegerMV          uint8
	OrderHintBits              int
	EnableSuperres             bool
	EnableCdef                 bool
	EnableRestoration          bool
	Color                      ColorConfig
	FilmGrainParamsPresent     bool

	// HeaderBits is the number of bits consumed by the syntax of
	// sequence_header_obu(), before any trailing bits.
	HeaderBits uint64
}

// MaxFrameWidth returns max_frame_width_minus_1 + 1.
func (s *SequenceHeader) MaxFrameWidth() uint32 { return s.MaxFrameWidthMinus1 + 1 }

// MaxFrameHeight returns max_frame_height_minus_1 + 1.
func (s *SequenceHeader) MaxFrameHeight() uint32 { return s.MaxFrameHeightMinus1 + 1 }

// IDLen returns idLen of the uncompressed header (valid when
// FrameIDNumbersPresent).
func (s *SequenceHeader) IDLen() int {
	return int(s.AdditionalFrameIDLengthMinus1) + int(s.DeltaFrameIDLengthMinus2) + 3
}

// ParseSequenceHeader decodes a sequence header OBU payload.
func ParseSequenceHeader(payload []byte, lim Limits) (*SequenceHeader, error) {
	lim = lim.norm()
	r := bits.New(payload)
	s := &SequenceHeader{}
	s.SeqProfile = uint8(r.F(3))
	s.StillPicture = r.Bool()
	s.ReducedStillPictureHdr = r.Bool()
	if s.SeqProfile > 2 {
		return nil, fmt.Errorf("%w: seq_profile %d", ErrUnsupported, s.SeqProfile)
	}
	if s.ReducedStillPictureHdr {
		op := OperatingPoint{SeqLevelIdx: uint8(r.F(5))}
		s.OperatingPoints = []OperatingPoint{op}
	} else {
		s.TimingInfoPresent = r.Bool()
		if s.TimingInfoPresent {
			s.Timing.NumUnitsInDisplayTick = r.F(32)
			s.Timing.TimeScale = r.F(32)
			s.Timing.EqualPictureInterval = r.Bool()
			if s.Timing.EqualPictureInterval {
				s.Timing.NumTicksPerPictureMinus1 = r.Uvlc()
			}
			s.DecoderModelInfoPresent = r.Bool()
			if s.DecoderModelInfoPresent {
				s.DecoderModel.BufferDelayLengthMinus1 = uint8(r.F(5))
				s.DecoderModel.NumUnitsInDecodingTick = r.F(32)
				s.DecoderModel.BufferRemovalTimeLengthMinus1 = uint8(r.F(5))
				s.DecoderModel.FramePresentationTimeLengthMinus1 = uint8(r.F(5))
			}
		}
		s.InitialDisplayDelayPresent = r.Bool()
		cnt := r.Int(5) + 1
		s.OperatingPoints = make([]OperatingPoint, cnt)
		for i := range s.OperatingPoints {
			op := &s.OperatingPoints[i]
			op.Idc = uint16(r.F(12))
			op.SeqLevelIdx = uint8(r.F(5))
			if op.SeqLevelIdx > 7 {
				op.SeqTier = uint8(r.F(1))
			}
			if s.DecoderModelInfoPresent {
				op.DecoderModelPresent = r.Bool()
				if op.DecoderModelPresent {
					n := int(s.DecoderModel.BufferDelayLengthMinus1) + 1
					op.DecoderBufferDelay = r.F(n)
					op.EncoderBufferDelay = r.F(n)
					op.LowDelayMode = r.Bool()
				}
			}
			if s.InitialDisplayDelayPresent {
				op.InitialDisplayDelayPresent = r.Bool()
				if op.InitialDisplayDelayPresent {
					op.InitialDisplayDelayMinus1 = uint8(r.F(4))
				}
			}
		}
	}
	s.FrameWidthBitsMinus1 = uint8(r.F(4))
	s.FrameHeightBitsMinus1 = uint8(r.F(4))
	s.MaxFrameWidthMinus1 = r.F(int(s.FrameWidthBitsMinus1) + 1)
	s.MaxFrameHeightMinus1 = r.F(int(s.FrameHeightBitsMinus1) + 1)
	if !s.ReducedStillPictureHdr {
		s.FrameIDNumbersPresent = r.Bool()
	}
	if s.FrameIDNumbersPresent {
		s.DeltaFrameIDLengthMinus2 = uint8(r.F(4))
		s.AdditionalFrameIDLengthMinus1 = uint8(r.F(3))
	}
	s.Use128x128Superblock = r.Bool()
	s.EnableFilterIntra = r.Bool()
	s.EnableIntraEdgeFilter = r.Bool()
	if s.ReducedStillPictureHdr {
		s.SeqForceScreenContentTools = SelectScreenContentTools
		s.SeqForceIntegerMV = SelectIntegerMV
	} else {
		s.EnableInterintraCompound = r.Bool()
		s.EnableMaskedCompound = r.Bool()
		s.EnableWarpedMotion = r.Bool()
		s.EnableDualFilter = r.Bool()
		s.EnableOrderHint = r.Bool()
		if s.EnableOrderHint {
			s.EnableJntComp = r.Bool()
			s.EnableRefFrameMvs = r.Bool()
		}
		if r.Bool() { // seq_choose_screen_content_tools
			s.SeqForceScreenContentTools = SelectScreenContentTools
		} else {
			s.SeqForceScreenContentTools = uint8(r.F(1))
		}
		if s.SeqForceScreenContentTools > 0 {
			if r.Bool() { // seq_choose_integer_mv
				s.SeqForceIntegerMV = SelectIntegerMV
			} else {
				s.SeqForceIntegerMV = uint8(r.F(1))
			}
		} else {
			s.SeqForceIntegerMV = SelectIntegerMV
		}
		if s.EnableOrderHint {
			s.OrderHintBits = r.Int(3) + 1
		}
	}
	s.EnableSuperres = r.Bool()
	s.EnableCdef = r.Bool()
	s.EnableRestoration = r.Bool()
	s.parseColorConfig(r)
	s.FilmGrainParamsPresent = r.Bool()
	if r.Err() != nil {
		return nil, r.Err()
	}
	s.HeaderBits = r.Pos()
	if err := lim.checkSize(uint64(s.MaxFrameWidth()), uint64(s.MaxFrameHeight())); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SequenceHeader) parseColorConfig(r *bits.Reader) {
	c := &s.Color
	c.HighBitdepth = r.Bool()
	switch {
	case s.SeqProfile == 2 && c.HighBitdepth:
		c.TwelveBit = r.Bool()
		c.BitDepth = 10
		if c.TwelveBit {
			c.BitDepth = 12
		}
	case c.HighBitdepth:
		c.BitDepth = 10
	default:
		c.BitDepth = 8
	}
	if s.SeqProfile != 1 {
		c.MonoChrome = r.Bool()
	}
	c.NumPlanes = 3
	if c.MonoChrome {
		c.NumPlanes = 1
	}
	c.ColorDescriptionPresent = r.Bool()
	if c.ColorDescriptionPresent {
		c.ColorPrimaries = uint8(r.F(8))
		c.TransferCharacteristics = uint8(r.F(8))
		c.MatrixCoefficients = uint8(r.F(8))
	} else {
		c.ColorPrimaries = cpUnspecified
		c.TransferCharacteristics = tcUnspecified
		c.MatrixCoefficients = mcUnspecified
	}
	switch {
	case c.MonoChrome:
		c.ColorRange = r.Bool()
		c.SubsamplingX, c.SubsamplingY = 1, 1
		return
	case c.ColorPrimaries == cpBT709 && c.TransferCharacteristics == tcSRGB && c.MatrixCoefficients == mcIdentity:
		c.ColorRange = true
	default:
		c.ColorRange = r.Bool()
		switch s.SeqProfile {
		case 0:
			c.SubsamplingX, c.SubsamplingY = 1, 1
		case 1:
		default:
			if c.BitDepth == 12 {
				c.SubsamplingX = uint8(r.F(1))
				if c.SubsamplingX != 0 {
					c.SubsamplingY = uint8(r.F(1))
				}
			} else {
				c.SubsamplingX = 1
			}
		}
		if c.SubsamplingX != 0 && c.SubsamplingY != 0 {
			c.ChromaSamplePosition = uint8(r.F(2))
		}
	}
	c.SeparateUVDeltaQ = r.Bool()
}
