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

func TestSupported(t *testing.T) {
	if err := supported(&header.FrameHeader{FrameIsIntra: true}); err != nil {
		t.Fatal(err)
	}
	if err := supported(&header.FrameHeader{ShowExistingFrame: true, FrameIsIntra: true}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("show_existing_frame: %v", err)
	}
	if err := supported(&header.FrameHeader{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("inter frame: %v", err)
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
