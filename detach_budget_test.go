package av1

import (
	"errors"
	"testing"

	"github.com/go-avkit/av1/header"
)

// A temporal unit made of show_existing_frame OBUs of one slot must not make
// the decoder keep an unbounded number of picture copies.
func TestDetachBudgetRefusesManyShowExisting(t *testing.T) {
	d, fh := shown(t)
	d.Limits.Header.MaxPicSize = 66 * 66
	var err error
	n := 0
	for ; n < 10000 && err == nil; n++ {
		err = d.showExisting(fh)
	}
	if err == nil {
		t.Fatal("10000 shown pictures of one temporal unit accepted")
	}
	var le *header.LimitError
	if !errors.Is(err, header.ErrLimit) || !errors.As(err, &le) {
		t.Fatalf("not a limit error: %v", err)
	}
	// 3 planes of at most 66*66 samples per picture, 32 pictures of budget.
	if n > detachBudgetPictures+1 {
		t.Fatalf("%d pictures shown before the refusal", n)
	}
	total := 0
	for i := range d.keep {
		for k := range d.keep[i] {
			total += cap(d.keep[i][k])
		}
	}
	if uint64(total) > detachBudgetPictures*d.Limits.Header.MaxPicSize*2 {
		t.Fatalf("%d samples retained", total)
	}
}

// The frame end detaches too: pictures already shown in the unit beyond the
// budget refuse the next frame.
func TestDetachBudgetRefusesAtFrameEnd(t *testing.T) {
	d := &Decoder{}
	if _, err := d.Decode(keyFrame(t)); err != nil {
		t.Fatal(err)
	}
	d.Limits.Header.MaxPicSize = 100
	d.hook = func(point string, _ *header.FrameHeader) {
		if point != "finish" {
			return
		}
		var p Picture
		p.NumPlanes = 1
		p.Planes[0].Pix = make([]uint16, detachBudgetPictures*100+1)
		d.pics = append(d.pics, p)
	}
	_, err := d.Decode(keyFrame(t))
	if !errors.Is(err, header.ErrLimit) {
		t.Fatalf("frame end did not refuse: %v", err)
	}
}
