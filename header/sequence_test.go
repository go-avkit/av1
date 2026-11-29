package header

import (
	"errors"
	"reflect"
	"testing"
)

func seqVariants() map[string]*SequenceHeader {
	v := map[string]*SequenceHeader{}
	v["base"] = baseSeq()

	full := baseSeq()
	full.TimingInfoPresent = true
	full.Timing = TimingInfo{NumUnitsInDisplayTick: 1001, TimeScale: 60000, EqualPictureInterval: true, NumTicksPerPictureMinus1: 5}
	full.DecoderModelInfoPresent = true
	full.DecoderModel = DecoderModelInfo{BufferDelayLengthMinus1: 9, NumUnitsInDecodingTick: 7, BufferRemovalTimeLengthMinus1: 7, FramePresentationTimeLengthMinus1: 6}
	full.InitialDisplayDelayPresent = true
	full.OperatingPoints = []OperatingPoint{
		{Idc: 0x103, SeqLevelIdx: 9, SeqTier: 1, DecoderModelPresent: true, DecoderBufferDelay: 100, EncoderBufferDelay: 200, LowDelayMode: true, InitialDisplayDelayPresent: true, InitialDisplayDelayMinus1: 9},
		{Idc: 0x101, SeqLevelIdx: 4},
	}
	full.FrameIDNumbersPresent = true
	full.DeltaFrameIDLengthMinus2 = 4
	full.AdditionalFrameIDLengthMinus1 = 2
	full.Use128x128Superblock = true
	full.EnableFilterIntra, full.EnableIntraEdgeFilter = true, true
	full.EnableInterintraCompound, full.EnableMaskedCompound, full.EnableDualFilter = true, true, true
	full.SeqForceScreenContentTools = SelectScreenContentTools
	full.SeqForceIntegerMV = 1
	full.EnableSuperres = true
	full.FilmGrainParamsPresent = true
	full.Color.ColorDescriptionPresent = true
	full.Color.ColorPrimaries, full.Color.TransferCharacteristics, full.Color.MatrixCoefficients = 9, 16, 9
	full.Color.ColorRange = true
	full.Color.ChromaSamplePosition = 2
	full.Color.SeparateUVDeltaQ = true
	v["full"] = full

	noOrder := baseSeq()
	noOrder.EnableOrderHint, noOrder.EnableJntComp, noOrder.EnableRefFrameMvs, noOrder.OrderHintBits = false, false, false, 0
	noOrder.SeqForceScreenContentTools = 1
	noOrder.SeqForceIntegerMV = 0
	v["no order hint, forced sct"] = noOrder

	still := &SequenceHeader{
		StillPicture: true, ReducedStillPictureHdr: true,
		OperatingPoints:      []OperatingPoint{{SeqLevelIdx: 3}},
		FrameWidthBitsMinus1: 7, FrameHeightBitsMinus1: 7, MaxFrameWidthMinus1: 255, MaxFrameHeightMinus1: 99,
		SeqForceScreenContentTools: SelectScreenContentTools, SeqForceIntegerMV: SelectIntegerMV,
		Color: baseSeq().Color,
	}
	v["reduced still"] = still

	p1 := baseSeq()
	p1.SeqProfile = 1
	p1.Color.HighBitdepth, p1.Color.BitDepth = true, 10
	p1.Color.SubsamplingX, p1.Color.SubsamplingY = 0, 0
	v["profile 1 444 10-bit"] = p1

	p2 := baseSeq()
	p2.SeqProfile = 2
	p2.Color.HighBitdepth, p2.Color.TwelveBit, p2.Color.BitDepth = true, true, 12
	p2.Color.SubsamplingX, p2.Color.SubsamplingY = 1, 0
	v["profile 2 12-bit 422"] = p2

	p2b := baseSeq()
	p2b.SeqProfile = 2
	p2b.Color.HighBitdepth, p2b.Color.TwelveBit, p2b.Color.BitDepth = true, true, 12
	p2b.Color.SubsamplingX, p2b.Color.SubsamplingY = 0, 0
	v["profile 2 12-bit 444"] = p2b

	p2c := baseSeq()
	p2c.SeqProfile = 2
	p2c.Color.HighBitdepth, p2c.Color.TwelveBit, p2c.Color.BitDepth = true, true, 12
	p2c.Color.ChromaSamplePosition = 1
	v["profile 2 12-bit 420"] = p2c

	p2d := baseSeq()
	p2d.SeqProfile = 2
	p2d.Color.HighBitdepth, p2d.Color.BitDepth = true, 10
	p2d.Color.SubsamplingX, p2d.Color.SubsamplingY = 1, 0
	v["profile 2 10-bit 422"] = p2d

	p2e := baseSeq()
	p2e.SeqProfile = 2
	p2e.Color.SubsamplingX, p2e.Color.SubsamplingY = 1, 0
	v["profile 2 8-bit 422"] = p2e

	mono := baseSeq()
	mono.Color.MonoChrome, mono.Color.NumPlanes = true, 1
	mono.Color.ColorRange = true
	v["mono"] = mono

	srgb := baseSeq()
	srgb.SeqProfile = 1
	srgb.Color.ColorDescriptionPresent = true
	srgb.Color.ColorPrimaries, srgb.Color.TransferCharacteristics, srgb.Color.MatrixCoefficients = 1, 13, 0
	srgb.Color.ColorRange = true
	srgb.Color.SubsamplingX, srgb.Color.SubsamplingY = 0, 0
	srgb.Color.SeparateUVDeltaQ = true
	v["sRGB"] = srgb
	return v
}

func TestSequenceHeaderRoundTrip(t *testing.T) {
	for name, want := range seqVariants() {
		data := encodeSeq(want)
		got, err := ParseSequenceHeader(data, Limits{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		bitsUsed := got.HeaderBits
		got.HeaderBits = 0
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
		if bitsUsed == 0 || int(bitsUsed) > len(data)*8 || int(bitsUsed) <= (len(data)-1)*8 {
			t.Errorf("%s: HeaderBits %d for %d bytes", name, bitsUsed, len(data))
		}
		// every strict prefix that cuts a real bit must be refused
		for n := 0; n*8 < int(bitsUsed); n++ {
			if _, err := ParseSequenceHeader(data[:n], Limits{}); !errors.Is(err, ErrTruncated) {
				t.Errorf("%s: prefix %d: %v", name, n, err)
			}
		}
	}
}

func TestSequenceHeaderAccessors(t *testing.T) {
	s := baseSeq()
	if s.MaxFrameWidth() != 640 || s.MaxFrameHeight() != 360 {
		t.Fatal("max frame size")
	}
	s.DeltaFrameIDLengthMinus2, s.AdditionalFrameIDLengthMinus1 = 4, 2
	if s.IDLen() != 9 {
		t.Fatalf("IDLen %d", s.IDLen())
	}
}

func TestSequenceHeaderRefusals(t *testing.T) {
	// Unsupported profile.
	s := baseSeq()
	s.SeqProfile = 3
	_, err := ParseSequenceHeader(encodeSeq(s), Limits{})
	isErr(t, "profile 3", err, ErrUnsupported)
	if _, err := ParseSequenceHeader(nil, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("empty: %v", err)
	}
	if _, err := ParseSequenceHeader([]byte{0}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("one byte: %v", err)
	}
	// 3+1+1 bits then truncation inside the operating point count.
	w := (&bw{}).f(3, 0).f(1, 0).f(1, 0).f(1, 0).f(1, 0)
	if _, err := ParseSequenceHeader(w.bytes()[:1], Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("cnt: %v", err)
	}
}

func TestSequenceHeaderSizeBomb(t *testing.T) {
	// 65536 x 65536: 16 bits each, the largest the syntax allows.
	s := baseSeq()
	s.FrameWidthBitsMinus1, s.FrameHeightBitsMinus1 = 15, 15
	s.MaxFrameWidthMinus1, s.MaxFrameHeightMinus1 = 65535, 65535
	_, err := ParseSequenceHeader(encodeSeq(s), Limits{})
	var le *LimitError
	if !errors.As(err, &le) || !errors.Is(err, ErrLimit) || le.What != "frame width" || le.Value != 65536 {
		t.Fatalf("65536x65536: %v", err)
	}
	// width fine, height too large
	s.MaxFrameWidthMinus1 = 1919
	_, err = ParseSequenceHeader(encodeSeq(s), Limits{})
	if !errors.As(err, &le) || le.What != "frame height" {
		t.Fatalf("tall: %v", err)
	}
	// both within H and V maxima but the area is above MaxPicSize
	s.MaxFrameWidthMinus1, s.MaxFrameHeightMinus1 = 16383, 8703
	_, err = ParseSequenceHeader(encodeSeq(s), Limits{})
	if !errors.As(err, &le) || le.What != "picture size" || le.Value != 16384*8704 {
		t.Fatalf("area: %v", err)
	}
	// the same size passes with raised limits, and a value at the limit passes
	if _, err = ParseSequenceHeader(encodeSeq(s), Limits{MaxPicSize: 16384 * 8704}); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	if _, err = ParseSequenceHeader(encodeSeq(s), Limits{MaxPicSize: 16384*8704 - 1}); err == nil {
		t.Fatal("one over the area limit accepted")
	}
	if _, err = ParseSequenceHeader(encodeSeq(s), Limits{MaxHSize: 16383}); err == nil {
		t.Fatal("one over the width limit accepted")
	}
	if _, err = ParseSequenceHeader(encodeSeq(s), Limits{MaxVSize: 8703}); err == nil {
		t.Fatal("one over the height limit accepted")
	}
	if _, err = ParseSequenceHeader(encodeSeq(s), Limits{MaxHSize: 16384, MaxVSize: 8704, MaxPicSize: 1 << 40}); err != nil {
		t.Fatalf("custom: %v", err)
	}
}

func TestLimitErrorMessage(t *testing.T) {
	e := &LimitError{"x", 9, 4}
	if e.Error() != "av1: x 9 exceeds limit 4" || !errors.Is(e, ErrLimit) || errors.Is(e, ErrSyntax) {
		t.Fatal(e.Error())
	}
}

func TestLimitsNorm(t *testing.T) {
	if got := (Limits{}).norm(); got != DefaultLimits {
		t.Fatalf("%+v", got)
	}
	l := Limits{MaxPicSize: 1, MaxHSize: 2, MaxVSize: 3, MaxTiles: 4, MaxTileCols: 5}
	if l.norm() != l {
		t.Fatal("explicit limits changed")
	}
}
