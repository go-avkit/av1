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

// The detached storage is indexed by the position of a picture in its unit; it
// must not grow with the number of units when large pictures sit at a
// different position each time.
func TestKeepDoesNotGrowAcrossUnits(t *testing.T) {
	d := &Decoder{}
	const maxPic = 10000
	d.Limits.Header.MaxPicSize = maxPic
	budget := uint64(detachBudgetPictures * maxPic)
	pic := func(n, stride int) Picture {
		var p Picture
		p.NumPlanes = 1
		p.Planes[0].Pix = make([]uint16, n)
		p.Planes[0].Stride = stride
		p.Planes[0].H = n / stride
		return p
	}
	var worst uint64
	for tu := 0; tu < 50; tu++ {
		d.pics = d.pics[:0]
		d.trimKeep() // as Decode does
		for i := 0; i < tu*30+20; i++ {
			p := pic(64, 8)
			if i >= tu*30 {
				p = pic(maxPic, 100)
			}
			if err := d.detach(); err != nil {
				t.Fatalf("refused: %v", err)
			}
			d.pics = append(d.pics, p)
		}
		var total uint64
		for i := range d.keep {
			for k := range d.keep[i] {
				total += uint64(cap(d.keep[i][k]))
			}
		}
		worst = max(worst, total)
	}
	if worst > 3*budget {
		t.Fatalf("kept %d samples, budget %d", worst, budget)
	}
}

// Decode must not leave the previous unit's pictures reachable past len(d.pics).
func TestDecodeClearsStalePictures(t *testing.T) {
	d := &Decoder{}
	for i := 0; i < 5; i++ {
		var p Picture
		p.NumPlanes = 1
		p.Planes[0].Pix = make([]uint16, 16)
		d.pics = append(d.pics, p)
	}
	if _, err := d.Decode(keyFrame(t)); err != nil {
		t.Fatal(err)
	}
	for i := len(d.pics); i < cap(d.pics); i++ {
		if d.pics[:cap(d.pics)][i].Planes[0].Pix != nil {
			t.Fatalf("stale picture %d still holds storage", i)
		}
	}
}

// After every Decode the whole backing array past len(d.pics) is zero, so
// clearing len elements at the start of the next call is enough.
func TestDecodeLeavesNoStalePicturePastLen(t *testing.T) {
	d := &Decoder{}
	for i := 0; i < 3; i++ {
		if _, err := d.Decode(keyFrame(t)); err != nil {
			t.Fatal(err)
		}
		all := d.pics[:cap(d.pics)]
		for k := len(d.pics); k < len(all); k++ {
			if all[k].Planes[0].Pix != nil {
				t.Fatalf("unit %d: picture %d past len holds storage", i, k)
			}
		}
		if len(d.pics) == 0 || d.pics[0].Planes[0].Pix == nil {
			t.Fatalf("unit %d: no picture", i)
		}
		// A larger previous unit, as a burst would leave: len covers it.
		p := Picture{NumPlanes: 1}
		p.Planes[0].Pix = make([]uint16, 16)
		d.pics = append(d.pics[:0], p, p, p)
	}
}

// A caller that appends to the returned slice must not plant a picture in the
// decoder's array past len.
func TestDecodeResultCannotBeAppendedInPlace(t *testing.T) {
	d := &Decoder{}
	// Seed capacity so that the decoder's array is larger than one unit shows.
	d.pics = make([]Picture, 3)
	pics, err := d.Decode(keyFrame(t))
	if err != nil {
		t.Fatal(err)
	}
	if cap(d.pics) < 3 {
		t.Fatalf("decoder array shrank to %d", cap(d.pics))
	}
	if cap(pics) != len(pics) {
		t.Fatalf("cap %d != len %d", cap(pics), len(pics))
	}
	p := Picture{NumPlanes: 1}
	p.Planes[0].Pix = make([]uint16, 16)
	_ = append(pics, p)
	all := d.pics[:cap(d.pics)]
	for k := len(d.pics); k < len(all); k++ {
		if all[k].Planes[0].Pix != nil {
			t.Fatalf("caller append reached the decoder's array at %d", k)
		}
	}
}
