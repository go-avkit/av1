package av1

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-avkit/av1/block"
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/postfilter"
)

// keyFrame is a 66x66 key frame (a committed copy of the first temporal unit
// of av1-1-b8-01-size-66x66), so these tests run without the vectors.
func keyFrame(t *testing.T) []byte {
	t.Helper()
	tu, err := os.ReadFile(filepath.Join("testdata", "key66x66.tu"))
	if err != nil {
		t.Fatal(err)
	}
	return tu
}

func TestKeyFrameDecodes(t *testing.T) {
	var d Decoder
	pics, err := d.Decode(keyFrame(t))
	if err != nil || len(pics) != 1 {
		t.Fatalf("%d pictures, %v", len(pics), err)
	}
	p := pics[0]
	if p.Width != 66 || p.Height != 66 || p.BitDepth != 8 || p.NumPlanes != 3 || p.FrameType != header.KeyFrame || p.GrainApplied {
		t.Fatalf("%+v", p)
	}
	if p.Planes[0].W != 66 || p.Planes[1].W != 33 || p.Planes[1].H != 33 {
		t.Fatalf("planes %dx%d, %dx%d", p.Planes[0].W, p.Planes[0].H, p.Planes[1].W, p.Planes[1].H)
	}
}

func shown(t *testing.T) (*Decoder, *header.FrameHeader) {
	t.Helper()
	d := &Decoder{}
	if _, err := d.Decode(keyFrame(t)); err != nil {
		t.Fatal(err)
	}
	d.pics = d.pics[:0]
	return d, &header.FrameHeader{FrameToShowMapIdx: 0, UpscaledWidth: 66, FrameHeight: 66, FrameType: header.InterFrame}
}

func TestShowExistingEmptySlot(t *testing.T) {
	var d Decoder
	err := d.showExisting(&header.FrameHeader{FrameToShowMapIdx: 3})
	if !errors.Is(err, block.ErrNoReference) {
		t.Fatalf("empty slot: %v", err)
	}
}

func TestShowExistingFilmGrainError(t *testing.T) {
	d, fh := shown(t)
	fh.FilmGrain.ApplyGrain, fh.FilmGrain.NumYPoints = true, 15
	if err := d.showExisting(fh); !errors.Is(err, postfilter.ErrFilmGrain) || len(d.pics) != 0 {
		t.Fatalf("%d pictures, %v", len(d.pics), err)
	}
}

func TestShowExistingRefusesAMismatchedSlot(t *testing.T) {
	d, fh := shown(t)
	fh.UpscaledWidth = 130
	if err := d.showExisting(fh); !errors.Is(err, block.ErrBadReference) || len(d.pics) != 0 {
		t.Fatalf("size mismatch: %d pictures, %v", len(d.pics), err)
	}
	d, fh = shown(t)
	fh.FilmGrain.ApplyGrain = true
	d.states[0].BitDepth = 10
	if err := d.showExisting(fh); !errors.Is(err, block.ErrBadReference) || len(d.pics) != 0 {
		t.Fatalf("bit depth mismatch: %d pictures, %v", len(d.pics), err)
	}
	d, fh = shown(t)
	fh.FilmGrain.ApplyGrain = true
	d.states[0].Pix[1] = nil
	if err := d.showExisting(fh); !errors.Is(err, block.ErrBadReference) || len(d.pics) != 0 {
		t.Fatalf("format mismatch: %d pictures, %v", len(d.pics), err)
	}
}

func TestShowExistingOutputsTheSlot(t *testing.T) {
	d, fh := shown(t)
	other := &block.FrameState{}
	d.states[3] = other
	if err := d.showExisting(fh); err != nil || len(d.pics) != 1 {
		t.Fatalf("%d pictures, %v", len(d.pics), err)
	}
	p := d.pics[0]
	if p.Width != 66 || p.Planes[0].W != 66 || p.Planes[1].W != 33 || p.GrainApplied {
		t.Fatalf("%+v", p)
	}
	if d.states[3] != other || len(d.free) != 0 {
		t.Fatal("a shown inter frame must not touch the slots")
	}
}

func TestShowExistingKeyFrameReloadsEverySlot(t *testing.T) {
	d, fh := shown(t)
	fh.FrameType = header.KeyFrame
	old := &block.FrameState{}
	d.states[3], d.slots[3] = old, nil
	if err := d.showExisting(fh); err != nil {
		t.Fatal(err)
	}
	for i := range d.states {
		if d.states[i] != d.states[0] || d.slots[i] != d.slots[0] {
			t.Fatalf("slot %d not reloaded", i)
		}
	}
	if len(d.free) != 1 || d.free[0] != old {
		t.Fatalf("free list %v, want the replaced state", d.free)
	}
}

func TestFreeList(t *testing.T) {
	var d Decoder
	if d.takeFree() != nil {
		t.Fatal("empty free list returned a state")
	}
	a, b, c := &block.FrameState{}, &block.FrameState{}, &block.FrameState{}
	d.states[0] = c
	d.release([]*block.FrameState{a, nil, a, b, c})
	if len(d.free) != 2 || d.takeFree() != b || d.takeFree() != a || d.takeFree() != nil {
		t.Fatal("release keeps duplicates, nil or referenced states")
	}
}

func TestSpatialLayers(t *testing.T) {
	if new(Decoder).spatialLayers() != 1 {
		t.Fatal("no sequence")
	}
	d, _ := shown(t)
	seq := d.hd.Sequence()
	seq.OperatingPoints = []header.OperatingPoint{{Idc: 0x303}, {Idc: 0x103}, {Idc: 0}}
	for op, want := range map[int]int{0: 2, 1: 1, 2: 1, -1: 1, 3: 1, 99: 1} {
		d.OperatingPoint = op
		if got := d.spatialLayers(); got != want {
			t.Errorf("operating point %d: %d layers, want %d", op, got, want)
		}
	}
}

// hooked decodes the key frame with a hook that edits the frame header at one
// point of its life.
func hooked(t *testing.T, point string, edit func(*header.FrameHeader)) ([]Picture, error) {
	t.Helper()
	d := Decoder{hook: func(p string, fh *header.FrameHeader) {
		if p == point {
			edit(fh)
		}
	}}
	return d.Decode(keyFrame(t))
}

func TestFrameSetupFailures(t *testing.T) {
	_, err := hooked(t, "start", func(fh *header.FrameHeader) { fh.MiRows, fh.MiCols = 1<<20, 1<<20 })
	if err == nil || errors.Is(err, ErrUnsupported) {
		t.Fatalf("a frame beyond the caps: %v", err)
	}
	_, err = hooked(t, "framed", func(fh *header.FrameHeader) { fh.PrimaryRefFrame = 0 })
	if !errors.Is(err, block.ErrNoReference) {
		t.Fatalf("an empty primary reference slot: %v", err)
	}
}

func TestPostFilterFailureIsReturned(t *testing.T) {
	pics, err := hooked(t, "finish", func(fh *header.FrameHeader) { fh.MiRows++ })
	if !errors.Is(err, postfilter.ErrFrameSize) || len(pics) != 0 {
		t.Fatalf("%d pictures, %v", len(pics), err)
	}
}

func TestHiddenFrameIsNotOutput(t *testing.T) {
	pics, err := hooked(t, "framed", func(fh *header.FrameHeader) { fh.ShowFrame = false })
	if err != nil || len(pics) != 0 {
		t.Fatalf("%d pictures, %v", len(pics), err)
	}
}

func TestCorruptTileIsRefused(t *testing.T) {
	tu := keyFrame(t)
	for i := len(tu) - 16; i < len(tu); i++ {
		tu[i] = 0xff
	}
	var d Decoder
	pics, err := d.Decode(tu)
	if err == nil || len(pics) != 0 {
		t.Fatalf("%d pictures, %v", len(pics), err)
	}
}
