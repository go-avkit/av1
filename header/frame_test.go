package header

import (
	"errors"
	"reflect"
	"testing"

	"github.com/go-avkit/av1/obu"
)

func mustDecode(t *testing.T, d *Decoder, w *bw) *FrameHeader {
	t.Helper()
	n := w.len()
	res, err := decodeHdr(d, w)
	if err != nil {
		t.Fatal(err)
	}
	if res.Frame == nil {
		t.Fatal("no frame header")
	}
	if int(res.Frame.HeaderBits) != n {
		t.Fatalf("HeaderBits %d, wrote %d", res.Frame.HeaderBits, n)
	}
	if res.Frame.HeaderBytes != (n+7)/8 {
		t.Fatalf("HeaderBytes %d, wrote %d bits", res.Frame.HeaderBytes, n)
	}
	return res.Frame
}

func TestKeyFrameDefaults(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	h := mustDecode(t, d, intraHeader(s, intraOpts{orderHint: 10}))
	if h.FrameType != KeyFrame || !h.FrameIsIntra || !h.ShowFrame || h.ShowableFrame || !h.ErrorResilientMode ||
		h.ShowExistingFrame || h.DisableCdfUpdate || h.AllowScreenContentTools || !h.ForceIntegerMV || h.AllowIntrabc {
		t.Errorf("flags: %+v", h)
	}
	if h.OrderHint != 10 || h.PrimaryRefFrame != PrimaryRefNone || h.RefreshFrameFlags != 0xFF {
		t.Errorf("order/primary/refresh: %d %d %x", h.OrderHint, h.PrimaryRefFrame, h.RefreshFrameFlags)
	}
	if h.FrameWidth != 640 || h.FrameHeight != 360 || h.UpscaledWidth != 640 || h.RenderWidth != 640 || h.RenderHeight != 360 ||
		h.MiCols != 160 || h.MiRows != 90 || h.UseSuperres || h.SuperresDenom != SuperresNum {
		t.Errorf("size: %+v", h)
	}
	wantTile := TileInfo{Uniform: true, Cols: 1, Rows: 1, MiColStarts: []int{0, 160}, MiRowStarts: []int{0, 90}}
	if !reflect.DeepEqual(h.Tile, wantTile) {
		t.Errorf("tile: %+v", h.Tile)
	}
	if h.Quant != (Quant{BaseQIdx: 100}) {
		t.Errorf("quant: %+v", h.Quant)
	}
	if h.Seg.Enabled || h.DeltaQ.Present || h.DeltaLF.Present || h.CodedLossless || h.AllLossless {
		t.Errorf("seg/dq/lossless: %+v", h)
	}
	if h.LF.Level != [4]int{10, 12, 5, 6} || h.LF.Sharpness != 3 || !h.LF.DeltaEnabled || h.LF.DeltaUpdate ||
		h.LF.RefDeltas != [8]int{1, 0, 0, 0, -1, 0, -1, -1} || h.LF.ModeDeltas != [2]int{} {
		t.Errorf("lf: %+v", h.LF)
	}
	wantCdef := CDEF{Damping: 4, Bits: 1, YPriStrength: [8]int{4, 6}, YSecStrength: [8]int{4, 2}, UVPriStrength: [8]int{5, 7}, UVSecStrength: [8]int{1, 0}}
	if h.Cdef != wantCdef {
		t.Errorf("cdef: %+v", h.Cdef)
	}
	wantLr := LR{Type: [3]uint8{RestoreSwitchable, RestoreWiener, RestoreSgrproj}, UsesLr: true, UsesChromaLr: true,
		UnitShift: 2, UVShift: 1, LoopRestorationSize: [3]int{256, 128, 128}}
	if h.Lr != wantLr {
		t.Errorf("lr: %+v", h.Lr)
	}
	if h.TxMode != TxModeSelect || h.ReferenceSelect || h.SkipModeAllowed || h.ReducedTxSet || h.AllowWarpedMotion {
		t.Errorf("tx: %+v", h)
	}
	if h.GM != identityGM() || h.FilmGrain != (FilmGrain{}) {
		t.Errorf("gm/film")
	}
	for i := range h.OrderHints {
		if h.OrderHints[i] != 0 || h.RefFrameSignBias[i] {
			t.Errorf("order hints not zero")
		}
	}
	// A shown key frame resets the references and fills every slot.
	for i := range d.refs {
		r := d.refs[i]
		if !r.written || !r.valid || r.orderHint != 10 || r.frameW != 640 || r.miCols != 160 || r.bitDepth != 8 || r.subX != 1 {
			t.Errorf("slot %d: %+v", i, r)
		}
	}
}

func TestIntraFrameVariants(t *testing.T) {
	s := baseSeq()
	s.EnableSuperres = true
	d := newDec(t, s)
	// frame_size_override with superres and a render size
	h := mustDecode(t, d, intraHeader(s, intraOpts{orderHint: 3, override: true, w: 479, h: 269, superres: 16, render: true, rw: 99, rh: 49}))
	if h.UpscaledWidth != 480 || h.FrameHeight != 270 || !h.UseSuperres || h.SuperresDenom != 16 ||
		h.FrameWidth != (480*8+8)/16 || h.MiCols != 2*((240+7)>>3) || h.MiRows != 2*((270+7)>>3) ||
		h.RenderWidth != 100 || h.RenderHeight != 50 || !h.RenderAndFrameSizeDifferent || !h.FrameSizeOverrideFlag {
		t.Errorf("size: %+v", h)
	}
	if h.CodedLossless || h.AllLossless {
		t.Error("lossless")
	}
	// hidden key frame: refresh flags are read, showable_frame is read
	hidden := intraOpts{frameType: 0, hidden: true, showable: true, orderHint: 4, refresh: 0x05}
	h = mustDecode(t, d, intraHeader(s, hidden))
	if h.ShowFrame || !h.ShowableFrame || h.RefreshFrameFlags != 5 || h.ErrorResilientMode {
		t.Errorf("hidden key: %+v", h)
	}
	// slots 0 and 2 now hold the hidden key frame, others the first frame
	if d.refs[0].orderHint != 4 || d.refs[2].orderHint != 4 || d.refs[1].orderHint != 3 || !d.refs[0].showable {
		t.Errorf("refs: %d %d %d", d.refs[0].orderHint, d.refs[2].orderHint, d.refs[1].orderHint)
	}
	// intra-only with error resilience: ref_order_hint[] is signalled and
	// replaces the hint of every slot that disagrees (Annex C)
	hints := []uint64{4, 3, 4, 9, 3, 3, 3, 3}
	io := intraOpts{frameType: 2, errRes: true, orderHint: 5, refresh: 0x10, refHints: hints}
	h = mustDecode(t, d, intraHeader(s, io))
	if h.FrameType != IntraOnlyFrame || !h.FrameIsIntra || !h.ErrorResilientMode || !h.RefOrderHintsPresent || h.RefreshFrameFlags != 0x10 {
		t.Errorf("intra only: %+v", h)
	}
	for i := range hints {
		if h.RefOrderHintRead[i] != uint32(hints[i]) {
			t.Errorf("ref_order_hint[%d]=%d", i, h.RefOrderHintRead[i])
		}
	}
	if d.refs[3].orderHint != 9 || d.refs[3].valid {
		t.Errorf("slot 3 not invalidated: %+v", d.refs[3])
	}
	if !d.refs[1].valid || d.refs[4].orderHint != 5 {
		t.Errorf("slot 1/4: %+v %+v", d.refs[1], d.refs[4])
	}
	// intra-only with every slot refreshed: no ref_order_hint
	io = intraOpts{frameType: 2, errRes: true, orderHint: 6, refresh: 0xFF}
	h = mustDecode(t, d, intraHeader(s, io))
	if h.RefOrderHintsPresent {
		t.Error("ref_order_hint present with refresh_frame_flags = 0xFF")
	}
	// disable_cdf_update implies disable_frame_end_update_cdf without a bit
	h = mustDecode(t, d, intraHeader(s, intraOpts{frameType: 2, orderHint: 7, refresh: 1, disableCdf: true}))
	if !h.DisableCdfUpdate || !h.DisableFrameEndUpdateCdf {
		t.Errorf("disable cdf: %+v", h)
	}
}

func TestReducedStillPicture(t *testing.T) {
	s := mustSeq(t, seqVariants()["reduced still"])
	d := &Decoder{}
	d.seq = s
	// frame_size_override_flag and the order hint are absent;
	// disable_frame_end_update_cdf is implied.
	w2 := &bw{}
	w2.f(1, 0) // disable_cdf_update
	w2.f(1, 1) // allow_screen_content_tools
	w2.f(1, 0) // force_integer_mv: seq select -> read, then forced 1 (intra)
	w2.f(1, 0) // render_and_frame_size_different
	w2.f(1, 1) // allow_intrabc
	// intrabc: no lf/cdef/lr; tile info follows
	// 256x100, sb64: sbCols 4, sbRows 2 -> uniform, cols inc (max 2): 0, rows inc (max 1): 0
	w2.f(1, 1).f(1, 0).f(1, 0)
	quantDefault(w2)
	segOff(w2)
	dqOff(w2)
	// delta_q_present was 0, so no delta_lf; lf/cdef/lr skipped by intrabc
	// tx mode
	w2.f(1, 1)
	w2.f(1, 0) // reduced_tx_set
	res, err := d.Decode(obu.OBU{Header: obu.Header{Type: obu.TypeFrameHeader, HasSize: true}, Payload: w2.align().bytes()})
	if err != nil {
		t.Fatal(err)
	}
	h := res.Frame
	if h.FrameType != KeyFrame || !h.ShowFrame || !h.AllowScreenContentTools || !h.ForceIntegerMV || !h.AllowIntrabc ||
		!h.DisableFrameEndUpdateCdf || h.FrameWidth != 256 || h.FrameHeight != 100 || h.RefreshFrameFlags != 0xFF ||
		h.LF.Level != [4]int{} || h.Cdef.Bits != 0 || h.Cdef.Damping != 3 || h.Lr.UsesLr || h.TxMode != TxModeSelect {
		t.Errorf("%+v", h)
	}
	if h.LF.RefDeltas != defaultLFRefDeltas() || h.LF.ModeDeltas != [2]int{} || !h.LF.DeltaEnabled {
		t.Errorf("lf defaults: %+v", h.LF)
	}
}

func TestScreenContentFrame(t *testing.T) {
	s := baseSeq()
	s.SeqForceScreenContentTools = SelectScreenContentTools
	s.SeqForceIntegerMV = SelectIntegerMV
	d := newDec(t, s)
	w := &bw{}
	w.f(1, 0).f(2, 0).f(1, 1) // show_existing, key, shown
	w.f(1, 0)                 // disable_cdf_update
	w.f(1, 1)                 // allow_screen_content_tools
	w.f(1, 0)                 // force_integer_mv (read, then forced to 1 by the intra frame)
	w.f(1, 0).f(7, 1)         // size override, order hint
	w.f(1, 0)                 // render size
	w.f(1, 1)                 // allow_intrabc
	w.f(1, 0)                 // disable_frame_end_update_cdf
	tileSingle(w)
	quantDefault(w)
	segOff(w)
	dqOff(w)
	// intrabc: loop filter, cdef and lr are not coded
	txDefault(w)
	zeroBit(w)
	h := mustDecode(t, d, w)
	if !h.AllowIntrabc || !h.ForceIntegerMV || h.LF.Level != [4]int{} || h.Cdef.Damping != 3 || h.Lr.UsesLr {
		t.Errorf("%+v", h)
	}
	// With intrabc the delta_lf is not coded even when delta_q is present.
	w = &bw{}
	w.f(1, 0).f(2, 0).f(1, 1).f(1, 0).f(1, 1).f(1, 1) // ... force_integer_mv = 1 read
	w.f(1, 0).f(7, 2).f(1, 0).f(1, 1).f(1, 0)
	tileSingle(w)
	quantDefault(w)
	segOff(w)
	w.f(1, 1).f(2, 3) // delta_q_present, res
	txDefault(w)
	zeroBit(w)
	h = mustDecode(t, d, w)
	if !h.DeltaQ.Present || h.DeltaQ.Res != 3 || h.DeltaLF.Present || !h.ForceIntegerMV {
		t.Errorf("%+v", h)
	}
	// Screen content tools without intrabc when superres changes the width.
	s2 := baseSeq()
	s2.SeqForceScreenContentTools = 1
	s2.EnableSuperres = true
	d = newDec(t, s2)
	w = &bw{}
	w.f(1, 0).f(2, 0).f(1, 1).f(1, 0)
	w.f(1, 0)         // force_integer_mv (screen content tools are forced on)
	w.f(1, 0).f(7, 2) // override 0, hint 2
	w.f(1, 1).f(3, 2) // use_superres, denom 11
	w.f(1, 0)         // render
	// UpscaledWidth != FrameWidth: allow_intrabc is not coded
	w.f(1, 0) // disable_frame_end_update_cdf
	tileSingle(w)
	quantDefault(w)
	segOff(w)
	dqOff(w)
	lfDefault(w)
	cdefDefault(w)
	lrDefault(w)
	txDefault(w)
	zeroBit(w)
	h = mustDecode(t, d, w)
	if h.AllowIntrabc || !h.AllowScreenContentTools || h.FrameWidth == h.UpscaledWidth || h.SuperresDenom != 11 {
		t.Errorf("%+v", h)
	}
}

func TestTileInfoUniform(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.tiles = func(w *bw) {
		w.f(1, 1).f(1, 1).f(1, 1).f(1, 0) // cols_log2 = 2
		w.f(1, 1).f(1, 0)                 // rows_log2 = 1
		w.f(3, 5).f(2, 1)                 // context_update_tile_id, tile_size_bytes_minus_1
	}
	h := mustDecode(t, d, intraHeader(s, o))
	want := TileInfo{Uniform: true, Cols: 4, Rows: 2, ColsLog2: 2, RowsLog2: 1,
		MiColStarts: []int{0, 48, 96, 144, 160}, MiRowStarts: []int{0, 48, 90}, ContextUpdateTileID: 5, TileSizeBytes: 2}
	if !reflect.DeepEqual(h.Tile, want) {
		t.Errorf("%+v", h.Tile)
	}
	if h.Tile.NumTiles() != 8 {
		t.Error("NumTiles")
	}
	// Maximum increments stop without a terminating zero bit.
	o.tail.tiles = func(w *bw) {
		w.f(1, 1).f(4, 0b1111) // cols_log2 reaches its maximum 4: no zero
		w.f(3, 0b111)          // rows_log2 reaches 3
		w.f(7, 50).f(2, 0)
	}
	h = mustDecode(t, d, intraHeader(s, o))
	if h.Tile.ColsLog2 != 4 || h.Tile.RowsLog2 != 3 || h.Tile.Cols != 10 || h.Tile.Rows != 6 || h.Tile.ContextUpdateTileID != 50 || h.Tile.TileSizeBytes != 1 {
		t.Errorf("%+v", h.Tile)
	}
}

func TestTileInfoNonUniform(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.tiles = func(w *bw) {
		w.f(1, 0)
		w.ns(10, 3).ns(6, 5) // widths 4 and 6
		w.ns(6, 1).ns(4, 3)  // heights 2 and 4
		w.f(2, 2).f(2, 3)
	}
	h := mustDecode(t, d, intraHeader(s, o))
	want := TileInfo{Cols: 2, Rows: 2, ColsLog2: 1, RowsLog2: 1,
		MiColStarts: []int{0, 64, 160}, MiRowStarts: []int{0, 32, 90}, ContextUpdateTileID: 2, TileSizeBytes: 4}
	if !reflect.DeepEqual(h.Tile, want) {
		t.Errorf("%+v", h.Tile)
	}
}

func TestTileInfoRefusals(t *testing.T) {
	check := func(name string, s *SequenceHeader, lim Limits, fn func(*bw), want string, wantErr error) {
		t.Helper()
		d := newDec(t, s)
		d.Limits = lim
		o := intraOpts{orderHint: 1}
		o.tail.tiles = fn
		_, err := decodeHdr(d, intraHeader(s, o))
		var le *LimitError
		switch {
		case want != "":
			if !errors.As(err, &le) || le.What != want {
				t.Errorf("%s: %v", name, err)
			}
		default:
			if !errors.Is(err, wantErr) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	// 3 tile columns, 2 bits of log2: context_update_tile_id 3 is outside
	check("context_update_tile_id", baseSeq(), Limits{}, func(w *bw) {
		w.f(1, 0).ns(10, 2).ns(7, 2).ns(4, 3).ns(6, 5).f(2, 3).f(2, 0)
	}, "", ErrSyntax)
	// the same value is fine with 4 tile columns
	check("context_update_tile_id ok", baseSeq(), Limits{}, func(w *bw) {
		w.f(1, 0).ns(10, 2).ns(7, 2).ns(4, 1).ns(2, 1).ns(6, 5).f(2, 3).f(2, 0)
	}, "", nil)

	big := baseSeq()
	big.FrameWidthBitsMinus1, big.FrameHeightBitsMinus1 = 11, 11
	big.MaxFrameWidthMinus1, big.MaxFrameHeightMinus1 = 4095, 4095
	// 64 columns of one superblock, then 64 rows of one superblock: 4096 tiles
	manyTiles := func(w *bw) {
		w.f(1, 0)
		for i := 0; i < 64; i++ {
			w.ns(uint32(min(64-i, 64)), 0)
		}
		for i := 0; i < 64; i++ {
			w.ns(uint32(64-i), 0)
		}
		w.f(12, 0).f(2, 0)
	}
	check("64 columns", big, Limits{}, manyTiles, "tile columns", nil)
	check("4096 tiles", big, Limits{MaxTileCols: 64}, manyTiles, "tiles", nil)
	check("4096 tiles ok", big, Limits{MaxTileCols: 64, MaxTiles: 4096}, manyTiles, "", nil)
	// more than 64 columns in the syntax itself
	wide := baseSeq()
	wide.FrameWidthBitsMinus1, wide.MaxFrameWidthMinus1 = 13, 8191
	check("65 columns", wide, Limits{}, func(w *bw) {
		w.f(1, 0)
		for i := 0; i < 70; i++ {
			w.ns(64, 0)
		}
	}, "tile columns", nil)
	// more than 64 rows
	tall := baseSeq()
	tall.FrameHeightBitsMinus1, tall.MaxFrameHeightMinus1 = 13, 8191
	check("65 rows", tall, Limits{}, func(w *bw) {
		w.f(1, 0).ns(10, 9) // one column of 10 superblocks
		for i := 0; i < 70; i++ {
			w.f(8, 0)
		}
	}, "tile rows", nil)
}
