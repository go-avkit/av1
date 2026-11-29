package header

import (
	"testing"

	"github.com/go-avkit/av1/obu"
)

// intraOpts describes a KEY_FRAME or INTRA_ONLY_FRAME header for the builder.
type intraOpts struct {
	frameType  uint64 // 0 key, 2 intra only
	hidden     bool   // show_frame = 0
	showable   bool
	errRes     bool
	disableCdf bool
	override   bool
	w, h       uint32 // frame_width/height_minus_1 when override
	superres   int    // 0 = flag 0, else coded denom - 9 + flag 1
	render     bool
	rw, rh     uint32
	orderHint  uint64
	refresh    uint64 // intra only
	refHints   []uint64
	tpt, brt   func(*bw) // temporal_point_info and buffer_removal_time writers
	tail       tail
}

// tail holds the writers of the sections after the frame size. A nil member
// writes a default.
type tail struct {
	noEndUpdateBit bool
	tiles          func(*bw)
	quant          func(*bw)
	seg            func(*bw)
	dq             func(*bw)
	lf             func(*bw)
	cdef           func(*bw)
	lr             func(*bw)
	tx             func(*bw)
	inter          func(*bw) // reference_select, skip mode, warped
	reduced        func(*bw)
	gm             func(*bw)
	film           func(*bw)
}

func orf(f func(*bw), d func(*bw)) func(*bw) {
	if f != nil {
		return f
	}
	return d
}

func tileSingle(w *bw)   { w.f(1, 1).f(1, 0).f(1, 0) }
func quantDefault(w *bw) { w.f(8, 100).f(1, 0).f(1, 0).f(1, 0).f(1, 0) }
func segOff(w *bw)       { w.f(1, 0) }
func dqOff(w *bw)        { w.f(1, 0) }
func lfDefault(w *bw)    { w.f(6, 10).f(6, 12).f(6, 5).f(6, 6).f(3, 3).f(1, 1).f(1, 0) }
func cdefDefault(w *bw) {
	w.f(2, 1).f(2, 1)
	w.f(4, 4).f(2, 3).f(4, 5).f(2, 1)
	w.f(4, 6).f(2, 2).f(4, 7).f(2, 0)
}
func lrDefault(w *bw) { w.f(2, 1).f(2, 2).f(2, 3).f(1, 1).f(1, 1).f(1, 1) }
func txDefault(w *bw) { w.f(1, 1) }
func none(*bw)        {}
func zeroBit(w *bw)   { w.f(1, 0) }

// write emits the tail. inter selects the inter-only sections.
func (t tail) write(w *bw, s *SequenceHeader, intra bool, disableCdf bool) {
	if !disableCdf && !s.ReducedStillPictureHdr {
		w.f(1, 0) // disable_frame_end_update_cdf
	}
	orf(t.tiles, tileSingle)(w)
	orf(t.quant, quantDefault)(w)
	orf(t.seg, segOff)(w)
	orf(t.dq, dqOff)(w)
	orf(t.lf, lfDefault)(w)
	if s.EnableCdef {
		orf(t.cdef, cdefDefault)(w)
	}
	if s.EnableRestoration {
		orf(t.lr, lrDefault)(w)
	}
	orf(t.tx, txDefault)(w)
	if !intra {
		orf(t.inter, func(w *bw) { w.f(1, 0).f(1, 0) })(w) // reference_select, allow_warped_motion
	}
	orf(t.reduced, zeroBit)(w)
	if !intra {
		orf(t.gm, func(w *bw) {
			for i := 0; i < 7; i++ {
				w.f(1, 0)
			}
		})(w)
	}
	if s.FilmGrainParamsPresent {
		orf(t.film, zeroBit)(w)
	}
}

func intraHeader(s *SequenceHeader, o intraOpts) *bw {
	w := &bw{}
	w.f(1, 0).f(2, o.frameType).flag(!o.hidden)
	if !o.hidden && o.tpt != nil {
		o.tpt(w)
	}
	if o.hidden {
		w.flag(o.showable)
	}
	key := o.frameType == 0
	if !(key && !o.hidden) {
		w.flag(o.errRes)
	}
	w.flag(o.disableCdf)
	w.flag(o.override)
	w.f(s.OrderHintBits, o.orderHint)
	if o.brt != nil {
		o.brt(w)
	}
	if !(key && !o.hidden) {
		w.f(8, o.refresh)
		if o.errRes && s.EnableOrderHint && o.refresh != 0xFF {
			for i := 0; i < 8; i++ {
				w.f(s.OrderHintBits, o.refHints[i])
			}
		}
	}
	if o.override {
		w.f(int(s.FrameWidthBitsMinus1)+1, uint64(o.w)).f(int(s.FrameHeightBitsMinus1)+1, uint64(o.h))
	}
	if s.EnableSuperres {
		if o.superres != 0 {
			w.f(1, 1).f(3, uint64(o.superres-9))
		} else {
			w.f(1, 0)
		}
	}
	w.flag(o.render)
	if o.render {
		w.f(16, uint64(o.rw)).f(16, uint64(o.rh))
	}
	o.tail.write(w, s, true, o.disableCdf)
	return w
}

// interOpts describes an INTER_FRAME header.
type interOpts struct {
	errRes     bool
	disableCdf bool
	override   bool
	orderHint  uint64
	primary    uint64
	refresh    uint64
	refHints   []uint64
	short      bool
	last, gold uint64
	refIdx     [7]uint64
	foundRef   int // -1: none found (explicit size); else the index i whose flag is 1
	w, h       uint32
	superres   int
	render     bool
	rw, rh     uint32
	hp         bool
	switchable bool
	interp     uint64
	motionSw   bool
	useRefMvs  bool
	tail       tail
}

func interHeader(s *SequenceHeader, o interOpts) *bw {
	w := &bw{}
	w.f(1, 0).f(2, 1).f(1, 1)
	w.flag(o.errRes)
	w.flag(o.disableCdf)
	w.flag(o.override)
	w.f(s.OrderHintBits, o.orderHint)
	if !o.errRes {
		w.f(3, o.primary)
	}
	w.f(8, o.refresh)
	if o.errRes && s.EnableOrderHint {
		for i := 0; i < 8; i++ {
			w.f(s.OrderHintBits, o.refHints[i])
		}
	}
	if s.EnableOrderHint {
		w.flag(o.short)
		if o.short {
			w.f(3, o.last).f(3, o.gold)
		}
	}
	for i := 0; i < 7; i++ {
		if !o.short {
			w.f(3, o.refIdx[i])
		}
	}
	writeSize := func() {
		if o.override {
			w.f(int(s.FrameWidthBitsMinus1)+1, uint64(o.w)).f(int(s.FrameHeightBitsMinus1)+1, uint64(o.h))
		}
		if s.EnableSuperres {
			if o.superres != 0 {
				w.f(1, 1).f(3, uint64(o.superres-9))
			} else {
				w.f(1, 0)
			}
		}
	}
	renderSize := func() {
		w.flag(o.render)
		if o.render {
			w.f(16, uint64(o.rw)).f(16, uint64(o.rh))
		}
	}
	if o.override && !o.errRes {
		for i := 0; i < 7; i++ {
			if i == o.foundRef {
				w.f(1, 1)
				break
			}
			w.f(1, 0)
		}
		if o.foundRef >= 0 {
			if s.EnableSuperres {
				if o.superres != 0 {
					w.f(1, 1).f(3, uint64(o.superres-9))
				} else {
					w.f(1, 0)
				}
			}
		} else {
			writeSize()
			renderSize()
		}
	} else {
		writeSize()
		renderSize()
	}
	w.flag(o.hp)
	w.flag(o.switchable)
	if !o.switchable {
		w.f(2, o.interp)
	}
	w.flag(o.motionSw)
	if !o.errRes && s.EnableRefFrameMvs {
		w.flag(o.useRefMvs)
	}
	o.tail.write(w, s, false, o.disableCdf)
	return w
}

func frameOBU(payload []byte) obu.OBU {
	return obu.OBU{Header: obu.Header{Type: obu.TypeFrameHeader, HasSize: true}, Payload: payload}
}

// newDec returns a Decoder that has seen the sequence header s.
func newDec(t *testing.T, s *SequenceHeader) *Decoder {
	t.Helper()
	d := &Decoder{}
	if _, err := d.Decode(obu.OBU{Header: obu.Header{Type: obu.TypeSequenceHeader, HasSize: true}, Payload: encodeSeq(s)}); err != nil {
		t.Fatal(err)
	}
	return d
}

// decodeHdr feeds one frame header OBU and finishes the (single-tile) frame
// with an empty tile group so the next header can follow.
func decodeHdr(d *Decoder, w *bw) (Result, error) {
	data := w.align().bytes()
	res, err := d.Decode(frameOBU(data))
	if err == nil && res.Frame != nil && !res.Frame.ShowExistingFrame {
		n := res.Frame.Tile.Cols * res.Frame.Tile.Rows
		if n == 1 {
			_, err = d.Decode(obu.OBU{Header: obu.Header{Type: obu.TypeTileGroup, HasSize: true}, Payload: []byte{0xAA}})
		} else {
			d.seenHeader = false
		}
	}
	return res, err
}
