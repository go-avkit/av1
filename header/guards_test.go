package header

import (
	"errors"
	"reflect"
	"testing"

	"github.com/go-avkit/av1/internal/bits"
	"github.com/go-avkit/av1/obu"
)

// noPanic runs f and reports a panic as a plain failure naming the case: a
// removed bounds guard would otherwise only crash the test binary, which says
// nothing about what the guard was for.
func noPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: the code crashed instead of refusing: %v", name, r)
		}
	}()
	f()
}

func typedOBU(ty obu.Type, p []byte) obu.OBU {
	o := frameOBU(p)
	o.Type = ty
	return o
}

func TestDecoderStateGuards(t *testing.T) {
	s := baseSeq()
	noPanic(t, "no sequence header", func() {
		_, err := (&Decoder{}).Decode(frameOBU([]byte{0}))
		isErr(t, "no sequence header", err, ErrNoSequenceHeader)
	})
	for _, op := range []int{-1, 1} {
		noPanic(t, "operating point", func() {
			d := newDec(t, s)
			d.OperatingPoint = op
			_, err := d.Decode(frameOBU([]byte{0}))
			isErr(t, "operating point out of range", err, ErrSyntax)
		})
	}
	noPanic(t, "tile group without a header", func() {
		_, err := newDec(t, s).Decode(tgOBU([]byte{0}))
		isErr(t, "tile group before any header", err, ErrSyntax)
	})
	noPanic(t, "tile group after the last tile", func() {
		d := newDec(t, s)
		mustDecode(t, d, intraHeader(s, intraOpts{orderHint: 1}))
		_, err := d.Decode(tgOBU([]byte{0xAA}))
		isErr(t, "tile group after the frame is complete", err, ErrSyntax)
	})
	noPanic(t, "show_existing_frame in OBU_FRAME", func() {
		d := newDec(t, s)
		mustDecode(t, d, intraHeader(s, intraOpts{hidden: true, showable: true, refresh: 0x01, orderHint: 5}))
		_, err := d.Decode(typedOBU(obu.TypeFrame, showWriter(0).align().bytes()))
		isErr(t, "show_existing_frame in OBU_FRAME", err, ErrSyntax)
	})
}

func TestTileGroupGuards(t *testing.T) {
	cases := []struct {
		name string
		p    []byte
		want error
	}{
		{"size over payload", []byte{0x82, 9, 0, 1, 2}, ErrTruncated},
		{"size field cut", []byte{0x82, 1}, ErrTruncated},
		{"no size field", []byte{0x82}, ErrTruncated},
		{"empty payload", nil, ErrTruncated},
	}
	for _, c := range cases {
		noPanic(t, c.name, func() {
			d, _, hdr := tilesDec(t)
			if _, err := d.Decode(frameOBU(hdr)); err != nil {
				t.Fatal(err)
			}
			_, err := d.Decode(tgOBU(c.p))
			isErr(t, c.name, err, c.want)
		})
	}
	// OBU_FRAME carrying a tile group that overruns the payload
	noPanic(t, "OBU_FRAME tile group", func() {
		d, _, hdr := tilesDec(t)
		p := append(append([]byte{}, hdr...), 0, 9, 0, 1)
		_, err := d.Decode(typedOBU(obu.TypeFrame, p))
		isErr(t, "OBU_FRAME with a bad tile group", err, ErrTruncated)
	})
}

// threeTiles returns a decoder after a header with three tile columns
// (4, 3 and 3 superblocks wide) and one tile row.
func threeTiles(t *testing.T) *Decoder {
	t.Helper()
	s := baseSeq()
	d := newDec(t, s)
	o := intraOpts{orderHint: 1}
	o.tail.tiles = func(w *bw) {
		w.f(1, 0).ns(10, 3).ns(6, 2).ns(3, 2).ns(6, 5)
		w.f(2, 0).f(2, 0) // context_update_tile_id, tile_size_bytes_minus_1
	}
	res, err := d.Decode(frameOBU(intraHeader(s, o).align().bytes()))
	if err != nil || res.Frame.Tile.Cols != 3 || res.Frame.Tile.Rows != 1 || res.Frame.Tile.TileSizeBytes != 1 {
		t.Fatalf("three tiles: %v %+v", err, res.Frame)
	}
	return d
}

func TestTileGroupRangeGuards(t *testing.T) {
	// tile_end beyond the last tile (2 bits can say 3, there are 3 tiles)
	d := threeTiles(t)
	_, err := d.Decode(tgOBU([]byte{0x98, 0, 'a', 0, 'b', 0, 'c', 'd'}))
	isErr(t, "tg_end >= tiles", err, ErrSyntax)

	// tg_start after tg_end, with tg_start where the last group stopped
	d = threeTiles(t)
	res, err := d.Decode(tgOBU([]byte{0x88, 0, 'a', 'b'}))
	if err != nil || res.Tiles.End != 1 || res.Tiles.LastOfFrame {
		t.Fatalf("first group: %v %+v", err, res.Tiles)
	}
	_, err = d.Decode(tgOBU([]byte{0xC8, 'x'}))
	isErr(t, "tg_start > tg_end", err, ErrSyntax)
}

func TestShowExistingKeyFrameReloadsState(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	mustDecode(t, d, intraHeader(s, intraOpts{hidden: true, showable: true, refresh: 0xFF, orderHint: 5}))
	d.orderHints[LastFrame] = 99 // stale state the load process must replace
	d.refs[7].orderHint = 77
	if _, err := decodeHdr(d, showWriter(3)); err != nil {
		t.Fatal(err)
	}
	if d.orderHints[LastFrame] != d.refs[3].savedOrderHints[LastFrame] || d.orderHints[LastFrame] == 99 {
		t.Errorf("order hints not reloaded: %v", d.orderHints)
	}
	for i := range d.refs {
		if !reflect.DeepEqual(d.refs[i], d.refs[3]) {
			t.Errorf("slot %d differs from the shown slot after the refresh", i)
		}
	}
}

func TestShowExistingTruncatedIsTruncated(t *testing.T) {
	s := baseSeq()
	s.FrameIDNumbersPresent = true
	s.DeltaFrameIDLengthMinus2 = 5
	s.AdditionalFrameIDLengthMinus1 = 2
	// show_existing_frame = 1, slot 0, then a 10-bit display_frame_id that is
	// cut: the truncation, not the empty slot, is what to report.
	_, err := newDec(t, s).Decode(frameOBU([]byte{0x80}))
	isErr(t, "truncated show_existing_frame", err, ErrTruncated)
}

func TestTruncatedRefOrderHints(t *testing.T) {
	s := baseSeq()
	o := inter13([7]uint64{})
	o.errRes = true
	o.refHints = []uint64{11, 12, 8, 14, 10, 10, 10, 10}
	full := interHeader(s, o).align().bytes()
	// 40 bits end inside ref_order_hint[]; no slot was ever written, so a
	// parse that went on would report a missing reference instead.
	_, err := newDec(t, s).Decode(frameOBU(full[:5]))
	isErr(t, "cut ref_order_hint", err, ErrTruncated)
}

func TestInterFrameSizeLimit(t *testing.T) {
	s := baseSeq()
	d := refsDec(t, s)
	o := inter13([7]uint64{})
	o.errRes = true
	o.override = true
	o.w, o.h = 999, 99 // 1000 wide, above the 640 of the sequence header
	o.refHints = []uint64{11, 12, 8, 14, 10, 10, 10, 10}
	_, err := decodeHdr(d, interHeader(s, o))
	isErr(t, "explicit size over the maximum", err, ErrLimit)
}

func TestPictureLimitsOfTheDecoder(t *testing.T) {
	s := baseSeq()
	d := newDec(t, s)
	d.Limits = Limits{MaxPicSize: 1000}
	_, err := decodeHdr(d, intraHeader(s, intraOpts{orderHint: 1}))
	isErr(t, "640x360 over a 1000 sample budget", err, ErrLimit)
}

func TestExplicitSizeInterFrame(t *testing.T) {
	s := baseSeq()
	noPanic(t, "explicit size", func() {
		d := refsDec(t, s)
		o := inter13([7]uint64{0, 1, 2, 3, 0, 1, 2})
		o.override, o.foundRef, o.w, o.h = true, -1, 399, 199
		h := mustDecode(t, d, interHeader(s, o))
		if h.FoundRef || h.UpscaledWidth != 400 || h.FrameHeight != 200 {
			t.Errorf("%+v", h)
		}
	})
}

func TestFilmGrainPointLimitsDoNotPanic(t *testing.T) {
	s := baseSeq()
	s.FilmGrainParamsPresent = true
	for name, f := range map[string]func(*bw){
		"num_y_points":  func(w *bw) { w.f(1, 1).f(16, 1).f(4, 15).f(8, 0).f(8, 0).f(8, 0).f(8, 0) },
		"num_cb_points": func(w *bw) { w.f(1, 1).f(16, 1).f(4, 1).f(8, 1).f(8, 1).f(1, 0).f(4, 11).f(8, 0).f(8, 0) },
		"num_cr_points": func(w *bw) { w.f(1, 1).f(16, 1).f(4, 1).f(8, 1).f(8, 1).f(1, 0).f(4, 0).f(4, 11).f(8, 0).f(8, 0) },
	} {
		noPanic(t, name, func() {
			o := intraOpts{orderHint: 1}
			o.tail.film = f
			var le *LimitError
			_, err := decodeHdr(newDec(t, s), intraHeader(s, o))
			if !errors.As(err, &le) || le.What != name {
				t.Errorf("%s: %v", name, err)
			}
		})
	}
}

func TestFilmGrainRefIdxTruncated(t *testing.T) {
	s := baseSeq()
	s.FilmGrainParamsPresent = true
	// 4 padding bits, apply_grain, grain_seed, update_grain = 0, and then a
	// 3-bit film_grain_params_ref_idx of which the stream holds 2 bits.
	w := (&bw{}).f(4, 0).f(1, 1).f(16, 777).f(1, 0)
	r := bits.New(w.bytes())
	r.F(4)
	p := &fparser{r: r, s: s, h: &FrameHeader{FrameType: InterFrame, ShowFrame: true}, refs: &[NumRefFrames]refState{}}
	isErr(t, "cut film_grain_params_ref_idx", p.filmGrainParams(), ErrTruncated)
}

func TestWideTileInfoGuards(t *testing.T) {
	wide := func(cols bool) *SequenceHeader {
		s := baseSeq()
		s.FrameWidthBitsMinus1, s.FrameHeightBitsMinus1 = 12, 12
		if cols {
			s.MaxFrameWidthMinus1, s.MaxFrameHeightMinus1 = 4999, 63 // 79 x 1 superblocks
		} else {
			s.MaxFrameWidthMinus1, s.MaxFrameHeightMinus1 = 63, 4999 // 1 x 79 superblocks
		}
		return s
	}
	// decode feeds the header; with cut, the payload ends where the tile
	// info ends, so the reader runs dry inside it.
	decode := func(s *SequenceHeader, tiles func(*bw), cut bool) error {
		d := newDec(t, s)
		d.Limits = Limits{MaxTileCols: 1000, MaxTiles: 1 << 20}
		o := intraOpts{orderHint: 1}
		end := 0
		o.tail.tiles = func(w *bw) { tiles(w); end = w.len() }
		data := intraHeader(s, o).align().bytes()
		if cut {
			data = data[:(end+7)/8]
		}
		_, err := d.Decode(frameOBU(data))
		return err
	}
	// ns(maxWidth) with value 0 for each of n one-superblock tiles
	run := func(n int, remaining int, w *bw) {
		for i := 0; i < n; i++ {
			w.ns(uint32(min(remaining-i, 64)), 0)
		}
	}
	var le *LimitError

	// 79 one-superblock columns: the 65th is above the 64 the spec allows
	err := decode(wide(true), func(w *bw) { w.f(1, 0); run(79, 79, w) }, false)
	if !errors.As(err, &le) || le.What != "tile columns" || le.Max != MaxTileColsSpec {
		t.Errorf("65th tile column: %v", err)
	}
	// the same with the stream ending after three columns: truncation wins
	err = decode(wide(true), func(w *bw) { w.f(1, 0); run(3, 79, w) }, true)
	isErr(t, "columns cut short", err, ErrTruncated)
	// and for the rows
	err = decode(wide(false), func(w *bw) { w.f(1, 0); run(3, 79, w) }, true)
	isErr(t, "rows cut short", err, ErrTruncated)
}

func TestSmallHelpers(t *testing.T) {
	// clip3 clamps at both ends
	for _, c := range [][4]int{{0, 10, 11, 10}, {0, 10, -1, 0}, {0, 10, 5, 5}, {0, 10, 10, 10}, {0, 10, 0, 0}} {
		if got := clip3(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("clip3(%d,%d,%d) = %d, want %d", c[0], c[1], c[2], got, c[3])
		}
	}
	// get_relative_dist (7.12.3): zero without order hints, a signed
	// distance modulo 2^OrderHintBits otherwise
	p := &fparser{s: &SequenceHeader{}}
	if got := p.relDist(5, 3); got != 0 {
		t.Errorf("relDist without order hints = %d", got)
	}
	p = &fparser{s: &SequenceHeader{EnableOrderHint: true, OrderHintBits: 7}}
	for _, c := range [][3]int{{5, 3, 2}, {3, 5, -2}, {0, 127, 1}, {127, 0, -1}} {
		if got := p.relDist(uint32(c[0]), uint32(c[1])); got != c[2] {
			t.Errorf("relDist(%d,%d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}

// TestDecodeSubexp covers the three branches of decode_subexp (5.9.28): the
// last bucket exactly at its boundary (numSyms == mk + 3*a), a bucket step,
// and an early exit.
func TestDecodeSubexp(t *testing.T) {
	cases := []struct {
		name    string
		numSyms int
		data    []byte
		want    int
		pos     uint64
	}{
		// ns(24): 4 bits 1000 = 8 >= 8 -> one more bit 1 -> 9
		{"boundary", 24, []byte{0x88}, 9, 5},
		// ns(10): 3 bits 001 = 1 < 6
		{"small alphabet", 10, []byte{0x20}, 1, 3},
		// one above the boundary: more_bit 1, then ns(17): 0011 = 3 -> 8 + 3
		{"step", 25, []byte{0x98}, 11, 5},
		// more_bit 0 then subexp_bits(3) = 101
		{"exit", 100, []byte{0x50}, 5, 4},
	}
	for _, c := range cases {
		p := &fparser{r: bits.New(c.data)}
		if got := p.decodeSubexp(c.numSyms); got != c.want || p.r.Pos() != c.pos || p.r.Err() != nil {
			t.Errorf("%s: got %d at bit %d (%v), want %d at bit %d", c.name, got, p.r.Pos(), p.r.Err(), c.want, c.pos)
		}
	}
}
