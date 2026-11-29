package header

import (
	"errors"
	"testing"
)

// bw is a bit writer used to build test bitstreams. It is deliberately a
// separate restatement of the syntax, not shared with the parser.
type bw struct{ b []byte }

func (w *bw) bit(v uint) {
	w.b = append(w.b, byte(v&1))
}

func (w *bw) f(n int, v uint64) *bw {
	for i := n - 1; i >= 0; i-- {
		w.bit(uint(v >> uint(i)))
	}
	return w
}

func (w *bw) flag(v bool) *bw {
	if v {
		return w.f(1, 1)
	}
	return w.f(1, 0)
}

func (w *bw) su(n int, v int) *bw { return w.f(n, uint64(v)&(1<<uint(n)-1)) }

func (w *bw) ns(n, v uint32) *bw {
	width := 0
	for x := n; x != 0; x >>= 1 {
		width++
	}
	m := uint32(1)<<uint(width) - n
	if v < m {
		return w.f(width-1, uint64(v))
	}
	x := v + m
	w.f(width-1, uint64(x>>1))
	return w.f(1, uint64(x&1))
}

func (w *bw) uvlc(v uint32) *bw {
	x := uint64(v) + 1
	n := 0
	for y := x; y > 1; y >>= 1 {
		n++
	}
	for i := 0; i < n; i++ {
		w.bit(0)
	}
	return w.f(n+1, x)
}

// align pads with zero bits to a byte boundary.
func (w *bw) align() *bw {
	for len(w.b)%8 != 0 {
		w.bit(0)
	}
	return w
}

func (w *bw) len() int { return len(w.b) }

func (w *bw) bytes() []byte {
	out := make([]byte, (len(w.b)+7)/8)
	for i, v := range w.b {
		if v != 0 {
			out[i/8] |= 0x80 >> uint(i%8)
		}
	}
	return out
}

// encodeSeq writes s as a sequence header payload (without trailing bits).
func encodeSeq(s *SequenceHeader) []byte {
	w := &bw{}
	w.f(3, uint64(s.SeqProfile)).flag(s.StillPicture).flag(s.ReducedStillPictureHdr)
	if s.ReducedStillPictureHdr {
		w.f(5, uint64(s.OperatingPoints[0].SeqLevelIdx))
	} else {
		w.flag(s.TimingInfoPresent)
		if s.TimingInfoPresent {
			w.f(32, uint64(s.Timing.NumUnitsInDisplayTick)).f(32, uint64(s.Timing.TimeScale))
			w.flag(s.Timing.EqualPictureInterval)
			if s.Timing.EqualPictureInterval {
				w.uvlc(s.Timing.NumTicksPerPictureMinus1)
			}
			w.flag(s.DecoderModelInfoPresent)
			if s.DecoderModelInfoPresent {
				d := s.DecoderModel
				w.f(5, uint64(d.BufferDelayLengthMinus1)).f(32, uint64(d.NumUnitsInDecodingTick))
				w.f(5, uint64(d.BufferRemovalTimeLengthMinus1)).f(5, uint64(d.FramePresentationTimeLengthMinus1))
			}
		}
		w.flag(s.InitialDisplayDelayPresent)
		w.f(5, uint64(len(s.OperatingPoints)-1))
		for _, op := range s.OperatingPoints {
			w.f(12, uint64(op.Idc)).f(5, uint64(op.SeqLevelIdx))
			if op.SeqLevelIdx > 7 {
				w.f(1, uint64(op.SeqTier))
			}
			if s.DecoderModelInfoPresent {
				w.flag(op.DecoderModelPresent)
				if op.DecoderModelPresent {
					n := int(s.DecoderModel.BufferDelayLengthMinus1) + 1
					w.f(n, uint64(op.DecoderBufferDelay)).f(n, uint64(op.EncoderBufferDelay)).flag(op.LowDelayMode)
				}
			}
			if s.InitialDisplayDelayPresent {
				w.flag(op.InitialDisplayDelayPresent)
				if op.InitialDisplayDelayPresent {
					w.f(4, uint64(op.InitialDisplayDelayMinus1))
				}
			}
		}
	}
	w.f(4, uint64(s.FrameWidthBitsMinus1)).f(4, uint64(s.FrameHeightBitsMinus1))
	w.f(int(s.FrameWidthBitsMinus1)+1, uint64(s.MaxFrameWidthMinus1))
	w.f(int(s.FrameHeightBitsMinus1)+1, uint64(s.MaxFrameHeightMinus1))
	if !s.ReducedStillPictureHdr {
		w.flag(s.FrameIDNumbersPresent)
	}
	if s.FrameIDNumbersPresent {
		w.f(4, uint64(s.DeltaFrameIDLengthMinus2)).f(3, uint64(s.AdditionalFrameIDLengthMinus1))
	}
	w.flag(s.Use128x128Superblock).flag(s.EnableFilterIntra).flag(s.EnableIntraEdgeFilter)
	if !s.ReducedStillPictureHdr {
		w.flag(s.EnableInterintraCompound).flag(s.EnableMaskedCompound).flag(s.EnableWarpedMotion)
		w.flag(s.EnableDualFilter).flag(s.EnableOrderHint)
		if s.EnableOrderHint {
			w.flag(s.EnableJntComp).flag(s.EnableRefFrameMvs)
		}
		if s.SeqForceScreenContentTools == SelectScreenContentTools {
			w.f(1, 1)
		} else {
			w.f(1, 0).f(1, uint64(s.SeqForceScreenContentTools))
		}
		if s.SeqForceScreenContentTools > 0 {
			if s.SeqForceIntegerMV == SelectIntegerMV {
				w.f(1, 1)
			} else {
				w.f(1, 0).f(1, uint64(s.SeqForceIntegerMV))
			}
		}
		if s.EnableOrderHint {
			w.f(3, uint64(s.OrderHintBits-1))
		}
	}
	w.flag(s.EnableSuperres).flag(s.EnableCdef).flag(s.EnableRestoration)
	c := s.Color
	w.flag(c.HighBitdepth)
	if s.SeqProfile == 2 && c.HighBitdepth {
		w.flag(c.TwelveBit)
	}
	if s.SeqProfile != 1 {
		w.flag(c.MonoChrome)
	}
	w.flag(c.ColorDescriptionPresent)
	if c.ColorDescriptionPresent {
		w.f(8, uint64(c.ColorPrimaries)).f(8, uint64(c.TransferCharacteristics)).f(8, uint64(c.MatrixCoefficients))
	}
	switch {
	case c.MonoChrome:
		w.flag(c.ColorRange)
	case c.ColorDescriptionPresent && c.ColorPrimaries == 1 && c.TransferCharacteristics == 13 && c.MatrixCoefficients == 0:
		w.flag(c.SeparateUVDeltaQ)
	default:
		w.flag(c.ColorRange)
		if s.SeqProfile == 2 && c.BitDepth == 12 {
			w.f(1, uint64(c.SubsamplingX))
			if c.SubsamplingX != 0 {
				w.f(1, uint64(c.SubsamplingY))
			}
		}
		if c.SubsamplingX != 0 && c.SubsamplingY != 0 {
			w.f(2, uint64(c.ChromaSamplePosition))
		}
		w.flag(c.SeparateUVDeltaQ)
	}
	w.flag(s.FilmGrainParamsPresent)
	return w.bytes()
}

// baseSeq is the sequence header most tests start from.
func baseSeq() *SequenceHeader {
	return &SequenceHeader{
		OperatingPoints:       []OperatingPoint{{SeqLevelIdx: 5}},
		FrameWidthBitsMinus1:  9,
		FrameHeightBitsMinus1: 9,
		MaxFrameWidthMinus1:   639,
		MaxFrameHeightMinus1:  359,
		EnableOrderHint:       true,
		EnableJntComp:         true,
		EnableRefFrameMvs:     true,
		EnableWarpedMotion:    true,
		SeqForceIntegerMV:     SelectIntegerMV,
		OrderHintBits:         7,
		EnableCdef:            true,
		EnableRestoration:     true,
		Color: ColorConfig{
			BitDepth: 8, NumPlanes: 3, SubsamplingX: 1, SubsamplingY: 1,
			ColorPrimaries: cpUnspecified, TransferCharacteristics: tcUnspecified, MatrixCoefficients: mcUnspecified,
		},
	}
}

func mustSeq(t *testing.T, s *SequenceHeader) *SequenceHeader {
	t.Helper()
	got, err := ParseSequenceHeader(encodeSeq(s), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func isErr(t *testing.T, name string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: err = %v, want %v", name, err, want)
	}
}
