package block

import (
	"testing"

	"github.com/go-avkit/av1/header"
)

func testSeq() *header.SequenceHeader {
	return &header.SequenceHeader{EnableOrderHint: true, OrderHintBits: 7}
}

func TestRelDist(t *testing.T) {
	s := testSeq()
	if got := relDist(s, 1, 127); got != 2 {
		t.Errorf("relDist(1,127) = %d, want 2", got)
	}
	if got := relDist(s, 127, 1); got != -2 {
		t.Errorf("relDist(127,1) = %d, want -2", got)
	}
	if got := relDist(&header.SequenceHeader{OrderHintBits: 7}, 5, 1); got != 0 {
		t.Errorf("order hint disabled: relDist = %d, want 0", got)
	}
}

func TestRound2SignedAndAbs(t *testing.T) {
	if got := round2Signed(5, 1); got != 3 {
		t.Errorf("round2Signed(5,1) = %d", got)
	}
	if got := round2Signed(-5, 1); got != -3 {
		t.Errorf("round2Signed(-5,1) = %d", got)
	}
	if abs(-4) != 4 || abs(4) != 4 || abs(0) != 0 {
		t.Error("abs")
	}
}

func TestMvProjection(t *testing.T) {
	if got := mvProjection(Mv{16, -16}, 2, 1); got != (Mv{32, -32}) {
		t.Errorf("projection = %v", got)
	}
	if got := mvProjection(Mv{5000, -5000}, 31, 1); got != (Mv{(1 << 14) - 1, -(1 << 14) + 1}) {
		t.Errorf("clamp = %v", got)
	}
	// numerator and denominator are limited to MAX_FRAME_DISTANCE.
	if got, want := mvProjection(Mv{64, 64}, 100, 100), mvProjection(Mv{64, 64}, 31, 31); got != want {
		t.Errorf("limits: %v != %v", got, want)
	}
	if got := mvProjection(Mv{64, 64}, -100, 1); got != mvProjection(Mv{64, 64}, -31, 1) {
		t.Errorf("negative limit: %v", got)
	}
}

func TestProjectPos(t *testing.T) {
	if v, ok := projectPos(3, 64, 1, 100, 8); !ok || v != 4 {
		t.Errorf("forward = %d %v", v, ok)
	}
	if v, ok := projectPos(3, -64, 1, 100, 8); !ok || v != 2 {
		t.Errorf("backward = %d %v", v, ok)
	}
	if _, ok := projectPos(0, -64, 1, 100, 8); ok {
		t.Error("negative position accepted")
	}
	if _, ok := projectPos(99, 64, 1, 100, 8); ok {
		t.Error("position past the end accepted")
	}
	// maxOff 0: stay inside the 64 pixel column of the source.
	if _, ok := projectPos(7, 64, 1, 100, 0); ok {
		t.Error("left the 8x8 group with no offset allowed")
	}
}

func TestGetModeGlobal(t *testing.T) {
	for _, m := range []int{GLOBAL_GLOBALMV} {
		if getMode(m, 0) != GLOBALMV || getMode(m, 1) != GLOBALMV {
			t.Errorf("mode %d", m)
		}
	}
	if getMode(NEARESTMV, 0) != NEARESTMV {
		t.Error("single mode passes through")
	}
}

func baseHeader() *header.FrameHeader {
	return &header.FrameHeader{MiRows: 4, MiCols: 4, FrameIsIntra: true, PrimaryRefFrame: header.PrimaryRefNone}
}

func TestNewFrameCaps(t *testing.T) {
	var slots [header.NumRefFrames]*FrameState
	for _, d := range [][2]int{{0, 4}, {4, 0}, {maxMiDim + 1, 4}, {4, maxMiDim + 1}} {
		fh := baseHeader()
		fh.MiRows, fh.MiCols = d[0], d[1]
		if _, err := NewFrame(testSeq(), fh, slots); err == nil {
			t.Errorf("%v accepted", d)
		}
	}
	if _, err := NewFrame(testSeq(), baseHeader(), slots); err != nil {
		t.Fatal(err)
	}
}

// The mi dimensions of every frame RelaxedLimits lets through (2^27 samples,
// sides up to 65536, mi units rounded up to a multiple of 2) stay inside the caps.
func TestMiCapsCoverRelaxedFrames(t *testing.T) {
	mi := func(v int) int { return 2 * ((v + 7) >> 3) }
	for _, d := range [][2]int{{2049, 65504}, {65504, 2049}, {11585, 11585}, {65536, 2048}, {8, 8}} {
		if !miWithinCaps(mi(d[1]), mi(d[0])) {
			t.Errorf("%dx%d refused", d[0], d[1])
		}
	}
	if miWithinCaps(mi(65536)+4, 4) || miWithinCaps(1<<12, 1<<12) {
		t.Error("oversized accepted")
	}
}

func TestNewFrameReferences(t *testing.T) {
	var slots [header.NumRefFrames]*FrameState
	fh := baseHeader()
	fh.FrameIsIntra = false
	if _, err := NewFrame(testSeq(), fh, slots); err != ErrNoReference {
		t.Fatalf("empty slots: %v", err)
	}
	fh.RefFrameIdx[0] = -1
	if _, err := NewFrame(testSeq(), fh, slots); err != ErrNoReference {
		t.Fatalf("negative index: %v", err)
	}
	fh.RefFrameIdx[0] = header.NumRefFrames
	if _, err := NewFrame(testSeq(), fh, slots); err != ErrNoReference {
		t.Fatalf("index past the slots: %v", err)
	}
	fh.RefFrameIdx = [header.RefsPerFrame]int{}
	st := &FrameState{MiRows: 4, MiCols: 4, SegmentIDs: make([]uint8, 16)}
	st.SegmentIDs[5] = 3
	slots[0] = st
	fh.Seg.Enabled = true
	fh.PrimaryRefFrame = 0
	f, err := NewFrame(testSeq(), fh, slots)
	if err != nil {
		t.Fatal(err)
	}
	if f.prevSeg[5] != 3 {
		t.Error("previous segment ids not loaded")
	}
	// A size mismatch loads zeros.
	st.MiRows = 2
	if f, err = NewFrame(testSeq(), fh, slots); err != nil || f.prevSeg[5] != 0 {
		t.Errorf("size mismatch: %v %d", err, f.prevSeg[5])
	}
}

func TestProjectRefusals(t *testing.T) {
	fh := baseHeader()
	fh.FrameIsIntra = false
	fh.OrderHint = 4
	good := func() *FrameState {
		return &FrameState{MiRows: 4, MiCols: 4, FrameType: header.InterFrame,
			MfRefFrames: make([]int8, 16), MfMvs: make([]Mv, 16)}
	}
	for name, mut := range map[string]func(*FrameState){
		"rows":  func(s *FrameState) { s.MiRows = 2 },
		"cols":  func(s *FrameState) { s.MiCols = 2 },
		"intra": func(s *FrameState) { s.FrameType = header.IntraOnlyFrame },
		"key":   func(s *FrameState) { s.FrameType = header.KeyFrame },
		"len":   func(s *FrameState) { s.MfRefFrames = s.MfRefFrames[:3] },
	} {
		s := good()
		mut(s)
		f := &Frame{seq: testSeq(), fh: fh}
		f.refs[0] = s
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panicked instead of refusing: %v", name, r)
				}
			}()
			if f.project(header.LastFrame, -1) {
				t.Errorf("%s: projected", name)
			}
		}()
	}
	f := &Frame{seq: testSeq(), fh: fh}
	f.refs[0] = good()
	if !f.project(header.LastFrame, -1) {
		t.Error("good source refused")
	}
}

func TestProjectWritesField(t *testing.T) {
	seq := testSeq()
	fh := baseHeader()
	fh.FrameIsIntra = false
	fh.MiRows, fh.MiCols = 8, 8
	fh.OrderHint = 10
	fh.OrderHints[header.LastFrame] = 9
	fh.OrderHints[header.GoldenFrame] = 8
	src := &FrameState{MiRows: 8, MiCols: 8, FrameType: header.InterFrame,
		MfRefFrames: make([]int8, 64), MfMvs: make([]Mv, 64)}
	src.SavedOrderHints[header.GoldenFrame] = 7
	for i := range src.MfRefFrames {
		src.MfRefFrames[i] = header.IntraFrame
	}
	src.MfRefFrames[3*8+3] = header.GoldenFrame
	src.MfMvs[3*8+3] = Mv{0, 0}
	f := &Frame{seq: seq, fh: fh}
	f.refs[0] = src
	f.w8 = 4
	for r := header.LastFrame; r <= header.AltrefFrame; r++ {
		f.mfmv[r] = make([]Mv, 16)
	}
	if !f.project(header.LastFrame, -1) {
		t.Fatal("not projected")
	}
	// The zero vector lands on its own 8x8 cell (1,1).
	if got := f.mfmv[header.LastFrame][1*4+1]; got != (Mv{0, 0}) {
		t.Errorf("cell = %v", got)
	}
}

func TestStateStorage(t *testing.T) {
	seq := testSeq()
	fh := baseHeader()
	fh.FrameIsIntra = false
	fh.MiRows, fh.MiCols = 2, 2
	fh.OrderHint = 10
	fh.OrderHints[header.LastFrame] = 9    // before the frame
	fh.OrderHints[header.AltrefFrame] = 12 // after it
	f := &Frame{seq: seq, fh: fh, prevSeg: []uint8{1, 2, 3, 4}}
	f.refFrames = make([]int8, 8)
	f.mvs = make([]Mv, 8)
	f.segIDs = []uint8{4, 3, 2, 1}
	f.refFrames[0], f.mvs[0] = header.LastFrame, Mv{8, -8}
	f.refFrames[2], f.mvs[2] = header.AltrefFrame, Mv{8, 8}                    // forward: not stored
	f.refFrames[4], f.mvs[4] = header.LastFrame, Mv{refMvsLimit + 1, 0}        // too long
	f.refFrames[6], f.mvs[6] = header.IntraFrame, Mv{1, 1}                     // intra
	f.refFrames[7], f.mvs[7] = header.LastFrame, Mv{3, 3}                      // list 1 wins
	f.refFrames[3], f.mvs[3] = header.LastFrame, Mv{refMvsLimit, -refMvsLimit} // exactly at the limit
	st := f.State()
	if st.MfRefFrames[0] != header.LastFrame || st.MfMvs[0] != (Mv{8, -8}) {
		t.Errorf("cell 0: %d %v", st.MfRefFrames[0], st.MfMvs[0])
	}
	if st.MfRefFrames[1] != refNone && st.MfRefFrames[1] != header.LastFrame {
		t.Errorf("cell 1: %d", st.MfRefFrames[1])
	}
	if st.MfRefFrames[1] != header.LastFrame || st.MfMvs[1] != (Mv{refMvsLimit, -refMvsLimit}) {
		t.Errorf("limit cell: %d %v", st.MfRefFrames[1], st.MfMvs[1])
	}
	if st.MfRefFrames[2] != refNone {
		t.Errorf("long vector stored: %d", st.MfRefFrames[2])
	}
	if st.MfRefFrames[3] != header.LastFrame || st.MfMvs[3] != (Mv{3, 3}) {
		t.Errorf("cell 3: %d %v", st.MfRefFrames[3], st.MfMvs[3])
	}
	if st.SegmentIDs[0] != 4 {
		t.Error("segment ids not copied")
	}
	fh.Seg.Enabled = true
	if st = f.State(); st.SegmentIDs[0] != 1 {
		t.Error("previous segment ids not kept when the map is not updated")
	}
	fh.Seg.UpdateMap = true
	if st = f.State(); st.SegmentIDs[0] != 4 {
		t.Error("updated map not saved")
	}
}
