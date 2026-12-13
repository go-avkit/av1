package postfilter

import (
	"errors"
	"math"
	"math/bits"
	"math/rand"
	"strings"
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
	fh.Cdef.Damping = 3 // the smallest the header can carry (cdef_damping_minus_3 + 3)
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
			if p > 0 {
				// Tap 0 of a chroma Wiener filter is always 0 (5.11.58).
				in.LR[p].Units[i].Wiener[0][0], in.LR[p].Units[i].Wiener[1][0] = 0, 0
			}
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

func TestPipelineRefusesRestorationUnitSize(t *testing.T) {
	for _, size := range []int{0, -1, 31, 48, 257, 512} {
		seq, fh, in, curr := pipelineFrame(false)
		fh.Lr.UsesLr = true
		fh.Lr.Type[0] = header.RestoreWiener
		in.LR[0].UnitSize = size
		var p Pipeline
		// A missing refusal must fail an assertion, not crash the run.
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("unit size %d: panic %v", size, r)
			}
		}()
		if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrRestorationUnit) {
			t.Errorf("unit size %d: %v", size, err)
		}
		// A plane that is not restored carries no constraint.
		fh.Lr.Type[0] = header.RestoreNone
		if _, err := p.Run(seq, fh, in, curr, nil); errors.Is(err, ErrRestorationUnit) {
			t.Errorf("unit size %d of an unrestored plane: %v", size, err)
		}
	}
}

func TestCheckRestorationUnits(t *testing.T) {
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	check := func(uses bool, typ uint8, size int) error {
		fh, in := lrSetup(64, 48, f, [3]int{64, 32, 32}, [3]uint8{header.RestoreNone, header.RestoreNone, header.RestoreNone})
		fh.Lr.UsesLr = uses
		fh.Lr.Type[1] = typ
		in.LR[1].UnitSize = size
		return checkRestorationUnits(fh, f, in)
	}
	for _, size := range []int{32, 64, 128, 256} {
		if err := check(true, header.RestoreWiener, size); err != nil {
			t.Errorf("size %d: %v", size, err)
		}
	}
	for _, size := range []int{-1, 0, 1, 31, 48, 257, 512} {
		if err := check(true, header.RestoreSgrproj, size); !errors.Is(err, ErrRestorationUnit) {
			t.Errorf("size %d: %v", size, err)
		}
		if err := check(false, header.RestoreSgrproj, size); err != nil {
			t.Errorf("size %d with loop restoration off: %v", size, err)
		}
		if err := check(true, header.RestoreNone, size); err != nil {
			t.Errorf("size %d of an unrestored plane: %v", size, err)
		}
	}
}

func TestCheckRestorationUnitTable(t *testing.T) {
	f := Format{NumPlanes: 1, BitDepth: 8}
	mk := func(w, size, cols, rows, n int) (err error) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("w %d size %d %dx%d table %d: panic %v", w, size, cols, rows, n, r)
			}
		}()
		fh, in := lrSetup(w, 48, f, [3]int{size, size, size}, [3]uint8{header.RestoreWiener})
		lp := &in.LR[0]
		lp.UnitCols, lp.UnitRows, lp.Units = cols, rows, make([]LRUnit, n)
		return checkRestorationUnits(fh, f, in)
	}
	if err := mk(512, 256, 2, 1, 2); err != nil {
		t.Errorf("valid: %v", err)
	}
	for name, err := range map[string]error{
		"wide last unit": mk(512, 256, 1, 1, 1),
		"no rows":        mk(512, 256, 2, 0, 2),
		"no columns":     mk(512, 256, 0, 1, 2),
		"short table":    mk(512, 256, 2, 1, 1),
		"nil table":      mk(512, 256, 2, 1, 0),
		"rows overflow":  mk(512, 256, 2, math.MaxInt, 0),
		"unit past edge": mk(100, 64, 3, 1, 3),
	} {
		if !errors.Is(err, ErrRestorationUnit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// unitErr runs checkRestorationUnits on a 64x48 one-plane frame whose single
// unit is u; a panic is reported as a failure of the assertion, not a crash.
func unitErr(t *testing.T, u LRUnit) error {
	t.Helper()
	return unitErrPlane(t, u, 0)
}

// unitErrPlane is unitErr with u in plane pl of a 4:2:0 frame.
func unitErrPlane(t *testing.T, u LRUnit, pl int) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("plane %d unit %+v: panic %v", pl, u, r)
		}
	}()
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	var types [3]uint8
	types[pl] = header.RestoreSwitchable
	fh, in := lrSetup(64, 48, f, [3]int{64, 64, 64}, types)
	in.LR[pl].Units = []LRUnit{u}
	in.LR[pl].UnitCols, in.LR[pl].UnitRows = 1, 1
	return checkRestorationUnits(fh, f, in)
}

// A unit column count whose product with the unit size wraps a 32-bit int must
// be refused by the width check, not slip through it: on 386 (UnitCols-1)*256
// is 0 for 1<<24+1 columns, and only the division keeps the check honest.
func TestCheckRestorationUnitColumnsDoNotWrap(t *testing.T) {
	f := Format{NumPlanes: 1, BitDepth: 8}
	type tc struct{ size, cols int }
	cases := []tc{{256, math.MaxInt}}
	// (cols-1)*size is 2^UintSize, which is 0 in an int, whatever the width of int.
	for k := 5; k <= 8; k++ {
		cases = append(cases, tc{1 << k, 1<<(bits.UintSize-k) + 1}, tc{1 << k, 1<<(bits.UintSize-k-1) + 1})
	}
	for _, c := range cases {
		fh, in := lrSetup(64, 48, f, [3]int{c.size, c.size, c.size}, [3]uint8{header.RestoreWiener})
		in.LR[0].UnitCols = c.cols
		err := checkRestorationUnits(fh, f, in)
		// The table here is empty, so the table-size guard would refuse the
		// frame too; it runs after the two width guards on purpose (it divides
		// by the column count they bound). The test therefore asserts that the
		// refusal is a width one: either width guard may fire (both say "last
		// unit"), the table guard may not.
		if !errors.Is(err, ErrRestorationUnit) || !strings.Contains(err.Error(), "last unit") || strings.Contains(err.Error(), "in a table of") {
			t.Errorf("size %d, %d columns: %v", c.size, c.cols, err)
		}
	}
}

// derivedXqd1 is the second self guided weight of set when read_lr_unit
// (5.11.58) does not read it: r1 = 0 (sets 14 and 15) gives
// Clip3(-32, 95, 128 - first); any other set takes the coded value coded.
func derivedXqd1(set int, first, coded int8) int8 {
	if SgrParams[set][2] != 0 {
		return coded
	}
	return int8(min(max(128-int(first), -32), 95))
}

// A self guided set with r1 = 0 (14 and 15) has a derived second weight, in
// every plane, for every first weight in range; any other value is refused.
func TestCheckUnitContentsDerivedSecondWeight(t *testing.T) {
	for set := 0; set < 16; set++ {
		if want := set >= 14; want != (SgrParams[set][2] == 0) {
			t.Errorf("set %d: r1 = %d", set, SgrParams[set][2])
		}
	}
	for pl := 0; pl < 3; pl++ {
		for _, set := range []int{14, 15} {
			for _, first := range []int8{sgrXqdMin[0], -1, 0, 1, 31} {
				u := LRUnit{Type: header.RestoreSgrproj, SgrSet: uint8(set), SgrXqd: [2]int8{first, 95}}
				if err := unitErrPlane(t, u, pl); err != nil {
					t.Errorf("plane %d set %d first %d derived: %v", pl, set, first, err)
				}
				for _, v := range []int8{sgrXqdMin[1], -1, 0, 5, 94} {
					u.SgrXqd[1] = v
					if err := unitErrPlane(t, u, pl); !errors.Is(err, ErrRestorationUnit) {
						t.Errorf("plane %d set %d first %d second %d: %v", pl, set, first, v, err)
					}
				}
			}
		}
		// A set with r1 != 0 reads its second weight: any value in range stands.
		for _, v := range []int8{-32, 0, 94, 95} {
			u := LRUnit{Type: header.RestoreSgrproj, SgrSet: 0, SgrXqd: [2]int8{3, v}}
			if err := unitErrPlane(t, u, pl); err != nil {
				t.Errorf("plane %d set 0 second %d: %v", pl, v, err)
			}
		}
	}
	for first := int(sgrXqdMin[0]); first <= int(sgrXqdMax[0]); first++ {
		if got := derivedXqd1(14, int8(first), 0); got != 95 {
			t.Errorf("first %d: derived %d, want 95", first, got)
		}
	}
}

func TestCheckUnitContentsBitstreamExact(t *testing.T) {
	// Chroma Wiener tap 0 is 0 (5.11.58); luma takes the whole range.
	for _, pl := range []int{1, 2} {
		for pass := 0; pass < 2; pass++ {
			u := LRUnit{Type: header.RestoreWiener}
			if err := unitErrPlane(t, u, pl); err != nil {
				t.Errorf("plane %d zero tap: %v", pl, err)
			}
			for _, v := range []int8{-1, 1, wienerTapsMin[0], wienerTapsMax[0]} {
				u.Wiener[pass][0] = v
				if err := unitErrPlane(t, u, pl); !errors.Is(err, ErrRestorationUnit) {
					t.Errorf("plane %d pass %d tap 0 = %d: %v", pl, pass, v, err)
				}
			}
			u.Wiener[pass][0] = 0
			u.Wiener[pass][1], u.Wiener[pass][2] = 3, -4
			if err := unitErrPlane(t, u, pl); err != nil {
				t.Errorf("plane %d other taps: %v", pl, err)
			}
		}
	}
	for pass := 0; pass < 2; pass++ {
		u := LRUnit{Type: header.RestoreWiener}
		u.Wiener[pass][0] = 7
		if err := unitErrPlane(t, u, 0); err != nil {
			t.Errorf("luma tap 0 = 7: %v", err)
		}
	}
	// A self guided set with r0 = 0 (10 to 13) has a first weight of 0, any plane.
	for pl := 0; pl < 3; pl++ {
		for set := 0; set < 16; set++ {
			for _, w := range []int8{0, 1, -1} {
				u := LRUnit{Type: header.RestoreSgrproj, SgrSet: uint8(set), SgrXqd: [2]int8{w, derivedXqd1(set, w, 5)}}
				err := unitErrPlane(t, u, pl)
				if wantErr := SgrParams[set][0] == 0 && w != 0; wantErr != (err != nil) {
					t.Errorf("plane %d set %d first weight %d: %v", pl, set, w, err)
				}
			}
		}
	}
	for set := 0; set < 16; set++ {
		if want := set >= 10 && set <= 13; want != (SgrParams[set][0] == 0) {
			t.Errorf("set %d: r0 = %d", set, SgrParams[set][0])
		}
	}
}

func TestCheckUnitContents(t *testing.T) {
	ok := func(name string, u LRUnit) {
		t.Helper()
		if err := unitErr(t, u); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := func(name string, u LRUnit) {
		t.Helper()
		if err := unitErr(t, u); !errors.Is(err, ErrRestorationUnit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ok("none", LRUnit{Type: header.RestoreNone})
	bad("switchable", LRUnit{Type: header.RestoreSwitchable})
	bad("type 4", LRUnit{Type: 4})
	// A type that does not use a field puts no constraint on it.
	ok("none with junk", LRUnit{Type: header.RestoreNone, SgrSet: 200, SgrXqd: [2]int8{100, 100}})

	lo, hi := wienerTapsMin, wienerTapsMax
	for j := 0; j < 3; j++ {
		for pass := 0; pass < 2; pass++ {
			for _, c := range []struct {
				v  int8
				ok bool
			}{{lo[j], true}, {hi[j], true}, {lo[j] - 1, false}, {hi[j] + 1, false}} {
				u := LRUnit{Type: header.RestoreWiener}
				u.Wiener[pass][j] = c.v
				if c.ok {
					ok("wiener", u)
				} else {
					bad("wiener", u)
				}
			}
		}
	}
	for set := 0; set < 18; set++ {
		u := LRUnit{Type: header.RestoreSgrproj, SgrSet: uint8(set)}
		if set < 16 {
			u.SgrXqd[1] = derivedXqd1(set, 0, 0)
			ok("sgr set", u)
		} else {
			bad("sgr set", u)
		}
	}
	bad("sgr set 255", LRUnit{Type: header.RestoreSgrproj, SgrSet: 255})
	for i := 0; i < 2; i++ {
		for _, c := range []struct {
			v  int8
			ok bool
		}{{sgrXqdMin[i], true}, {sgrXqdMax[i], true}, {sgrXqdMin[i] - 1, false}, {sgrXqdMax[i] + 1, false}} {
			u := LRUnit{Type: header.RestoreSgrproj}
			u.SgrXqd[i] = c.v
			if c.ok {
				ok("sgr xqd", u)
			} else {
				bad("sgr xqd", u)
			}
		}
	}
}

// A unit past the first of the table is checked too, and Run refuses it before
// the kernels see it.
func TestPipelineRefusesUnitContents(t *testing.T) {
	for name, u := range map[string]LRUnit{
		"set":    {Type: header.RestoreSgrproj, SgrSet: 200},
		"xqd":    {Type: header.RestoreSgrproj, SgrXqd: [2]int8{100, 100}},
		"wiener": {Type: header.RestoreWiener, Wiener: [2][3]int8{{0, 0, 100}}},
		"type":   {Type: header.RestoreSwitchable},
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			seq, fh, in, curr := pipelineFrame(false)
			fh.Lr.UsesLr = true
			fh.Lr.Type[0] = header.RestoreWiener
			in.LR[0].Units[len(in.LR[0].Units)-1] = u
			var p Pipeline
			if _, err := p.Run(seq, fh, in, curr, nil); !errors.Is(err, ErrRestorationUnit) {
				t.Errorf("%s: %v", name, err)
			}
		}()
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

// FuzzPipeline runs the whole chain, superres and every restoration type
// included, on arbitrary samples and parameters inside their legal ranges. It
// must not panic and must keep every output sample within the bit depth.
func FuzzPipeline(f *testing.F) {
	f.Add([]byte{1, 0, 10, 3, 0, 0, 0, 0, 0, 0, 0, 100, 200, 50})
	f.Add([]byte{0, 2, 63, 15, 9, 31, 7, 3, 1, 2, 3, 4, 5, 6, 7, 8})
	f.Add([]byte{1, 1, 0, 0, 255, 255, 255, 255, 255, 255, 255, 255})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 10 {
			return
		}
		superres := data[0]&1 == 1
		bd := []int{8, 10, 12}[int(data[1])%3]
		seq, fh, in, curr := pipelineFrame(superres)
		seq.Color.BitDepth = bd
		fh.LF.Level[0], fh.LF.Level[1] = int(data[2])%64, int(data[2]>>2)%64
		fh.LF.Level[2], fh.LF.Level[3] = int(data[2])%64, int(data[2])%64
		set := data[3] % 16
		xqd := [2]int8{int8(int(data[4])%128 - 96), int8(int(data[5])%128 - 32)}
		w := [2][3]int8{{int8(int(data[6])%16 - 5), int8(int(data[7])%32 - 23), int8(int(data[8])%128 - 17)}, {3, -7, 12}}
		for p := range in.LR {
			for i := range in.LR[p].Units {
				wp, x := w, xqd
				if p > 0 {
					// Tap 0 of a chroma Wiener filter is always 0 (5.11.58).
					wp[0][0], wp[1][0] = 0, 0
				}
				if SgrParams[set][0] == 0 {
					x[0] = 0 // the first weight is 0 when r0 is 0 (5.11.58)
				}
				if SgrParams[set][2] == 0 {
					x[1] = derivedXqd1(int(set), x[0], 0)
				}
				if p == 2 {
					in.LR[p].Units[i] = LRUnit{Type: header.RestoreSgrproj, SgrSet: set, SgrXqd: x}
				} else {
					in.LR[p].Units[i] = LRUnit{Type: header.RestoreWiener, Wiener: wp}
				}
			}
		}
		maxv := uint16(1)<<uint(bd) - 1
		rest := data[9:]
		for p := range curr {
			for i := range curr[p].Pix {
				curr[p].Pix[i] = 0
			}
			for y := 0; y < curr[p].H; y++ {
				for x := 0; x < curr[p].W; x++ {
					v := uint16(rest[(y*curr[p].W+x)%max(len(rest), 1)]) * 17
					curr[p].Pix[y*curr[p].Stride+x] = v & maxv
					if len(rest) > 0 && rest[0]&0x80 != 0 && (x+y)&1 == 0 {
						curr[p].Pix[y*curr[p].Stride+x] = maxv
					}
				}
			}
		}
		var pl Pipeline
		res, err := pl.Run(seq, fh, in, curr, nil)
		if err != nil {
			return
		}
		for p := 0; p < 3; p++ {
			o := res.Output[p]
			for y := 0; y < o.H; y++ {
				for _, v := range o.Pix[y*o.Stride : y*o.Stride+o.W] {
					if v > maxv {
						t.Fatalf("plane %d sample %d beyond %d bits", p, v, bd)
					}
				}
			}
		}
	})
}
