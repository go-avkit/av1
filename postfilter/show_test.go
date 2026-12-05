package postfilter

import (
	"errors"
	"math/rand"
	"slices"
	"testing"

	"github.com/go-avkit/av1/header"
)

func showSetup(rng *rand.Rand) (*header.SequenceHeader, *header.FrameHeader, Format, *[3]Plane) {
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	seq := &header.SequenceHeader{}
	seq.Color.NumPlanes, seq.Color.SubsamplingX, seq.Color.SubsamplingY, seq.Color.BitDepth = 3, 1, 1, 8
	fh := &header.FrameHeader{UpscaledWidth: 37, FrameWidth: 37, FrameHeight: 21}
	return seq, fh, f, fgPlanes(f, 37, 21, rng)
}

func TestShowWithoutGrainReturnsTheSource(t *testing.T) {
	seq, fh, _, src := showSetup(rand.New(rand.NewSource(1)))
	var p Pipeline
	out, err := p.Show(seq, fh, src)
	if err != nil || out != src {
		t.Fatalf("out %p src %p err %v", out, src, err)
	}
}

func TestShowAppliesGrainToACopy(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	seq, fh, f, src := showSetup(rng)
	fh.FilmGrain = *randomFG(rng, f)
	fh.FilmGrain.NumYPoints = 3
	fh.FilmGrain.PointYValue[0], fh.FilmGrain.PointYValue[1], fh.FilmGrain.PointYValue[2] = 20, 100, 200
	fh.FilmGrain.PointYScaling[0], fh.FilmGrain.PointYScaling[1], fh.FilmGrain.PointYScaling[2] = 80, 160, 240
	var before [3][]uint16
	for pl := range src {
		before[pl] = slices.Clone(src[pl].Pix)
	}
	var p Pipeline
	out, err := p.Show(seq, fh, src)
	if err != nil || out == src {
		t.Fatalf("out %p src %p err %v", out, src, err)
	}
	// The oracle: grain applied by hand to a copy.
	var want [3]Plane
	for pl := 0; pl < 3; pl++ {
		want[pl] = src[pl]
		want[pl].Pix = slices.Clone(src[pl].Pix)
	}
	var g Grain
	if err := g.Apply(&fh.FilmGrain, f, false, 37, 21, &want); err != nil {
		t.Fatal(err)
	}
	changed := false
	for pl := 0; pl < 3; pl++ {
		if !slices.Equal(src[pl].Pix, before[pl]) {
			t.Fatalf("plane %d: the stored picture was modified", pl)
		}
		for y := 0; y < src[pl].H; y++ {
			for x := 0; x < src[pl].W; x++ {
				o, w := out[pl].Pix[y*out[pl].Stride+x], want[pl].Pix[y*want[pl].Stride+x]
				if o != w {
					t.Fatalf("plane %d (%d,%d): %d, want %d", pl, x, y, o, w)
				}
				if o != src[pl].Pix[y*src[pl].Stride+x] {
					changed = true
				}
			}
		}
	}
	if !changed {
		t.Fatal("grain changed nothing")
	}
}

func TestShowRefusesBadGrain(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	seq, fh, _, src := showSetup(rng)
	fh.FilmGrain.ApplyGrain, fh.FilmGrain.NumYPoints = true, 15
	var p Pipeline
	if out, err := p.Show(seq, fh, src); !errors.Is(err, ErrFilmGrain) || out != nil {
		t.Fatalf("out %v err %v", out, err)
	}
}
