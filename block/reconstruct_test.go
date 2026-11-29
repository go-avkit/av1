package block

import (
	"testing"

	"github.com/go-avkit/av1/header"
)

func TestFramePlane(t *testing.T) {
	seq := &header.SequenceHeader{}
	seq.Color.NumPlanes, seq.Color.SubsamplingX, seq.Color.SubsamplingY = 3, 1, 1
	fh := baseHeader()
	f, err := NewFrame(seq, fh, [header.NumRefFrames]*FrameState{})
	if err != nil {
		t.Fatal(err)
	}
	pix, stride, w, h := f.Plane(0)
	if w != 16 || h != 16 || stride != 16+planePad || len(pix) != stride*(16+planePad) {
		t.Errorf("luma: %d x %d stride %d len %d", w, h, stride, len(pix))
	}
	if pix, stride, w, h = f.Plane(2); w != 8 || h != 8 || stride != 8+planePad || len(pix) != stride*(8+planePad) {
		t.Errorf("chroma: %d x %d stride %d len %d", w, h, stride, len(pix))
	}
	for _, p := range []int{-1, 3} {
		if pix, _, _, _ = f.Plane(p); pix != nil {
			t.Errorf("plane %d exists", p)
		}
	}
	seq.Color.NumPlanes = 1
	if f, err = NewFrame(seq, fh, [header.NumRefFrames]*FrameState{}); err != nil {
		t.Fatal(err)
	}
	if pix, _, _, _ = f.Plane(1); pix != nil {
		t.Error("a monochrome frame has a chroma plane")
	}
	if pix, _, _, _ = f.Plane(0); pix == nil {
		t.Error("a monochrome frame has no luma plane")
	}
}

func TestIsSmooth(t *testing.T) {
	tl := &tile{r0: 0, c0: 0, stride: 8, rows: 8, mi: make([]miInfo, 64)}
	m := tl.cell(0, 0)
	m.yMode, m.uvMode = DC_PRED, SMOOTH_H_PRED
	m.refFrame[0] = header.IntraFrame
	if tl.isSmooth(0, 0, 0) || !tl.isSmooth(0, 0, 1) {
		t.Error("intra block: luma DC is not smooth, chroma SMOOTH_H is")
	}
	// An inter block has no chroma intra mode, whatever uvMode holds.
	m.refFrame[0] = header.LastFrame
	if tl.isSmooth(0, 0, 1) {
		t.Error("inter block counted as smooth in chroma")
	}
	m.yMode = SMOOTH_V_PRED
	if !tl.isSmooth(0, 0, 0) {
		t.Error("luma SMOOTH_V of an inter block is smooth")
	}
	m.yMode = PAETH_PRED
	if tl.isSmooth(0, 0, 0) {
		t.Error("PAETH is not smooth")
	}
}

func TestQIndexCur(t *testing.T) {
	fh := &header.FrameHeader{}
	fh.Quant.BaseQIdx = 100
	fh.Seg.FeatureEnabled[2][header.SegLvlAltQ] = true
	fh.Seg.FeatureData[2][header.SegLvlAltQ] = -30
	tl := &tile{fh: fh, currentQIdx: 60}
	check := func(what string, seg, want int) {
		t.Helper()
		if got := tl.qIndexCur(seg); got != want {
			t.Errorf("%s: %d, want %d", what, got, want)
		}
	}
	check("segmentation off ignores the feature", 2, 100)
	fh.Seg.Enabled = true
	check("segment without the feature", 1, 100)
	check("feature", 2, 70)
	fh.DeltaQ.Present = true
	check("delta q, no feature", 1, 60)
	check("delta q and feature", 2, 30)
	fh.Seg.FeatureData[2][header.SegLvlAltQ] = -200
	check("clipped below", 2, 0)
	fh.Seg.FeatureData[2][header.SegLvlAltQ] = 200
	check("clipped above", 2, 255)
}
