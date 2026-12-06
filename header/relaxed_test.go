package header

import (
	"errors"
	"testing"
)

func TestRelaxedLimits(t *testing.T) {
	l := RelaxedLimits.norm()
	// The sizes the Argon streams use and level 6.3 refuses.
	for _, c := range [][2]uint64{{16640, 100}, {100, 8960}, {7000, 5788}} {
		if err := DefaultLimits.norm().checkSize(c[0], c[1]); err == nil {
			t.Errorf("%dx%d: the default limits accept it", c[0], c[1])
		}
		if err := l.checkSize(c[0], c[1]); err != nil {
			t.Errorf("%dx%d: %v", c[0], c[1], err)
		}
	}
	// Still a resource bound: the area, each side and the tile counts.
	var le *LimitError
	for _, c := range [][2]uint64{{65537, 1}, {1, 65537}, {16384, 16384}, {65536, 65536}} {
		if err := l.checkSize(c[0], c[1]); !errors.As(err, &le) {
			t.Errorf("%dx%d accepted under the relaxed limits", c[0], c[1])
		}
	}
	if l.MaxPicSize != 1<<27 || l.MaxTiles != 64*64 || l.MaxTileCols != 64 {
		t.Errorf("%+v", l)
	}
	// The default is unchanged.
	if d := DefaultLimits; d.MaxPicSize != 35651584 || d.MaxHSize != 16384 || d.MaxVSize != 8704 || d.MaxTiles != 128 || d.MaxTileCols != 16 {
		t.Errorf("default limits moved: %+v", d)
	}
}

// TestSuperresBoundsTheUpscaledWidth: the width the frame is upscaled to is
// the one that sizes the output, so it is what the limits are checked against.
func TestSuperresBoundsTheUpscaledWidth(t *testing.T) {
	s := baseSeq()
	s.EnableSuperres = true
	d := newDec(t, s)
	d.Limits = Limits{MaxHSize: 400}
	w := intraHeader(s, intraOpts{orderHint: 3, override: true, w: 479, h: 269, superres: 16})
	var le *LimitError
	if _, err := decodeHdr(d, w); !errors.As(err, &le) {
		t.Fatalf("an upscaled width of 480 under a limit of 400: %v", err)
	}
}
