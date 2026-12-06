package block

import (
	"errors"
	"testing"

	"github.com/go-avkit/av1/header"
)

func refSeq() *header.SequenceHeader {
	s := &header.SequenceHeader{EnableOrderHint: true, OrderHintBits: 7}
	s.Color.NumPlanes, s.Color.SubsamplingX, s.Color.SubsamplingY = 3, 1, 1
	return s
}

// fitState is a state holding exactly the samples of a w x h 4:2:0 picture.
func fitState(w, h int) *FrameState {
	st := &FrameState{UpscaledWidth: w, FrameHeight: h}
	for p := 0; p < 3; p++ {
		pw, ph := w, h
		if p > 0 {
			pw, ph = (w+1)>>1, (h+1)>>1
		}
		st.Stride[p] = pw
		st.Pix[p] = make([]uint16, (ph-1)*pw+pw)
	}
	return st
}

func TestHoldsPlanes(t *testing.T) {
	seq := refSeq()
	if !fitState(9, 7).holdsPlanes(seq) {
		t.Fatal("an exact fit is refused")
	}
	for p := 0; p < 3; p++ {
		st := fitState(9, 7)
		st.Stride[p]++
		if st.holdsPlanes(seq) {
			t.Errorf("plane %d: stride %d with a buffer of the unstrided size accepted", p, st.Stride[p])
		}
		st = fitState(9, 7)
		st.Stride[p]--
		if st.holdsPlanes(seq) {
			t.Errorf("plane %d: stride below the width accepted", p)
		}
		st = fitState(9, 7)
		st.Pix[p] = st.Pix[p][:len(st.Pix[p])-1]
		if st.holdsPlanes(seq) {
			t.Errorf("plane %d: one sample short accepted", p)
		}
		st = fitState(9, 7)
		st.Pix[p] = append(st.Pix[p], 0)
		if !st.holdsPlanes(seq) {
			t.Errorf("plane %d: a longer buffer refused", p)
		}
	}
	// Empty pictures hold nothing, whatever the buffers.
	st := fitState(9, 7)
	st.UpscaledWidth = 0
	st.Stride = [3]int{9, 5, 5}
	if st.holdsPlanes(seq) {
		t.Error("zero width accepted")
	}
	st = fitState(9, 7)
	st.FrameHeight = 0
	st.Pix = [3][]uint16{make([]uint16, 100), make([]uint16, 100), make([]uint16, 100)}
	if st.holdsPlanes(seq) {
		t.Error("zero height accepted")
	}
	// A reference of another bit depth holds nothing usable.
	st = fitState(9, 7)
	st.BitDepth = 10
	if st.holdsPlanes(seq) {
		t.Error("a 10-bit reference accepted by a sequence of another bit depth")
	}
	seq10 := refSeq()
	seq10.Color.BitDepth = 10
	if st.holdsPlanes(seq10) != true {
		t.Error("a matching bit depth refused")
	}
	// A monochrome sequence checks the luma plane only.
	mono := refSeq()
	mono.Color.NumPlanes = 1
	st = fitState(9, 7)
	st.Pix[1], st.Stride[1] = nil, 0
	if !st.holdsPlanes(mono) {
		t.Error("monochrome refused for missing chroma")
	}
}

func TestNewFrameRefusesAMismatchedReference(t *testing.T) {
	seq := refSeq()
	fh := baseHeader()
	fh.FrameIsIntra = false
	fh.FrameWidth, fh.FrameHeight = 16, 16
	var slots [header.NumRefFrames]*FrameState
	good := fitState(16, 16)
	good.MiRows, good.MiCols = 4, 4
	slots[0] = good
	if _, err := NewFrame(seq, fh, slots); err != nil {
		t.Fatalf("a fitting reference: %v", err)
	}
	bad := fitState(16, 16)
	bad.Pix[0] = bad.Pix[0][:10]
	slots[0] = bad
	if _, err := NewFrame(seq, fh, slots); !errors.Is(err, ErrBadReference) {
		t.Fatalf("a short reference: %v", err)
	}
}

// The reference-scale limits of 5.9.7: 2*FrameWidth >= RefUpscaledWidth,
// 2*FrameHeight >= RefFrameHeight, FrameWidth <= 16*RefUpscaledWidth,
// FrameHeight <= 16*RefFrameHeight; both sides of each bound.
func TestNewFrameRefusesAnOutOfScaleReference(t *testing.T) {
	seq := refSeq()
	for _, c := range []struct {
		name         string
		fw, fh       int
		rw, rh       int
		wantAccepted bool
	}{
		{"same size", 16, 16, 16, 16, true},
		{"ref twice as wide", 16, 16, 32, 16, true},
		{"ref wider than twice", 16, 16, 33, 16, false},
		{"ref twice as tall", 16, 16, 16, 32, true},
		{"ref taller than twice", 16, 16, 16, 33, false},
		{"ref 16 times smaller in width", 16, 16, 1, 16, true},
		{"ref more than 16 times smaller in width", 17, 16, 1, 16, false},
		{"ref 16 times smaller in height", 16, 16, 16, 1, true},
		{"ref more than 16 times smaller in height", 16, 17, 16, 1, false},
	} {
		fh := baseHeader()
		fh.FrameIsIntra = false
		fh.FrameWidth, fh.FrameHeight = c.fw, c.fh
		var slots [header.NumRefFrames]*FrameState
		st := fitState(c.rw, c.rh)
		st.MiRows, st.MiCols = fh.MiRows, fh.MiCols
		slots[0] = st
		_, err := NewFrame(seq, fh, slots)
		if c.wantAccepted && err != nil {
			t.Errorf("%s: refused: %v", c.name, err)
		}
		if !c.wantAccepted && !errors.Is(err, ErrBadReference) {
			t.Errorf("%s: %v, want ErrBadReference", c.name, err)
		}
	}
}

func TestGrow(t *testing.T) {
	s := make([]int, 3, 8)
	s[0] = 7
	g := grow(s, 8)
	if len(g) != 8 || &g[0] != &s[0] {
		t.Errorf("cap == n: len %d, reused %v", len(g), &g[0] == &s[0])
	}
	g = grow(s, 5)
	if len(g) != 5 || &g[0] != &s[0] {
		t.Errorf("cap > n: len %d, reused %v", len(g), &g[0] == &s[0])
	}
	g = grow(s, 9)
	if len(g) != 9 || &g[0] == &s[0] || g[0] != 0 {
		t.Errorf("cap < n: len %d, fresh %v, g[0]=%d", len(g), &g[0] != &s[0], g[0])
	}
}

func TestDistanceWeights(t *testing.T) {
	seq := refSeq()
	// dist[l] = |relDist(OrderHints[ref l], OrderHint)| for refs 1 and 2.
	weights := func(h0, h1 uint32) (int32, int32) {
		fh := &header.FrameHeader{OrderHint: 10}
		fh.OrderHints[1], fh.OrderHints[2] = h0, h1
		tl := &tile{seq: seq, fh: fh}
		return tl.distanceWeights(&miInfo{refFrame: [2]int8{1, 2}})
	}
	// d0 = dist[1] (ref 2), d1 = dist[0] (ref 1).
	cases := []struct {
		name   string
		h0, h1 uint32
		fwd    int32
		bck    int32
	}{
		{"d0=0,d1=3", 7, 10, 3, 13},       // order 1, row 3
		{"d1=0,d0=3", 10, 7, 13, 3},       // order 0, row 3
		{"both zero", 10, 10, 3, 13},      // order 1, row 3
		{"equal, row 0", 9, 9, 7, 9},      // 1*3 > 1*2
		{"far apart, row 3", 1, 9, 3, 13}, // d1=9, d0=1
		{"row 1, order 0", 8, 7, 11, 5},
		{"row 1, order 1", 7, 8, 5, 11},
		{"row 2, order 1", 5, 8, 4, 12},
	}
	for _, c := range cases {
		if f, b := weights(c.h0, c.h1); f != c.fwd || b != c.bck {
			t.Errorf("%s: %d,%d want %d,%d", c.name, f, b, c.fwd, c.bck)
		}
	}
}
