package header

import (
	"testing"

	mav1 "github.com/Eyevinn/mp4ff/av1"
)

// FuzzHeaderVsMp4ff is a differential fuzz with no golden: whenever this
// parser and mp4ff's accept the same sequence header payload they must agree
// on every field both extract. Disagreement on acceptance is not compared:
// the two make different strictness choices.
func FuzzHeaderVsMp4ff(f *testing.F) {
	for _, s := range sortedVariants() {
		f.Add(encodeSeq(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		mine, err := ParseSequenceHeader(data, Limits{})
		if err != nil {
			return
		}
		other, err := mav1.ParseSequenceHeader(data)
		if err != nil {
			return
		}
		c := mine.Color
		type pair struct {
			name string
			a, b uint64
		}
		b2u := func(b bool) uint64 {
			if b {
				return 1
			}
			return 0
		}
		op0 := mine.OperatingPoints[0]
		for _, p := range []pair{
			{"SeqProfile", uint64(mine.SeqProfile), uint64(other.SeqProfile)},
			{"StillPicture", b2u(mine.StillPicture), b2u(other.StillPicture)},
			{"ReducedStillPictureHeader", b2u(mine.ReducedStillPictureHdr), b2u(other.ReducedStillPictureHeader)},
			{"SeqLevelIdx0", uint64(op0.SeqLevelIdx), uint64(other.SeqLevelIdx0)},
			{"SeqTier0", uint64(op0.SeqTier), uint64(other.SeqTier0)},
			{"MaxFrameWidthMinus1", uint64(mine.MaxFrameWidthMinus1), uint64(other.MaxFrameWidthMinus1)},
			{"MaxFrameHeightMinus1", uint64(mine.MaxFrameHeightMinus1), uint64(other.MaxFrameHeightMinus1)},
			{"BitDepth", uint64(c.BitDepth), uint64(other.BitDepth)},
			{"MonoChrome", b2u(c.MonoChrome), b2u(other.MonoChrome)},
			{"ColorPrimaries", uint64(c.ColorPrimaries), uint64(other.ColorPrimaries)},
			{"TransferCharacteristics", uint64(c.TransferCharacteristics), uint64(other.TransferCharacteristics)},
			{"MatrixCoefficients", uint64(c.MatrixCoefficients), uint64(other.MatrixCoefficients)},
			{"ColorRange", b2u(c.ColorRange), b2u(other.ColorRange)},
			{"SubsamplingX", uint64(c.SubsamplingX), uint64(other.SubsamplingX)},
			{"SubsamplingY", uint64(c.SubsamplingY), uint64(other.SubsamplingY)},
			{"ChromaSamplePosition", uint64(c.ChromaSamplePosition), uint64(other.ChromaSamplePosition)},
			{"TimingInfoPresent", b2u(mine.TimingInfoPresent), b2u(other.TimingInfoPresent)},
			{"FrameIDNumbersPresent", b2u(mine.FrameIDNumbersPresent), b2u(other.FrameIDNumbersPresent)},
			{"FrameWidthBitsMinus1", uint64(mine.FrameWidthBitsMinus1), uint64(other.FrameWidthBitsMinus1)},
			{"FrameHeightBitsMinus1", uint64(mine.FrameHeightBitsMinus1), uint64(other.FrameHeightBitsMinus1)},
			{"Use128x128Superblock", b2u(mine.Use128x128Superblock), b2u(other.Use128x128Superblock)},
			{"EnableSuperres", b2u(mine.EnableSuperres), b2u(other.EnableSuperres)},
			{"EnableOrderHint", b2u(mine.EnableOrderHint), b2u(other.EnableOrderHint)},
			{"OrderHintBits", uint64(mine.OrderHintBits), uint64(other.OrderHintBits)},
			{"EnableRefFrameMvs", b2u(mine.EnableRefFrameMvs), b2u(other.EnableRefFrameMvs)},
			{"SeqForceScreenContentTools", uint64(mine.SeqForceScreenContentTools), uint64(other.SeqForceScreenContentTools)},
			{"SeqForceIntegerMV", uint64(mine.SeqForceIntegerMV), uint64(other.SeqForceIntegerMV)},
			{"EnableCdef", b2u(mine.EnableCdef), b2u(other.EnableCdef)},
			{"EnableRestoration", b2u(mine.EnableRestoration), b2u(other.EnableRestoration)},
			{"FilmGrainParamsPresent", b2u(mine.FilmGrainParamsPresent), b2u(other.FilmGrainParamsPresent)},
			{"SeparateUVDeltaQ", b2u(c.SeparateUVDeltaQ), b2u(other.SeparateUVDeltaQ)},
			{"DecoderModelInfoPresent", b2u(mine.DecoderModelInfoPresent), b2u(other.DecoderModelInfoPresent)},
			{"OperatingPoints", uint64(len(mine.OperatingPoints)), uint64(len(other.OperatingPointIdc))},
		} {
			if p.a != p.b {
				t.Fatalf("%s: mine %d, mp4ff %d", p.name, p.a, p.b)
			}
		}
		for i, op := range mine.OperatingPoints {
			if op.Idc != other.OperatingPointIdc[i] {
				t.Fatalf("operating point %d idc: mine %d, mp4ff %d", i, op.Idc, other.OperatingPointIdc[i])
			}
		}
	})
}
