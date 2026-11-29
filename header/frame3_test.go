package header

import (
	"errors"
	"slices"
	"testing"

	"github.com/go-avkit/av1/obu"
)

// refsDec returns a decoder whose slots hold order hints
// [11 12 8 14 10 10 10 10], all of size 640x360.
func refsDec(t *testing.T, s *SequenceHeader) *Decoder {
	t.Helper()
	d := newDec(t, s)
	mustDecode(t, d, intraHeader(s, intraOpts{orderHint: 10}))
	for _, c := range [][2]uint64{{11, 0x01}, {12, 0x02}, {8, 0x04}, {14, 0x08}} {
		mustDecode(t, d, interHeader(s, interOpts{orderHint: c[0], primary: PrimaryRefNone, refresh: c[1]}))
	}
	return d
}

func inter13(refIdx [7]uint64) interOpts {
	return interOpts{orderHint: 13, primary: PrimaryRefNone, refresh: 0x10, refIdx: refIdx, foundRef: -1}
}

func TestSignBiasAndSkipMode(t *testing.T) {
	s := baseSeq()
	d := refsDec(t, s)
	o := inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
	o.tail.inter = func(w *bw) { w.f(1, 1).f(1, 1).f(1, 0) } // reference_select, skip_mode_present, warped
	h := mustDecode(t, d, interHeader(s, o))
	if h.FrameType != InterFrame || h.FrameIsIntra || h.RefFrameIdx != [7]int{0, 1, 2, 3, 0, 1, 2} {
		t.Errorf("%+v", h.RefFrameIdx)
	}
	if !slices.Equal(h.OrderHints[1:], []uint32{11, 12, 8, 14, 11, 12, 8}) {
		t.Errorf("order hints %v", h.OrderHints)
	}
	for ref := 1; ref < 8; ref++ {
		if h.RefFrameSignBias[ref] != (ref == 4) {
			t.Errorf("sign bias %v", h.RefFrameSignBias)
		}
	}
	if !h.ReferenceSelect || !h.SkipModeAllowed || !h.SkipModePresent || h.SkipModeFrame != [2]int{2, 4} {
		t.Errorf("skip mode: %+v %v", h.SkipModeFrame, h.SkipModeAllowed)
	}

	// all references in the past: the two closest, in reference order
	d = refsDec(t, s)
	o = inter13([7]uint64{3, 1, 0, 2, 0, 1, 2})
	o.orderHint = 20
	o.tail.inter = func(w *bw) { w.f(1, 1).f(1, 0).f(1, 0) }
	h = mustDecode(t, d, interHeader(s, o))
	if !h.SkipModeAllowed || h.SkipModePresent || h.SkipModeFrame != [2]int{1, 2} {
		t.Errorf("forward only: %+v %v %v", h.SkipModeFrame, h.SkipModeAllowed, h.SkipModePresent)
	}

	// all references in the future: no skip mode
	d = refsDec(t, s)
	o = inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
	o.orderHint = 5
	o.tail.inter = func(w *bw) { w.f(1, 1).f(1, 0) }
	h = mustDecode(t, d, interHeader(s, o))
	if h.SkipModeAllowed || h.SkipModePresent {
		t.Errorf("backward only: %v", h.SkipModeFrame)
	}
	for ref := 1; ref < 8; ref++ {
		if !h.RefFrameSignBias[ref] {
			t.Errorf("sign bias %v", h.RefFrameSignBias)
		}
	}
	// reference_select 0 forbids skip mode
	d = refsDec(t, s)
	h = mustDecode(t, d, interHeader(s, inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})))
	if h.SkipModeAllowed || h.ReferenceSelect {
		t.Error("skip mode without reference_select")
	}
}

func TestSetFrameRefs(t *testing.T) {
	s := baseSeq()
	d := refsDec(t, s)
	o := inter13([7]uint64{})
	o.short, o.last, o.gold = true, 0, 3
	h := mustDecode(t, d, interHeader(s, o))
	if !h.FrameRefsShortSignaling || h.LastFrameIdx != 0 || h.GoldFrameIdx != 3 || h.RefFrameIdx != [7]int{0, 1, 7, 3, 6, 5, 4} {
		t.Errorf("%+v", h.RefFrameIdx)
	}
	d = refsDec(t, s)
	o = inter13([7]uint64{})
	o.orderHint = 9
	o.short, o.last, o.gold = true, 2, 0
	h = mustDecode(t, d, interHeader(s, o))
	if h.RefFrameIdx != [7]int{2, 2, 2, 0, 4, 5, 3} {
		t.Errorf("%+v", h.RefFrameIdx)
	}
}

func TestFrameSizeWithRefs(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	mustDecode(t, d, intraHeader(s, intraOpts{orderHint: 10, override: true, w: 319, h: 179}))
	o := inter13([7]uint64{0, 1, 2, 4, 0, 1, 2})
	o.override, o.foundRef = true, 3
	h := mustDecode(t, d, interHeader(s, o))
	if !h.FoundRef || h.FrameWidth != 320 || h.FrameHeight != 180 || h.UpscaledWidth != 320 || h.MiCols != 80 || h.MiRows != 46 ||
		h.RenderWidth != 320 || h.RenderHeight != 180 {
		t.Errorf("%+v", h)
	}
	// no reference matches: explicit size and render size
	o = inter13([7]uint64{0, 1, 2, 4, 0, 1, 2})
	o.override, o.foundRef, o.w, o.h, o.render, o.rw, o.rh = true, -1, 399, 199, true, 799, 599
	h = mustDecode(t, d, interHeader(s, o))
	if h.FoundRef || h.FrameWidth != 400 || h.FrameHeight != 200 || h.RenderWidth != 800 || h.RenderHeight != 600 || !h.RenderAndFrameSizeDifferent {
		t.Errorf("%+v", h)
	}
	// size above the sequence maximum
	o.w = 799
	if _, err := decodeHdr(d, interHeader(s, o)); !errors.Is(err, ErrLimit) {
		t.Errorf("oversized inter frame: %v", err)
	}
	if _, err := decodeHdr(newDec(t, s), intraHeader(s, intraOpts{override: true, w: 799, h: 100})); !errors.Is(err, ErrLimit) {
		t.Errorf("oversized key frame: %v", err)
	}
	if _, err := decodeHdr(newDec(t, s), intraHeader(s, intraOpts{override: true, w: 100, h: 399})); !errors.Is(err, ErrLimit) {
		t.Errorf("oversized key frame height: %v", err)
	}
}

func TestMissingReferences(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	mustDecode(t, d, intraHeader(s, intraOpts{hidden: true, showable: true, refresh: 0x01, orderHint: 5}))
	o := inter13([7]uint64{0, 0, 0, 0, 0, 1, 0})
	if _, err := decodeHdr(d, interHeader(s, o)); !errors.Is(err, ErrMissingReference) {
		t.Errorf("unwritten ref_frame_idx slot: %v", err)
	}
	o = inter13([7]uint64{})
	if _, err := decodeHdr(newDec(t, s), interHeader(s, o)); !errors.Is(err, ErrMissingReference) {
		t.Errorf("inter frame without any key frame: %v", err)
	}
}

func TestErrorResilientRefOrderHints(t *testing.T) {
	s := baseSeq()
	d := refsDec(t, s)
	o := inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
	o.errRes = true
	o.tail.inter = func(w *bw) { w.f(1, 0) } // reference_select; no allow_warped_motion in error resilient mode
	o.refHints = []uint64{11, 12, 8, 14, 10, 10, 10, 99}
	h := mustDecode(t, d, interHeader(s, o))
	if !h.ErrorResilientMode || !h.RefOrderHintsPresent || h.RefOrderHintRead != [8]uint32{11, 12, 8, 14, 10, 10, 10, 99} ||
		h.PrimaryRefFrame != PrimaryRefNone {
		t.Errorf("%+v", h.RefOrderHintRead)
	}
}

func TestPrimaryRefFrameLoads(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	key := intraOpts{orderHint: 10}
	key.tail.seg = func(w *bw) {
		w.f(1, 1)
		for i := 0; i < 8; i++ {
			for j := 0; j < 8; j++ {
				if i == 0 && j == 0 {
					w.f(1, 1).su(9, 20)
				} else {
					w.f(1, 0)
				}
			}
		}
	}
	key.tail.lf = func(w *bw) {
		w.f(6, 4).f(6, 4).f(6, 4).f(6, 4).f(3, 0).f(1, 1).f(1, 1)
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
		w.f(1, 0).f(1, 0)
	}
	mustDecode(t, d, intraHeader(s, key))
	o := inter13([7]uint64{})
	o.primary = 0
	o.tail.seg = func(w *bw) { w.f(1, 1).f(1, 0).f(1, 0) } // enabled, update_map 0, update_data 0
	o.tail.lf = func(w *bw) { w.f(6, 1).f(6, 1).f(6, 1).f(6, 1).f(3, 0).f(1, 1).f(1, 0) }
	h := mustDecode(t, d, interHeader(s, o))
	if h.PrimaryRefFrame != 0 {
		t.Errorf("primary %d", h.PrimaryRefFrame)
	}
	if h.LF.RefDeltas != [8]int{5, 0, 0, 0, -3, 0, -1, -1} || h.LF.DeltaUpdate {
		t.Errorf("loop filter deltas %+v", h.LF)
	}
	if !h.Seg.Enabled || h.Seg.UpdateMap || h.Seg.UpdateData || !h.Seg.FeatureEnabled[0][0] || h.Seg.FeatureData[0][0] != 20 ||
		h.Seg.LastActiveSegID != 0 || h.Seg.SegIDPreSkip {
		t.Errorf("segmentation %+v", h.Seg)
	}
	// segmentation disabled drops the loaded features
	o.tail.seg = nil
	d2 := newDec(t, s)
	mustDecode(t, d2, intraHeader(s, key))
	h = mustDecode(t, d2, interHeader(s, o))
	if h.Seg.Enabled || h.Seg.FeatureEnabled[0][0] {
		t.Errorf("%+v", h.Seg)
	}
}

func TestGlobalMotion(t *testing.T) {
	s := baseSeq()
	d := refsDec(t, s)
	o := inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
	o.hp = true
	o.tail.gm = func(w *bw) {
		w.f(1, 1).f(1, 0).f(1, 1)         // ref 1: translation
		w.f(1, 0).f(3, 1).f(1, 0).f(3, 2) // params 0 and 1
		w.f(1, 1).f(1, 1)                 // ref 2: rot-zoom
		for i := 0; i < 4; i++ {
			w.f(1, 0).f(3, 0)
		}
		w.f(1, 1).f(1, 0).f(1, 0) // ref 3: affine
		for i := 0; i < 6; i++ {
			w.f(1, 0).f(3, 0)
		}
		for i := 4; i < 8; i++ {
			w.f(1, 0)
		}
	}
	h := mustDecode(t, d, interHeader(s, o))
	if h.GM.Type[1] != 1 || h.GM.Type[2] != 2 || h.GM.Type[3] != 3 || h.GM.Type[4] != 0 {
		t.Errorf("types %v", h.GM.Type)
	}
	if h.GM.Params[1][0] != -8192 || h.GM.Params[1][1] != 8192 || h.GM.Params[1][2] != 1<<16 || h.GM.Params[1][5] != 1<<16 {
		t.Errorf("translation %v", h.GM.Params[1])
	}
	if h.GM.Params[2] != defaultGMParams || h.GM.Params[3] != defaultGMParams || h.GM.Params[4] != defaultGMParams {
		t.Errorf("%v %v", h.GM.Params[2], h.GM.Params[3])
	}
}

func showWriter(idx uint64) *bw {
	w := &bw{}
	return w.f(1, 1).f(3, idx)
}

func TestShowExistingFrame(t *testing.T) {
	s := baseSeq()
	s.FilmGrainParamsPresent = true
	d := newDec(t, s)
	key := intraOpts{hidden: true, showable: true, refresh: 0xFF, orderHint: 5}
	key.tail.film = grainFull(321, false)
	mustDecode(t, d, intraHeader(s, key))
	res, err := decodeHdr(d, showWriter(3))
	if err != nil {
		t.Fatal(err)
	}
	h := res.Frame
	if !h.ShowExistingFrame || h.FrameToShowMapIdx != 3 || h.FrameType != KeyFrame || !h.ShowFrame || h.RefreshFrameFlags != 0xFF ||
		h.OrderHint != 5 || h.FrameWidth != 640 || h.FrameHeight != 360 || h.MiCols != 160 ||
		!h.FilmGrain.ApplyGrain || h.FilmGrain.GrainSeed != 321 || h.HeaderBits != 4 || h.HeaderBytes != 1 {
		t.Errorf("%+v", h)
	}
	// A shown inter frame is showable (showable_frame = 1); a shown key
	// frame is not.
	s = baseSeq()
	d = refsDec(t, s)
	o := inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
	o.refresh = 0x20
	mustDecode(t, d, interHeader(s, o))
	res, err = decodeHdr(d, showWriter(5))
	if err != nil || res.Frame.FrameType != InterFrame || res.Frame.OrderHint != 13 || res.Frame.RefreshFrameFlags != 0 {
		t.Errorf("show an inter frame: %v", err)
	}
	d = newDec(t, s)
	mustDecode(t, d, intraHeader(s, intraOpts{orderHint: 4}))
	if _, err = decodeHdr(d, showWriter(0)); !errors.Is(err, ErrSyntax) {
		t.Errorf("a shown key frame is not showable: %v", err)
	}
	if _, err = decodeHdr(newDec(t, s), showWriter(1)); !errors.Is(err, ErrMissingReference) {
		t.Errorf("empty slot: %v", err)
	}
	// slot never written
	d = newDec(t, s)
	mustDecode(t, d, intraHeader(s, intraOpts{hidden: true, showable: true, refresh: 0x01, orderHint: 5}))
	if _, err = decodeHdr(d, showWriter(1)); !errors.Is(err, ErrMissingReference) {
		t.Errorf("unwritten slot: %v", err)
	}
	res, err = decodeHdr(d, showWriter(0))
	if err != nil || res.Frame.OrderHint != 5 {
		t.Errorf("%v", err)
	}
	// OBU_FRAME cannot carry show_existing_frame
	o2 := frameOBU(showWriter(0).align().bytes())
	o2.Type = obu.TypeFrame
	if _, err = d.Decode(o2); !errors.Is(err, ErrSyntax) {
		t.Errorf("show_existing in OBU_FRAME: %v", err)
	}
}

// grainFull writes film_grain_params() with every table populated.
func grainFull(seed uint64, inter bool) func(*bw) {
	return func(w *bw) {
		w.f(1, 1).f(16, seed)
		if inter {
			w.f(1, 1)
		}
		w.f(4, 2).f(8, 10).f(8, 50).f(8, 200).f(8, 100)
		w.f(1, 0)                                        // chroma_scaling_from_luma
		w.f(4, 1).f(8, 128).f(8, 60)                     // cb
		w.f(4, 2).f(8, 30).f(8, 10).f(8, 250).f(8, 90)   // cr
		w.f(2, 2).f(2, 1)                                // grain_scaling_minus_8, ar_coeff_lag
		for _, v := range []uint64{130, 120, 128, 140} { // luma
			w.f(8, v)
		}
		for v := uint64(1); v <= 5; v++ {
			w.f(8, v)
		}
		for v := uint64(11); v <= 15; v++ {
			w.f(8, v)
		}
		w.f(2, 3).f(2, 1)
		w.f(8, 100).f(8, 150).f(9, 300)
		w.f(8, 90).f(8, 80).f(9, 200)
		w.f(1, 1).f(1, 0)
	}
}

func TestFilmGrain(t *testing.T) {
	s := baseSeq()
	s.FilmGrainParamsPresent = true
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.film = grainFull(1234, false)
	h := mustDecode(t, d, intraHeader(s, o))
	g := h.FilmGrain
	if !g.ApplyGrain || g.GrainSeed != 1234 || !g.UpdateGrain || g.NumYPoints != 2 || g.PointYValue[1] != 200 || g.PointYScaling[1] != 100 ||
		g.ChromaScalingFromLuma || g.NumCbPoints != 1 || g.PointCbValue[0] != 128 || g.PointCbScaling[0] != 60 ||
		g.NumCrPoints != 2 || g.PointCrValue[1] != 250 || g.PointCrScaling[1] != 90 ||
		g.GrainScalingMinus8 != 2 || g.ArCoeffLag != 1 || g.ArCoeffsYPlus128[0] != 130 || g.ArCoeffsYPlus128[3] != 140 || g.ArCoeffsCbPlus128[4] != 5 || g.ArCoeffsCrPlus128[0] != 11 || g.ArCoeffsCrPlus128[4] != 15 ||
		g.ArCoeffShiftMinus6 != 3 || g.GrainScaleShift != 1 || g.CbMult != 100 || g.CbLumaMult != 150 || g.CbOffset != 300 ||
		g.CrMult != 90 || g.CrLumaMult != 80 || g.CrOffset != 200 || !g.OverlapFlag || g.ClipToRestrictedRange {
		t.Errorf("%+v", g)
	}

	// chroma scaling from luma: no chroma point counts, one coefficient each
	o.tail.film = func(w *bw) {
		w.f(1, 1).f(16, 7)
		w.f(4, 1).f(8, 5).f(8, 9).f(1, 1)
		w.f(2, 0).f(2, 0)
		w.f(8, 77).f(8, 78)
		w.f(2, 0).f(2, 0).f(1, 0).f(1, 1)
	}
	h = mustDecode(t, d, intraHeader(s, o))
	g = h.FilmGrain
	if !g.ChromaScalingFromLuma || g.NumCbPoints != 0 || g.NumCrPoints != 0 || g.ArCoeffsCbPlus128[0] != 77 || g.ArCoeffsCrPlus128[0] != 78 || !g.ClipToRestrictedRange {
		t.Errorf("%+v", g)
	}
	// 4:2:0 without luma points: no chroma points either
	o.tail.film = func(w *bw) {
		w.f(1, 1).f(16, 8)
		w.f(4, 0).f(1, 0)
		w.f(2, 1).f(2, 0)
		w.f(2, 0).f(2, 0).f(1, 0).f(1, 0)
	}
	h = mustDecode(t, d, intraHeader(s, o))
	if h.FilmGrain.NumYPoints != 0 || h.FilmGrain.NumCbPoints != 0 || h.FilmGrain.GrainScalingMinus8 != 1 {
		t.Errorf("%+v", h.FilmGrain)
	}
	// apply_grain 0 resets the parameters
	o.tail.film = zeroBit
	h = mustDecode(t, d, intraHeader(s, o))
	if h.FilmGrain != (FilmGrain{}) {
		t.Errorf("%+v", h.FilmGrain)
	}
	// a hidden frame that is not showable carries no film grain bits
	hid := intraOpts{hidden: true, refresh: 0x01, orderHint: 2}
	hid.tail.film = none
	h = mustDecode(t, d, intraHeader(s, hid))
	if h.FilmGrain != (FilmGrain{}) {
		t.Errorf("%+v", h.FilmGrain)
	}
	// monochrome: no chroma_scaling_from_luma bit
	sm := baseSeq()
	sm.FilmGrainParamsPresent = true
	sm.Color.MonoChrome, sm.Color.NumPlanes = true, 1
	dm := newDec(t, sm)
	om := intraOpts{orderHint: 1}
	om.tail.quant = func(w *bw) { w.f(8, 10).f(1, 0).f(1, 0) }
	om.tail.lf = func(w *bw) { w.f(6, 3).f(6, 4).f(3, 0).f(1, 0) }
	om.tail.cdef = func(w *bw) { w.f(2, 0).f(2, 0).f(4, 9).f(2, 3) }
	om.tail.lr = func(w *bw) { w.f(2, 0) }
	om.tail.film = func(w *bw) {
		w.f(1, 1).f(16, 9)
		w.f(4, 1).f(8, 5).f(8, 9)
		w.f(2, 0).f(2, 0)
		w.f(2, 0).f(2, 0).f(1, 0).f(1, 0)
	}
	h = mustDecode(t, dm, intraHeader(sm, om))
	if h.FilmGrain.NumYPoints != 1 || h.FilmGrain.ChromaScalingFromLuma {
		t.Errorf("%+v", h.FilmGrain)
	}

	// limits
	for name, f := range map[string]func(*bw){
		"num_y_points":  func(w *bw) { w.f(1, 1).f(16, 1).f(4, 15) },
		"num_cb_points": func(w *bw) { w.f(1, 1).f(16, 1).f(4, 1).f(8, 1).f(8, 1).f(1, 0).f(4, 11) },
		"num_cr_points": func(w *bw) { w.f(1, 1).f(16, 1).f(4, 1).f(8, 1).f(8, 1).f(1, 0).f(4, 0).f(4, 11) },
	} {
		o.tail.film = f
		var le *LimitError
		if _, err := decodeHdr(newDec(t, s), intraHeader(s, o)); !errors.As(err, &le) || !errors.Is(err, ErrLimit) || le.What != name {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFilmGrainLoad(t *testing.T) {
	s := baseSeq()
	s.FilmGrainParamsPresent = true
	d := newDec(t, s)
	key := intraOpts{orderHint: 10}
	key.tail.film = grainFull(1234, false)
	mustDecode(t, d, intraHeader(s, key))
	o := inter13([7]uint64{})
	o.primary = PrimaryRefNone
	o.tail.film = func(w *bw) { w.f(1, 1).f(16, 777).f(1, 0).f(3, 5) } // update_grain 0, ref idx 5
	h := mustDecode(t, d, interHeader(s, o))
	if h.FilmGrain.GrainSeed != 777 || h.FilmGrain.NumYPoints != 2 || h.FilmGrain.CrOffset != 200 || !h.FilmGrain.ApplyGrain {
		t.Errorf("%+v", h.FilmGrain)
	}
	// update_grain 1 on an inter frame
	o.tail.film = grainFull(5, true)
	h = mustDecode(t, d, interHeader(s, o))
	if !h.FilmGrain.UpdateGrain || h.FilmGrain.GrainSeed != 5 || h.FilmGrain.NumCrPoints != 2 {
		t.Errorf("%+v", h.FilmGrain)
	}
	// unwritten slot
	d = newDec(t, s)
	hid := intraOpts{hidden: true, refresh: 0x01, orderHint: 5}
	hid.tail.film = none
	mustDecode(t, d, intraHeader(s, hid))
	o = inter13([7]uint64{})
	o.tail.film = func(w *bw) { w.f(1, 1).f(16, 777).f(1, 0).f(3, 5) }
	if _, err := decodeHdr(d, interHeader(s, o)); !errors.Is(err, ErrMissingReference) {
		t.Errorf("film grain from an unwritten slot: %v", err)
	}
}

func modelSeq() *SequenceHeader {
	s := baseSeq()
	s.TimingInfoPresent = true
	s.Timing = TimingInfo{NumUnitsInDisplayTick: 1, TimeScale: 30}
	s.DecoderModelInfoPresent = true
	s.DecoderModel = DecoderModelInfo{BufferDelayLengthMinus1: 4, NumUnitsInDecodingTick: 1, BufferRemovalTimeLengthMinus1: 6, FramePresentationTimeLengthMinus1: 5}
	s.OperatingPoints = []OperatingPoint{
		{Idc: 0x103, SeqLevelIdx: 5, DecoderModelPresent: true, DecoderBufferDelay: 3},
		{Idc: 0, SeqLevelIdx: 5},
		{Idc: 0x206, SeqLevelIdx: 5, DecoderModelPresent: true, DecoderBufferDelay: 4},
	}
	return s
}

func TestDecoderModelFields(t *testing.T) {
	s := modelSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 2}
	o.tpt = func(w *bw) { w.f(6, 21) }
	o.brt = func(w *bw) { w.f(1, 1).f(7, 33) } // only operating point 0 receives a time
	h := mustDecode(t, d, intraHeader(s, o))
	if h.FramePresentationTime != 21 || !h.BufferRemovalTimeFlag || !slices.Equal(h.BufferRemovalTimePresent, []bool{true, false, false}) ||
		!slices.Equal(h.BufferRemovalTime, []uint32{33, 0, 0}) {
		t.Errorf("%d %v %v", h.FramePresentationTime, h.BufferRemovalTimePresent, h.BufferRemovalTime)
	}
	// buffer_removal_time_present_flag 0
	o.brt = func(w *bw) { w.f(1, 0) }
	h = mustDecode(t, d, intraHeader(s, o))
	if h.BufferRemovalTimeFlag || h.BufferRemovalTimePresent != nil {
		t.Errorf("%+v", h.BufferRemovalTimePresent)
	}
	// operating point 2 (idc 0x206): temporal id 1, spatial id 1
	w := intraHeader(s, intraOpts{orderHint: 2, tpt: o.tpt, brt: func(w *bw) { w.f(1, 1).f(7, 8) }})
	nbits := w.len()
	ob := frameOBU(w.align().bytes())
	ob.ExtensionFlag, ob.TemporalID, ob.SpatialID = true, 1, 1
	d.OperatingPoint = 2
	res, err := d.Decode(ob)
	if err != nil || res.Dropped {
		t.Fatalf("%v", err)
	}
	f := res.Frame
	if !slices.Equal(f.BufferRemovalTimePresent, []bool{false, false, true}) || f.BufferRemovalTime[2] != 8 || int(f.HeaderBits) != nbits {
		t.Errorf("%v %v", f.BufferRemovalTimePresent, f.BufferRemovalTime)
	}
	// show_existing_frame carries temporal_point_info too
	d = newDec(t, s)
	hid := intraOpts{hidden: true, showable: true, refresh: 0xFF, orderHint: 5}
	hid.brt = func(w *bw) { w.f(1, 0) }
	mustDecode(t, d, intraHeader(s, hid))
	res, err = decodeHdr(d, showWriter(0).f(6, 40))
	if err != nil || res.Frame.FramePresentationTime != 40 {
		t.Errorf("show existing: %v", err)
	}
	// equal picture interval: no temporal_point_info
	s.Timing.EqualPictureInterval = true
	d = newDec(t, s)
	o.tpt = nil
	o.brt = func(w *bw) { w.f(1, 0) }
	h = mustDecode(t, d, intraHeader(s, o))
	if h.FramePresentationTime != 0 {
		t.Error("presentation time read")
	}
}

func tilesDec(t *testing.T) (*Decoder, *SequenceHeader, []byte) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.tiles = func(w *bw) {
		w.f(1, 1).f(1, 1).f(1, 1).f(1, 0)
		w.f(1, 1).f(1, 0)
		w.f(3, 5).f(2, 1)
	}
	return d, s, intraHeader(s, o).align().bytes()
}

func tgOBU(payload []byte) obu.OBU {
	return obu.OBU{Header: obu.Header{Type: obu.TypeTileGroup, HasSize: true}, Payload: payload}
}

func TestTileGroups(t *testing.T) {
	d, _, hdr := tilesDec(t)
	res, err := d.Decode(frameOBU(hdr))
	if err != nil || res.Frame.Tile.NumTiles() != 8 || res.Tiles != nil {
		t.Fatalf("%v", err)
	}
	// first group: tiles 0..2
	a := []byte{0x84, 2, 0, 'a', 'b', 'c', 0, 0, 'd', 'e', 'f', 'g', 'h'}
	res, err = d.Decode(tgOBU(a))
	if err != nil {
		t.Fatal(err)
	}
	tg := res.Tiles
	if !tg.StartAndEndPresent || tg.Start != 0 || tg.End != 2 || tg.LastOfFrame || len(tg.Tiles) != 3 ||
		tg.Tiles[0] != (TileData{0, 3, 3}) || tg.Tiles[1] != (TileData{1, 8, 1}) || tg.Tiles[2] != (TileData{2, 9, 4}) {
		t.Errorf("%+v", tg)
	}
	// a group that does not continue where the last stopped
	if _, err = d.Decode(tgOBU([]byte{0x96, 0, 0, 'x', 0, 0, 'y', 'z'})); !errors.Is(err, ErrSyntax) {
		t.Errorf("gap: %v", err)
	}
	b := []byte{0xBE, 0, 0, 1, 0, 0, 2, 0, 0, 3, 0, 0, 4, 5, 6}
	res, err = d.Decode(tgOBU(b))
	if err != nil {
		t.Fatal(err)
	}
	tg = res.Tiles
	if tg.Start != 3 || tg.End != 7 || !tg.LastOfFrame || len(tg.Tiles) != 5 || tg.Tiles[4] != (TileData{7, 13, 2}) || tg.Tiles[0] != (TileData{3, 3, 1}) {
		t.Errorf("%+v", tg)
	}
	if _, err = d.Decode(tgOBU([]byte{0})); !errors.Is(err, ErrSyntax) {
		t.Errorf("tile group after the last tile: %v", err)
	}

	cases := []struct {
		name string
		p    []byte
		want error
	}{
		{"start after end", []byte{0xD4, 0, 0, 1}, ErrSyntax},
		{"gap at start", []byte{0x96, 0, 0, 1, 2}, ErrSyntax},
		{"size over payload", []byte{0x82, 9, 0, 1, 2}, ErrTruncated},
		{"size field cut", []byte{0x82, 1}, ErrTruncated},
		{"no size field", []byte{0x82}, ErrTruncated},
		{"empty payload", nil, ErrTruncated},
	}
	for _, c := range cases {
		d, _, hdr := tilesDec(t)
		if _, err := d.Decode(frameOBU(hdr)); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Decode(tgOBU(c.p)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// an empty last tile is representable
	d, _, hdr = tilesDec(t)
	if _, err = d.Decode(frameOBU(hdr)); err != nil {
		t.Fatal(err)
	}
	res, err = d.Decode(tgOBU([]byte{0x82, 0, 0, 'x'}))
	if err != nil || len(res.Tiles.Tiles) != 2 || res.Tiles.Tiles[1].Size != 0 || res.Tiles.Tiles[0].Size != 1 {
		t.Errorf("%v %+v", err, res.Tiles)
	}
}

func TestFrameOBUWithTiles(t *testing.T) {
	d, _, hdr := tilesDec(t)
	p := append([]byte{}, hdr...)
	p = append(p, 0) // start_and_end_present_flag 0, padded
	for i := 0; i < 7; i++ {
		p = append(p, 0, 0, byte('a'+i))
	}
	p = append(p, 'x', 'y', 'z')
	o := frameOBU(p)
	o.Type = obu.TypeFrame
	res, err := d.Decode(o)
	if err != nil {
		t.Fatal(err)
	}
	hb := len(hdr)
	tg := res.Tiles
	if tg.StartAndEndPresent || tg.Start != 0 || tg.End != 7 || !tg.LastOfFrame || len(tg.Tiles) != 8 ||
		tg.Tiles[0] != (TileData{0, hb + 3, 1}) || tg.Tiles[7] != (TileData{7, hb + 1 + 21, 3}) || res.Frame.HeaderBytes != hb {
		t.Errorf("%+v", tg)
	}
	// the next OBU_FRAME starts a new frame
	if _, err = d.Decode(o); err != nil {
		t.Errorf("second frame: %v", err)
	}
}

func TestDecoderHeaderStates(t *testing.T) {
	d, s, hdr := tilesDec(t)
	if _, err := d.Decode(tgOBU([]byte{0})); !errors.Is(err, ErrSyntax) {
		t.Errorf("tile group before a header: %v", err)
	}
	res, err := d.Decode(frameOBU(hdr))
	if err != nil || res.FrameCopy {
		t.Fatal(err)
	}
	first := res.Frame
	// a repeated header is a copy
	for _, ty := range []obu.Type{obu.TypeFrameHeader, obu.TypeRedundantFrameHeader} {
		o := frameOBU([]byte{0xFF})
		o.Type = ty
		res, err = d.Decode(o)
		if err != nil || !res.FrameCopy || res.Frame != first {
			t.Errorf("copy: %v %+v", err, res)
		}
	}
	// but not an OBU_FRAME
	o := frameOBU(hdr)
	o.Type = obu.TypeFrame
	if _, err = d.Decode(o); !errors.Is(err, ErrSyntax) {
		t.Errorf("OBU_FRAME after a header: %v", err)
	}
	// a temporal delimiter ends the frame
	td := frameOBU(nil)
	td.Type = obu.TypeTemporalDelimiter
	if _, err = d.Decode(td); err != nil {
		t.Fatal(err)
	}
	res, err = d.Decode(frameOBU(hdr))
	if err != nil || res.FrameCopy || res.Frame == first {
		t.Errorf("after a temporal delimiter: %v", err)
	}
	// a redundant header without any header
	fresh := newDec(t, s)
	o = frameOBU([]byte{0})
	o.Type = obu.TypeRedundantFrameHeader
	if _, err = fresh.Decode(o); err == nil {
		t.Error("redundant header with no frame header")
	}
}

// TestFrameHeaderPrefixes cuts valid headers at every length: each strict
// prefix must be refused with a typed error, never a panic or a success.
func TestFrameHeaderPrefixes(t *testing.T) {
	s := baseSeq()
	s.FilmGrainParamsPresent = true
	type variant struct {
		name string
		w    func(t *testing.T) (*Decoder, *bw)
	}
	key := func(mod func(*intraOpts)) func(t *testing.T) (*Decoder, *bw) {
		return func(t *testing.T) (*Decoder, *bw) {
			o := intraOpts{orderHint: 3}
			o.tail.film = grainFull(1, false)
			if mod != nil {
				mod(&o)
			}
			return newDec(t, s), intraHeader(s, o)
		}
	}
	inter := func(mod func(*interOpts)) func(t *testing.T) (*Decoder, *bw) {
		return func(t *testing.T) (*Decoder, *bw) {
			o := inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
			o.tail.film = grainFull(2, true)
			o.tail.gm = func(w *bw) {
				w.f(1, 1).f(1, 1).f(1, 1)
				for i := 0; i < 4; i++ {
					w.f(1, 0).f(3, 0)
				}
				for i := 2; i < 8; i++ {
					w.f(1, 0)
				}
			}
			o.tail.inter = func(w *bw) { w.f(1, 1).f(1, 1).f(1, 0) }
			if mod != nil {
				mod(&o)
			}
			return refsDec(t, s), interHeader(s, o)
		}
	}
	vs := []variant{
		{"key", key(nil)},
		{"key superres render", key(func(o *intraOpts) { o.render, o.rw, o.rh = true, 100, 50 })},
		{"key seg", key(func(o *intraOpts) {
			o.tail.seg = func(w *bw) {
				w.f(1, 1)
				for i := 0; i < 8; i++ {
					for j := 0; j < 8; j++ {
						if j == 0 {
							w.f(1, 1).su(9, 5)
						} else {
							w.f(1, 0)
						}
					}
				}
			}
		})},
		{"key tiles", key(func(o *intraOpts) {
			o.tail.tiles = func(w *bw) {
				w.f(1, 1).f(1, 1).f(1, 1).f(1, 0)
				w.f(1, 1).f(1, 0)
				w.f(3, 5).f(2, 1)
			}
		})},
		{"inter", inter(nil)},
		{"inter short", inter(func(o *interOpts) { o.short, o.last, o.gold = true, 0, 3 })},
		{"inter errres", inter(func(o *interOpts) {
			o.errRes = true
			o.tail.inter = func(w *bw) { w.f(1, 1).f(1, 1) }
			o.refHints = []uint64{11, 12, 8, 14, 10, 10, 10, 10}
		})},
		{"inter size override", inter(func(o *interOpts) { o.override, o.foundRef, o.w, o.h = true, -1, 399, 199 })},
	}
	for _, v := range vs {
		dFull, w := v.w(t)
		full := w.align().bytes()
		if _, err := dFull.Decode(frameOBU(full)); err != nil {
			t.Errorf("%s: full header: %v", v.name, err)
			continue
		}
		for n := 0; n < len(full); n++ {
			d, _ := v.w(t)
			_, err := d.Decode(frameOBU(full[:n]))
			if err == nil {
				t.Errorf("%s: prefix of %d/%d bytes accepted", v.name, n, len(full))
			} else if !errors.Is(err, ErrTruncated) {
				t.Errorf("%s: prefix %d/%d: %v", v.name, n, len(full), err)
			}
		}
	}
}
