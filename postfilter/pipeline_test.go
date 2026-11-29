package postfilter

import (
	"errors"
	"math/rand"
	"testing"

	"github.com/go-avkit/av1/header"
)

// pipelineFrame builds a 4:2:0 8-bit frame of 64x48 luma samples (decoded
// area 64x48), with deblocking and a Wiener restoration unit on every plane;
// with superres the coded width is 32 and the upscaled width 64.
func pipelineFrame(superres bool) (*header.SequenceHeader, *header.FrameHeader, *Info, *[3]Plane) {
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	fh, in := lrSetup(64, 48, f, [3]int{64, 32, 32}, [3]uint8{header.RestoreWiener, header.RestoreWiener, header.RestoreSgrproj})
	fh.MiRows, fh.MiCols = 12, 16
	fh.LF.Level[0], fh.LF.Level[1] = 10, 10
	if superres {
		fh.UseSuperres, fh.SuperresDenom, fh.FrameWidth, fh.MiCols = true, 16, 32, 8
		lr := in.LR
		in = NewInfo(12, 8)
		in.LR = lr
	}
	for i := range in.Skip {
		in.BlockW4[0][i], in.BlockH4[0][i] = 1, 1
		in.BlockW4[1][i], in.BlockH4[1][i] = 1, 1
		in.Intra[i] = true
	}
	for i := range in.CdefIdx {
		in.CdefIdx[i] = 0
	}
	for p := range in.LR {
		for i := range in.LR[p].Units {
			in.LR[p].Units[i] = LRUnit{Type: header.RestoreWiener, Wiener: [2][3]int8{{3, -7, 12}, {-2, 5, 9}}}
			if p == 2 {
				in.LR[p].Units[i] = LRUnit{Type: header.RestoreSgrproj, SgrSet: 3, SgrXqd: [2]int8{-30, 20}}
			}
		}
	}
	seq := &header.SequenceHeader{}
	seq.Color.NumPlanes, seq.Color.SubsamplingX, seq.Color.SubsamplingY, seq.Color.BitDepth = 3, 1, 1, 8
	rng := rand.New(rand.NewSource(3))
	curr := &[3]Plane{}
	for p := 0; p < 3; p++ {
		w, h := (in.MiCols*4)>>uint(sub(1, p)), (in.MiRows*4)>>uint(sub(1, p))
		curr[p] = Plane{Pix: make([]uint16, (w+64)*(h+64)), Stride: w + 64, W: w, H: h}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				curr[p].Pix[y*curr[p].Stride+x] = uint16(100 + rng.Intn(50))
			}
		}
	}
	return seq, fh, in, curr
}

func TestPipelineRuns(t *testing.T) {
	for _, superres := range []bool{false, true} {
		seq, fh, in, curr := pipelineFrame(superres)
		var seen []Stage
		var p Pipeline
		res, err := p.Run(seq, fh, in, curr, func(s Stage, _ *[3]Plane) { seen = append(seen, s) })
		if err != nil {
			t.Fatal(err)
		}
		if len(seen) != 4 || seen[0] != StageDeblock || seen[1] != StageCDEF || seen[2] != StageSuperres || seen[3] != StageRestored {
			t.Errorf("stages %v", seen)
		}
		if res.Frame != res.Output {
			t.Error("no grain: the output must be the restored frame")
		}
		if res.Frame[0].W != 64 || res.Frame[0].H != 48 || res.Frame[1].W != 32 || res.Frame[1].H != 24 {
			t.Errorf("superres %v: output planes %dx%d and %dx%d", superres, res.Frame[0].W, res.Frame[0].H, res.Frame[1].W, res.Frame[1].H)
		}
	}
}

func TestPipelineSkipsDeblockAtLevelZero(t *testing.T) {
	seq, fh, in, curr := pipelineFrame(false)
	before := append([]uint16(nil), curr[0].Pix...)
	fh.LF.Level[0], fh.LF.Level[1] = 0, 0
	var p Pipeline
	if _, err := p.Run(seq, fh, in, curr, nil); err != nil {
		t.Fatal(err)
	}
	for i, v := range before {
		if curr[0].Pix[i] != v {
			t.Fatalf("CurrFrame changed at %d with both luma levels zero", i)
		}
	}
	fh.LF.Level[1] = 10
	if _, err := p.Run(seq, fh, in, curr, nil); err != nil {
		t.Fatal(err)
	}
	changed := false
	for i, v := range before {
		changed = changed || curr[0].Pix[i] != v
	}
	if !changed {
		t.Fatal("the loop filter did not run with level[1] nonzero")
	}
}

func TestPipelineGrainOnACopy(t *testing.T) {
	seq, fh, in, curr := pipelineFrame(false)
	rng := rand.New(rand.NewSource(9))
	fh.FilmGrain = *randomFG(rng, Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8})
	fg := &fh.FilmGrain
	fg.ApplyGrain, fg.NumYPoints, fg.PointYValue[0], fg.PointYScaling[0], fg.ClipToRestrictedRange = true, 1, 0, 200, false
	var p Pipeline
	res, err := p.Run(seq, fh, in, curr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Frame == res.Output {
		t.Fatal("grain: the output must be a separate picture")
	}
	differs := false
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			differs = differs || res.Frame[0].Pix[y*res.Frame[0].Stride+x] != res.Output[0].Pix[y*res.Output[0].Stride+x]
		}
	}
	if !differs {
		t.Fatal("film grain left the picture unchanged")
	}
}

func TestPipelineRefusals(t *testing.T) {
	var p Pipeline
	seq, fh, in, curr := pipelineFrame(false)
	in.MiRows = 11
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFrameSize) {
		t.Errorf("mode info rows: %v", err)
	}
	seq, fh, in, curr = pipelineFrame(false)
	in.MiCols = 15
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFrameSize) {
		t.Errorf("mode info columns: %v", err)
	}
	seq, fh, in, curr = pipelineFrame(false)
	seq.Color.NumPlanes = 0
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFrameSize) {
		t.Errorf("no plane: %v", err)
	}
	seq.Color.NumPlanes = 4
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFrameSize) {
		t.Errorf("four planes: %v", err)
	}
	seq, fh, in, curr = pipelineFrame(false)
	curr[1].Stride = 15
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFrameSize) {
		t.Errorf("narrow stride: %v", err)
	}
	seq, fh, in, curr = pipelineFrame(false)
	curr[2].Pix = curr[2].Pix[:len(curr[2].Pix)/4]
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFrameSize) {
		t.Errorf("short plane: %v", err)
	}
	seq, fh, in, curr = pipelineFrame(false)
	fh.FilmGrain.ApplyGrain, fh.FilmGrain.ArCoeffLag = true, 9
	if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrFilmGrain) {
		t.Errorf("bad grain: %v", err)
	}
}

func TestPipelineNoAllocs(t *testing.T) {
	for _, superres := range []bool{false, true} {
		seq, fh, in, curr := pipelineFrame(superres)
		rng := rand.New(rand.NewSource(4))
		fh.FilmGrain = *randomFG(rng, Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8})
		fh.FilmGrain.ApplyGrain, fh.FilmGrain.NumYPoints = true, 1
		var p Pipeline
		if _, err := p.Run(seq, fh, in, curr, nil); err != nil {
			t.Fatal(err)
		}
		if n := testing.AllocsPerRun(5, func() { _, _ = p.Run(seq, fh, in, curr, nil) }); n != 0 {
			t.Fatalf("superres %v: %v allocations per frame", superres, n)
		}
	}
}
