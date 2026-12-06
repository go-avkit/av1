package block

import (
	"testing"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
)

// synthInter turns the key frame of synth into an inter frame whose seven
// references are filled from data, so that random tile data exercises the
// reference frames, compound prediction, motion modes, the motion vector
// stack with temporal candidates and the segmentation map.
func synthInter(v byte, miCols, miRows int, data []byte) (*header.SequenceHeader, *header.FrameHeader, [header.NumRefFrames]*FrameState) {
	seq, fh := synth(v, miCols, miRows)
	seq.EnableOrderHint = true
	seq.OrderHintBits = 7
	seq.EnableInterintraCompound = v&1 != 0
	seq.EnableMaskedCompound = v&2 != 0
	seq.EnableJntComp = v&4 != 0
	seq.EnableDualFilter = v&8 != 0
	seq.EnableWarpedMotion = true
	fh.FrameIsIntra = false
	fh.FrameType = header.InterFrame
	fh.OrderHint = 40
	fh.ReferenceSelect = v&16 != 0
	fh.SkipModePresent = v&32 != 0
	fh.SkipModeFrame = [2]int{header.LastFrame, header.AltrefFrame}
	fh.IsMotionModeSwitchable = v&64 != 0
	fh.AllowWarpedMotion = v&128 != 0
	fh.UseRefFrameMvs = v&3 != 0
	fh.AllowHighPrecisionMV = v&2 != 0
	fh.InterpolationFilter = int(v) % 5
	fh.PrimaryRefFrame = header.PrimaryRefNone
	for i := range fh.RefFrameIdx {
		fh.RefFrameIdx[i] = i
		fh.OrderHints[header.LastFrame+i] = uint32(30 + 4*i - 2*(i/4)*4)
	}
	next := func() int {
		if len(data) == 0 {
			return 0
		}
		b := data[0]
		data = append(data[1:], b)
		return int(b)
	}
	var slots [header.NumRefFrames]*FrameState
	n := miCols * miRows
	for i := range slots {
		st := &FrameState{
			MiRows: miRows, MiCols: miCols, UpscaledWidth: miCols * 4, FrameHeight: miRows * 4, BitDepth: seq.Color.BitDepth,
			FrameType: header.InterFrame, OrderHint: fh.OrderHints[header.LastFrame+min(i, 6)],
			MfRefFrames: make([]int8, n), MfMvs: make([]Mv, n), SegmentIDs: make([]uint8, n),
		}
		for r := range st.SavedOrderHints {
			st.SavedOrderHints[r] = uint32(20 + r)
		}
		for j := 0; j < n; j++ {
			st.MfRefFrames[j] = int8(next()%8 - 1)
			st.MfMvs[j] = Mv{int32(next()*8 - 1000), int32(next()*8 - 1000)}
			st.SegmentIDs[j] = uint8(next() & 7)
		}
		for p := range st.Pix {
			st.Stride[p] = miCols * 4
			st.Pix[p] = make([]uint16, miCols*4*miRows*4)
			for j := range st.Pix[p] {
				st.Pix[p][j] = uint16(next())
			}
		}
		slots[i] = st
	}
	return seq, fh, slots
}

func FuzzDecodeInter(f *testing.F) {
	for v := 0; v < 256; v += 37 {
		seed := make([]byte, 600)
		for i := range seed {
			seed[i] = byte(i*31 + v)
		}
		f.Add(byte(v), seed)
	}
	f.Add(byte(0), []byte{})
	f.Add(byte(255), []byte{0xff, 0xff})
	f.Fuzz(func(t *testing.T, v byte, data []byte) {
		for _, dim := range [][2]int{{16, 16}, {37, 21}, {2, 2}, {33, 70}} {
			seq, fh, slots := synthInter(v, dim[0], dim[1], data)
			fr, err := NewFrame(seq, fh, slots)
			if err != nil {
				t.Fatal(err)
			}
			var cdf entropy.CDFs
			cdf.InitDefaults(fh.Quant.BaseQIdx)
			cdf.ResetTile()
			// Any input must end in a result or an error, never a panic.
			_, _ = DecodeTileFrame(fr, 0, data, &cdf)
			fr.State()
		}
	})
}

// TestDecodeInterRandom runs the inter parser on a deterministic spread of
// inputs, so that it is exercised by `go test` without the clean-room goldens,
// and checks that the frame state it leaves is well formed.
func TestDecodeInterRandom(t *testing.T) {
	var seed uint32 = 7
	next := func() byte {
		seed = seed*1664525 + 1013904223
		return byte(seed >> 24)
	}
	moved := 0
	for it := 0; it < 300; it++ {
		data := make([]byte, 400)
		for i := range data {
			data[i] = next()
		}
		v := byte(it * 7)
		seq, fh, slots := synthInter(v, 24, 18, data)
		fr, err := NewFrame(seq, fh, slots)
		if err != nil {
			t.Fatal(err)
		}
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		cdf.ResetTile()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("iteration %d (variant %d): panic %v", it, v, r)
				}
			}()
			// Random data may run past the end of the tile: an error, not a failure.
			_, _ = DecodeTileFrame(fr, 0, data, &cdf)
		}()
		st := fr.State()
		for i, r := range st.MfRefFrames {
			if r < refNone || r > header.AltrefFrame {
				t.Fatalf("MfRefFrames[%d] = %d", i, r)
			}
			if r > header.IntraFrame {
				moved++
			}
		}
	}
	if moved == 0 {
		t.Error("no inter block was stored: the test checked nothing")
	}
}
