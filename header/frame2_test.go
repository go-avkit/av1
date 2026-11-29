package header

import (
	"errors"
	"testing"

	"github.com/go-avkit/av1/obu"
)

func wDelta(w *bw, v int) {
	if v == 0 {
		w.f(1, 0)
		return
	}
	w.f(1, 1).su(7, v)
}

func TestQuantization(t *testing.T) {
	s := baseSeq()
	s.Color.SeparateUVDeltaQ = true
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.quant = func(w *bw) {
		w.f(8, 60)
		wDelta(w, -5)
		w.f(1, 1) // diff_uv_delta
		wDelta(w, 3)
		wDelta(w, -2)
		wDelta(w, 7)
		wDelta(w, 0)
		w.f(1, 1).f(4, 3).f(4, 4).f(4, 5)
	}
	h := mustDecode(t, d, intraHeader(s, o))
	want := Quant{BaseQIdx: 60, DeltaQYDc: -5, DiffUVDelta: true, DeltaQUDc: 3, DeltaQUAc: -2, DeltaQVDc: 7, DeltaQVAc: 0,
		UsingQMatrix: true, QMY: 3, QMU: 4, QMV: 5}
	if h.Quant != want {
		t.Errorf("%+v", h.Quant)
	}
	for p, v := range []int{3, 4, 5} {
		for seg := 0; seg < MaxSegments; seg++ {
			if h.SegQMLevel[p][seg] != v {
				t.Errorf("SegQMLevel[%d][%d]=%d", p, seg, h.SegQMLevel[p][seg])
			}
		}
	}
	// no diff_uv_delta: V copies U
	o.tail.quant = func(w *bw) {
		w.f(8, 60)
		w.f(1, 0)
		w.f(1, 0) // diff_uv_delta = 0
		wDelta(w, 9)
		wDelta(w, 10)
		w.f(1, 0)
	}
	h = mustDecode(t, d, intraHeader(s, o))
	if h.Quant.DiffUVDelta || h.Quant.DeltaQVDc != 9 || h.Quant.DeltaQVAc != 10 || h.Quant.DeltaQUDc != 9 || h.Quant.UsingQMatrix {
		t.Errorf("%+v", h.Quant)
	}
	// without separate_uv_delta_q, qm_v follows qm_u
	s2 := baseSeq()
	d2 := newDec(t, s2)
	o.tail.quant = func(w *bw) {
		w.f(8, 60)
		w.f(1, 0).f(1, 0).f(1, 0)
		w.f(1, 1).f(4, 1).f(4, 2)
	}
	h = mustDecode(t, d2, intraHeader(s2, o))
	if h.Quant.QMY != 1 || h.Quant.QMU != 2 || h.Quant.QMV != 2 {
		t.Errorf("%+v", h.Quant)
	}
}

func TestSegmentationAndLossless(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.quant = func(w *bw) {
		w.f(8, 100).f(1, 0).f(1, 0).f(1, 0).f(1, 1).f(4, 3).f(4, 4)
	}
	o.tail.seg = func(w *bw) {
		w.f(1, 1) // enabled; primary_ref_frame none implies update_map and update_data
		for i := 0; i < 8; i++ {
			for j := 0; j < 8; j++ {
				switch {
				case i == 0 && j == 0:
					w.f(1, 1).su(9, -256)
				case i == 1 && j == 1:
					w.f(1, 1).su(7, -64)
				case i == 1 && j == 2:
					w.f(1, 1).su(7, 63)
				case i == 2 && j == 5:
					w.f(1, 1).f(3, 3)
				case i == 3 && j == 6, i == 4 && j == 7:
					w.f(1, 1)
				default:
					w.f(1, 0)
				}
			}
		}
	}
	h := mustDecode(t, d, intraHeader(s, o))
	g := h.Seg
	if !g.Enabled || !g.UpdateMap || g.TemporalUpdate || !g.UpdateData || !g.SegIDPreSkip || g.LastActiveSegID != 4 {
		t.Errorf("%+v", g)
	}
	if g.FeatureData[0][0] != -255 || g.FeatureData[1][1] != -63 || g.FeatureData[1][2] != 63 || g.FeatureData[2][5] != 3 ||
		!g.FeatureEnabled[3][6] || g.FeatureData[3][6] != 0 || g.FeatureEnabled[0][1] {
		t.Errorf("features: %+v", g.FeatureData)
	}
	if !h.LosslessArray[0] || h.LosslessArray[1] || h.CodedLossless || h.AllLossless {
		t.Errorf("lossless: %v", h.LosslessArray)
	}
	if h.SegQMLevel[0][0] != 15 || h.SegQMLevel[1][0] != 15 || h.SegQMLevel[2][0] != 15 ||
		h.SegQMLevel[0][1] != 3 || h.SegQMLevel[1][1] != 4 || h.SegQMLevel[2][1] != 4 {
		t.Errorf("qm levels: %v", h.SegQMLevel)
	}
	// An unsigned feature above its maximum is clipped (the 3-bit reference).
	o.tail.seg = func(w *bw) {
		w.f(1, 1)
		for i := 0; i < 8; i++ {
			for j := 0; j < 8; j++ {
				if i == 0 && j == 5 {
					w.f(1, 1).f(3, 7)
				} else if i == 0 && j == 0 {
					w.f(1, 1).su(9, 255)
				} else {
					w.f(1, 0)
				}
			}
		}
	}
	h = mustDecode(t, d, intraHeader(s, o))
	if h.Seg.FeatureData[0][5] != 7 || h.Seg.FeatureData[0][0] != 255 || h.Seg.LastActiveSegID != 0 || !h.Seg.SegIDPreSkip {
		t.Errorf("%+v", h.Seg)
	}
	if h.LosslessArray[0] {
		t.Error("qindex clipped to 255 is not lossless")
	}

	// Fully lossless frame: nothing after the segmentation is coded.
	lossless := intraOpts{orderHint: 2}
	lossless.tail.quant = func(w *bw) { w.f(8, 0).f(1, 0).f(1, 0).f(1, 0).f(1, 1).f(4, 8).f(4, 9) }
	lossless.tail.dq = none
	lossless.tail.lf, lossless.tail.cdef, lossless.tail.lr, lossless.tail.tx = none, none, none, none
	h = mustDecode(t, d, intraHeader(s, lossless))
	if !h.CodedLossless || !h.AllLossless || h.TxMode != Only4x4 || h.LF.Level != [4]int{} || h.Lr.UsesLr || h.Cdef.Bits != 0 || h.Cdef.Damping != 3 {
		t.Errorf("%+v", h)
	}
	for i := 0; i < 8; i++ {
		if !h.LosslessArray[i] || h.SegQMLevel[0][i] != 15 {
			t.Errorf("segment %d", i)
		}
	}
	if h.LF.RefDeltas != defaultLFRefDeltas() || h.DeltaQ.Present {
		t.Errorf("lf defaults: %+v", h.LF)
	}
	// Lossless coding but superres on: not AllLossless, so lr_params are read.
	s3 := baseSeq()
	s3.EnableSuperres = true
	d3 := newDec(t, s3)
	lossless.superres = 12
	lossless.tail.lr = func(w *bw) { w.f(2, 0).f(2, 0).f(2, 0) }
	h = mustDecode(t, d3, intraHeader(s3, lossless))
	if !h.CodedLossless || h.AllLossless || h.Lr.UsesLr {
		t.Errorf("%+v", h)
	}
	// One non-zero delta breaks losslessness.
	lossless.superres = 0
	lossless.tail.quant = func(w *bw) { w.f(8, 0); wDelta(w, 1); w.f(1, 0).f(1, 0).f(1, 0) }
	lossless.tail.dq = zeroBit // base_q_idx is 0: delta_q_present is not coded; keep the stream shape below
	lossless.tail.dq = none
	lossless.tail.lf = func(w *bw) { w.f(6, 0).f(6, 0).f(3, 0).f(1, 0) }
	lossless.tail.cdef = func(w *bw) { w.f(2, 0).f(2, 0).f(4, 0).f(2, 0).f(4, 0).f(2, 0) }
	lossless.tail.lr = func(w *bw) { w.f(2, 0).f(2, 0).f(2, 0) }
	lossless.tail.tx = func(w *bw) { w.f(1, 0) }
	h = mustDecode(t, d, intraHeader(s, lossless))
	if h.CodedLossless || h.TxMode != TxModeLargest {
		t.Errorf("%+v", h)
	}
}

func TestDeltaQAndLF(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.dq = func(w *bw) { w.f(1, 1).f(2, 2).f(1, 1).f(2, 1).f(1, 1) }
	h := mustDecode(t, d, intraHeader(s, o))
	if !h.DeltaQ.Present || h.DeltaQ.Res != 2 || !h.DeltaLF.Present || h.DeltaLF.Res != 1 || !h.DeltaLF.Multi {
		t.Errorf("%+v %+v", h.DeltaQ, h.DeltaLF)
	}
	o.tail.dq = func(w *bw) { w.f(1, 1).f(2, 0).f(1, 0) }
	h = mustDecode(t, d, intraHeader(s, o))
	if !h.DeltaQ.Present || h.DeltaLF.Present || h.DeltaLF.Res != 0 || h.DeltaLF.Multi {
		t.Errorf("%+v %+v", h.DeltaQ, h.DeltaLF)
	}
}

func TestLoopFilterDeltas(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.lf = func(w *bw) {
		w.f(6, 0).f(6, 0) // both zero: no chroma levels
		w.f(3, 1).f(1, 1).f(1, 1)
		for i := 0; i < 8; i++ {
			switch i {
			case 0:
				w.f(1, 1).su(7, 5)
			case 4:
				w.f(1, 1).su(7, -3)
			default:
				w.f(1, 0)
			}
		}
		w.f(1, 0).f(1, 1).su(7, 2)
	}
	h := mustDecode(t, d, intraHeader(s, o))
	if h.LF.Level != [4]int{} || h.LF.Sharpness != 1 || !h.LF.DeltaEnabled || !h.LF.DeltaUpdate ||
		h.LF.RefDeltas != [8]int{5, 0, 0, 0, -3, 0, -1, -1} || h.LF.ModeDeltas != [2]int{0, 2} {
		t.Errorf("%+v", h.LF)
	}
	o.tail.lf = func(w *bw) { w.f(6, 1).f(6, 0).f(6, 7).f(6, 8).f(3, 0).f(1, 0) }
	h = mustDecode(t, d, intraHeader(s, o))
	if h.LF.Level != [4]int{1, 0, 7, 8} || h.LF.DeltaEnabled || h.LF.DeltaUpdate {
		t.Errorf("%+v", h.LF)
	}
	// Only the second luma level non-zero still codes the chroma levels.
	o.tail.lf = func(w *bw) { w.f(6, 0).f(6, 9).f(6, 7).f(6, 8).f(3, 0).f(1, 0) }
	h = mustDecode(t, d, intraHeader(s, o))
	if h.LF.Level != [4]int{0, 9, 7, 8} {
		t.Errorf("%+v", h.LF)
	}
}

func TestMonoAndDisabledTools(t *testing.T) {
	s := baseSeq()
	s.Color.MonoChrome, s.Color.NumPlanes = true, 1
	s.Color.ColorRange = true
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.quant = func(w *bw) { w.f(8, 77).f(1, 0).f(1, 0) }
	o.tail.lf = func(w *bw) { w.f(6, 3).f(6, 4).f(3, 0).f(1, 0) }
	o.tail.cdef = func(w *bw) { w.f(2, 0).f(2, 0).f(4, 9).f(2, 3) }
	o.tail.lr = func(w *bw) { w.f(2, 3).f(1, 1).f(1, 0) }
	h := mustDecode(t, d, intraHeader(s, o))
	if h.Quant.BaseQIdx != 77 || h.LF.Level != [4]int{3, 4, 0, 0} || h.Cdef.YPriStrength[0] != 9 || h.Cdef.YSecStrength[0] != 4 ||
		h.Cdef.UVPriStrength[0] != 0 || h.Lr.Type != [3]uint8{RestoreSgrproj} || !h.Lr.UsesLr || h.Lr.UsesChromaLr {
		t.Errorf("%+v", h)
	}
	// 64x64 superblocks, luma only restoration, shift bits 1 then 0.
	if h.Lr.UnitShift != 1 || h.Lr.LoopRestorationSize[0] != 128 || h.Lr.UVShift != 0 {
		t.Errorf("%+v", h.Lr)
	}

	// cdef and restoration disabled in the sequence header
	s2 := baseSeq()
	s2.EnableCdef, s2.EnableRestoration = false, false
	d2 := newDec(t, s2)
	h = mustDecode(t, d2, intraHeader(s2, intraOpts{orderHint: 1}))
	if h.Cdef.Bits != 0 || h.Cdef.Damping != 3 || h.Lr.UsesLr {
		t.Errorf("%+v %+v", h.Cdef, h.Lr)
	}
}

func TestRestorationUnits(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	check := func(name string, d *Decoder, s *SequenceHeader, fn func(*bw), want LR) {
		t.Helper()
		o.tail.lr = fn
		h := mustDecode(t, d, intraHeader(s, o))
		if h.Lr != want {
			t.Errorf("%s: %+v want %+v", name, h.Lr, want)
		}
	}
	check("none", d, s, func(w *bw) { w.f(2, 0).f(2, 0).f(2, 0) }, LR{})
	check("luma only, shift 0", d, s, func(w *bw) { w.f(2, 2).f(2, 0).f(2, 0).f(1, 0) },
		LR{Type: [3]uint8{RestoreWiener}, UsesLr: true, LoopRestorationSize: [3]int{64, 64, 64}})
	check("chroma only, shift 1", d, s, func(w *bw) { w.f(2, 0).f(2, 3).f(2, 0).f(1, 1).f(1, 0).f(1, 0) },
		LR{Type: [3]uint8{0, RestoreSgrproj, 0}, UsesLr: true, UsesChromaLr: true, UnitShift: 1, LoopRestorationSize: [3]int{128, 128, 128}})
	check("shift 2, uv shift", d, s, func(w *bw) { w.f(2, 3).f(2, 0).f(2, 3).f(1, 1).f(1, 1).f(1, 1) },
		LR{Type: [3]uint8{RestoreSgrproj, 0, RestoreSgrproj}, UsesLr: true, UsesChromaLr: true, UnitShift: 2, UVShift: 1, LoopRestorationSize: [3]int{256, 128, 128}})
	// 4:4:4: no uv_shift bit
	s444 := baseSeq()
	s444.SeqProfile = 1
	s444.Color.SubsamplingX, s444.Color.SubsamplingY = 0, 0
	d444 := newDec(t, s444)
	check("444", d444, s444, func(w *bw) { w.f(2, 1).f(2, 1).f(2, 1).f(1, 1).f(1, 0) },
		LR{Type: [3]uint8{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, UsesLr: true, UsesChromaLr: true, UnitShift: 1, LoopRestorationSize: [3]int{128, 128, 128}})
	// 128x128 superblocks: one bit plus one
	s128 := baseSeq()
	s128.Use128x128Superblock = true
	d128 := newDec(t, s128)
	check("sb128 shift 0", d128, s128, func(w *bw) { w.f(2, 2).f(2, 0).f(2, 0).f(1, 0) },
		LR{Type: [3]uint8{RestoreWiener}, UsesLr: true, UnitShift: 1, LoopRestorationSize: [3]int{128, 128, 128}})
	check("sb128 shift 1", d128, s128, func(w *bw) { w.f(2, 2).f(2, 0).f(2, 0).f(1, 1) },
		LR{Type: [3]uint8{RestoreWiener}, UsesLr: true, UnitShift: 2, LoopRestorationSize: [3]int{256, 256, 256}})
}

func TestDecodeSubexpAndRecenter(t *testing.T) {
	cases := [][3]int{{0, 0, 0}, {5, 0, 5}, {5, 1, 4}, {5, 2, 6}, {5, 10, 10}, {5, 11, 11}, {3, 7, 7}}
	for _, c := range cases {
		if got := inverseRecenter(c[0], c[1]); got != c[2] {
			t.Errorf("inverseRecenter(%d,%d)=%d want %d", c[0], c[1], got, c[2])
		}
	}
}

func TestOperatingPointAndOBUHandling(t *testing.T) {
	s := baseSeq()
	s.OperatingPoints = []OperatingPoint{{Idc: 0x103, SeqLevelIdx: 5}, {Idc: 0, SeqLevelIdx: 5}}
	d := newDec(t, s)
	w := intraHeader(s, intraOpts{orderHint: 1})
	o := frameOBU(w.align().bytes())
	o.ExtensionFlag, o.TemporalID = true, 3
	res, err := d.Decode(o)
	if err != nil || !res.Dropped || res.Frame != nil {
		t.Fatalf("temporal id 3 must be dropped: %+v %v", res, err)
	}
	o.TemporalID, o.SpatialID = 1, 1
	if res, _ = d.Decode(o); !res.Dropped {
		t.Error("spatial id 1 must be dropped")
	}
	o.TemporalID, o.SpatialID = 1, 0
	if res, err = d.Decode(o); err != nil || res.Dropped || res.Frame == nil {
		t.Fatalf("temporal id 1 kept: %+v %v", res, err)
	}
	d = newDec(t, s)
	o.ExtensionFlag, o.TemporalID = false, 0
	if res, err = d.Decode(o); err != nil || res.Dropped {
		t.Errorf("no extension: %v %v", res.Dropped, err)
	}
	d = newDec(t, s)
	d.OperatingPoint = 1
	o.ExtensionFlag, o.TemporalID, o.SpatialID = true, 7, 3
	if res, err = d.Decode(o); err != nil || res.Dropped {
		t.Errorf("idc 0 keeps everything: %v %v", res.Dropped, err)
	}
	d.OperatingPoint = 2
	if _, err = d.Decode(o); !errors.Is(err, ErrSyntax) {
		t.Errorf("operating point out of range: %v", err)
	}
	d.OperatingPoint = -1
	if _, err = d.Decode(o); !errors.Is(err, ErrSyntax) {
		t.Errorf("negative operating point: %v", err)
	}

	// no sequence header
	fresh := &Decoder{}
	if _, err = fresh.Decode(frameOBU([]byte{0})); !errors.Is(err, ErrNoSequenceHeader) {
		t.Errorf("no sequence header: %v", err)
	}
	// reserved, metadata, padding, tile list and temporal delimiters are ignored
	for _, ty := range []uint8{2, 5, 8, 15, 9} {
		o := frameOBU(nil)
		o.Type = obu.Type(ty)
		if res, err := fresh.Decode(o); err != nil || res.Frame != nil || res.Seq != nil || res.Dropped {
			t.Errorf("type %d: %+v %v", ty, res, err)
		}
	}
	// a bad sequence header is refused and does not replace the active one
	d = newDec(t, s)
	bad := frameOBU([]byte{0xE0})
	bad.Type = obu.TypeSequenceHeader
	if _, err = d.Decode(bad); err == nil {
		t.Error("bad sequence header accepted")
	}
	if d.Sequence() == nil || d.Sequence().MaxFrameWidthMinus1 != 639 {
		t.Error("active sequence header lost")
	}
}
