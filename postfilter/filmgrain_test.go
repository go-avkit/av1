package postfilter

import (
	"math/rand"
	"testing"

	"github.com/go-avkit/av1/header"
)

func randomFG(rng *rand.Rand, f Format) *header.FilmGrain {
	fg := &header.FilmGrain{ApplyGrain: true, GrainSeed: uint16(rng.Intn(65536))}
	points := func(n int, vals, scal []uint8) {
		v := 0
		for i := 0; i < n; i++ {
			v += 1 + rng.Intn(255/max(n, 1))
			vals[i] = uint8(min(v, 255))
			scal[i] = uint8(rng.Intn(256))
		}
	}
	fg.NumYPoints = uint8(rng.Intn(15))
	points(int(fg.NumYPoints), fg.PointYValue[:], fg.PointYScaling[:])
	if f.NumPlanes > 1 {
		fg.ChromaScalingFromLuma = rng.Intn(4) == 0
		if !fg.ChromaScalingFromLuma {
			fg.NumCbPoints = uint8(rng.Intn(11))
			fg.NumCrPoints = uint8(rng.Intn(11))
		}
		points(int(fg.NumCbPoints), fg.PointCbValue[:], fg.PointCbScaling[:])
		points(int(fg.NumCrPoints), fg.PointCrValue[:], fg.PointCrScaling[:])
	}
	fg.GrainScalingMinus8 = uint8(rng.Intn(4))
	fg.ArCoeffLag = uint8(rng.Intn(4))
	for i := range fg.ArCoeffsYPlus128 {
		fg.ArCoeffsYPlus128[i] = uint8(118 + rng.Intn(20))
	}
	for i := range fg.ArCoeffsCbPlus128 {
		fg.ArCoeffsCbPlus128[i] = uint8(118 + rng.Intn(20))
		fg.ArCoeffsCrPlus128[i] = uint8(118 + rng.Intn(20))
	}
	fg.ArCoeffShiftMinus6 = uint8(rng.Intn(4))
	fg.GrainScaleShift = uint8(rng.Intn(4))
	fg.CbMult, fg.CbLumaMult, fg.CbOffset = uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint16(rng.Intn(512))
	fg.CrMult, fg.CrLumaMult, fg.CrOffset = uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint16(rng.Intn(512))
	fg.OverlapFlag = rng.Intn(2) == 0
	fg.ClipToRestrictedRange = rng.Intn(2) == 0
	return fg
}

func fgPlanes(f Format, w, h int, rng *rand.Rand) *[3]Plane {
	var ps [3]Plane
	maxV := 1<<uint(f.BitDepth) - 1
	for p := 0; p < f.NumPlanes; p++ {
		pw, ph := w, h
		if p > 0 {
			pw, ph = (w+f.SubX)>>uint(f.SubX), (h+f.SubY)>>uint(f.SubY)
		}
		ps[p] = Plane{Pix: make([]uint16, (pw+3)*(ph+3)), Stride: pw + 3, W: pw, H: ph}
		for i := range ps[p].Pix {
			ps[p].Pix[i] = uint16(rng.Intn(maxV + 1))
		}
	}
	return &ps
}

// applyRef is 7.18.3.5 with the full noiseStripe and noiseImage arrays, in the
// spec's own order, after the shared generate grain and scaling processes.
func (g *Grain) applyRef(fg *header.FilmGrain, f Format, mcIdentity bool, w, h int, out *[3]Plane) {
	g.fg, g.bitDepth, g.subX, g.subY, g.numPlanes, g.w, g.h = fg, f.BitDepth, f.SubX, f.SubY, f.NumPlanes, w, h
	g.rnd = fg.GrainSeed
	center := 128 << uint(f.BitDepth-8)
	g.grainMin, g.grainMax = -center, (256<<uint(f.BitDepth-8))-1-center
	g.generateGrain()
	g.initScaling()
	numStripes := 0
	for y := 0; y < (h+1)/2; y += 16 {
		numStripes++
	}
	sw := w + 48
	var stripes [][3][]int
	for n := 0; n < numStripes; n++ {
		var s [3][]int
		for p := range s {
			s[p] = make([]int, 34*sw)
		}
		stripes = append(stripes, s)
	}
	lumaNum := 0
	for y := 0; y < (h+1)/2; y += 16 {
		g.rnd = fg.GrainSeed
		g.rnd ^= uint16(((lumaNum*37 + 178) & 255) << 8)
		g.rnd ^= uint16((lumaNum*173 + 105) & 255)
		for x := 0; x < (w+1)/2; x += 16 {
			rnd := g.random(8)
			offsetX, offsetY := rnd>>4, rnd&15
			for plane := 0; plane < f.NumPlanes; plane++ {
				psx, psy := 0, 0
				if plane > 0 {
					psx, psy = f.SubX, f.SubY
				}
				pox, poy := 9+offsetX*2, 9+offsetY*2
				if psx == 1 {
					pox = 6 + offsetX
				}
				if psy == 1 {
					poy = 6 + offsetY
				}
				for i := 0; i < 34>>uint(psy); i++ {
					for j := 0; j < 34>>uint(psx); j++ {
						var gv int
						switch plane {
						case 0:
							gv = int(g.luma[(poy+i)*grainW+pox+j])
						case 1:
							gv = int(g.cb[(poy+i)*grainW+pox+j])
						default:
							gv = int(g.cr[(poy+i)*grainW+pox+j])
						}
						if psx == 0 {
							if j < 2 && fg.OverlapFlag && x > 0 {
								old := stripes[lumaNum][plane][i*sw+x*2+j]
								if j == 0 {
									gv = old*27 + gv*17
								} else {
									gv = old*17 + gv*27
								}
								gv = clip3(g.grainMin, g.grainMax, round2(gv, 5))
							}
							stripes[lumaNum][plane][i*sw+x*2+j] = gv
						} else {
							if j == 0 && fg.OverlapFlag && x > 0 {
								old := stripes[lumaNum][plane][i*sw+x+j]
								gv = old*23 + gv*22
								gv = clip3(g.grainMin, g.grainMax, round2(gv, 5))
							}
							stripes[lumaNum][plane][i*sw+x+j] = gv
						}
					}
				}
			}
		}
		lumaNum++
	}
	var noiseImage [3][]int
	for plane := 0; plane < f.NumPlanes; plane++ {
		psx, psy := 0, 0
		if plane > 0 {
			psx, psy = f.SubX, f.SubY
		}
		pw, ph := (w+psx)>>uint(psx), (h+psy)>>uint(psy)
		noiseImage[plane] = make([]int, pw*ph)
		for y := 0; y < ph; y++ {
			ln := y >> uint(5-psy)
			i := y - ln<<uint(5-psy)
			for x := 0; x < pw; x++ {
				gv := stripes[ln][plane][i*sw+x]
				if psy == 0 {
					if i < 2 && ln > 0 && fg.OverlapFlag {
						old := stripes[ln-1][plane][(i+32)*sw+x]
						if i == 0 {
							gv = old*27 + gv*17
						} else {
							gv = old*17 + gv*27
						}
						gv = clip3(g.grainMin, g.grainMax, round2(gv, 5))
					}
				} else if i < 1 && ln > 0 && fg.OverlapFlag {
					old := stripes[ln-1][plane][(i+16)*sw+x]
					gv = old*23 + gv*22
					gv = clip3(g.grainMin, g.grainMax, round2(gv, 5))
				}
				noiseImage[plane][y*pw+x] = gv
			}
		}
	}
	bd := uint(f.BitDepth - 8)
	minValue, maxLuma, maxChroma := 0, (256<<bd)-1, (256<<bd)-1
	if fg.ClipToRestrictedRange {
		minValue, maxLuma, maxChroma = 16<<bd, 235<<bd, 240<<bd
		if mcIdentity {
			maxChroma = maxLuma
		}
	}
	scalingShift := uint(fg.GrainScalingMinus8) + 8
	maxPix := 1<<uint(f.BitDepth) - 1
	if f.NumPlanes > 1 {
		pw := (w + f.SubX) >> uint(f.SubX)
		for y := 0; y < (h+f.SubY)>>uint(f.SubY); y++ {
			for x := 0; x < pw; x++ {
				lumaX, lumaY := x<<uint(f.SubX), y<<uint(f.SubY)
				lumaNextX := min(lumaX+1, w-1)
				averageLuma := int(out[0].Pix[lumaY*out[0].Stride+lumaX])
				if f.SubX == 1 {
					averageLuma = round2(int(out[0].Pix[lumaY*out[0].Stride+lumaX])+int(out[0].Pix[lumaY*out[0].Stride+lumaNextX]), 1)
				}
				for plane := 1; plane <= 2; plane++ {
					np, mult, lm, off := fg.NumCbPoints, int(fg.CbMult), int(fg.CbLumaMult), int(fg.CbOffset)
					if plane == 2 {
						np, mult, lm, off = fg.NumCrPoints, int(fg.CrMult), int(fg.CrLumaMult), int(fg.CrOffset)
					}
					if np == 0 && !fg.ChromaScalingFromLuma {
						continue
					}
					orig := int(out[plane].Pix[y*out[plane].Stride+x])
					merged := averageLuma
					if !fg.ChromaScalingFromLuma {
						combined := averageLuma*(lm-128) + orig*(mult-128)
						merged = clip3(0, maxPix, (combined>>6)+((off-256)<<bd))
					}
					noise := round2(g.scaleLut(plane, merged)*noiseImage[plane][y*pw+x], scalingShift)
					out[plane].Pix[y*out[plane].Stride+x] = uint16(clip3(minValue, maxChroma, orig+noise))
				}
			}
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			orig := int(out[0].Pix[y*out[0].Stride+x])
			noise := round2(g.scaleLut(0, orig)*noiseImage[0][y*w+x], scalingShift)
			if fg.NumYPoints > 0 {
				out[0].Pix[y*out[0].Stride+x] = uint16(clip3(minValue, maxLuma, orig+noise))
			}
		}
	}
}

func clonePlanes(ps *[3]Plane) *[3]Plane {
	var c [3]Plane
	for p := range ps {
		c[p] = ps[p]
		c[p].Pix = append([]uint16(nil), ps[p].Pix...)
	}
	return &c
}

func TestFilmGrainMatchesFullArraySpec(t *testing.T) {
	formats := []Format{{3, 1, 1, 8}, {3, 1, 1, 10}, {3, 0, 0, 8}, {3, 1, 0, 12}, {1, 0, 0, 8}, {1, 0, 0, 10}}
	rng := rand.New(rand.NewSource(7))
	var g Grain
	for n := 0; n < 60; n++ {
		f := formats[n%len(formats)]
		w, h := 1+rng.Intn(150), 1+rng.Intn(140)
		fg := randomFG(rng, f)
		if n%5 == 0 {
			fg.NumYPoints = 0
		}
		mcI := rng.Intn(2) == 0
		src := fgPlanes(f, w, h, rng)
		want, got := clonePlanes(src), clonePlanes(src)
		var ref Grain
		ref.applyRef(fg, f, mcI, w, h, want)
		if err := g.Apply(fg, f, mcI, w, h, got); err != nil {
			t.Fatal(err)
		}
		for p := 0; p < f.NumPlanes; p++ {
			for i := range want[p].Pix {
				if want[p].Pix[i] != got[p].Pix[i] {
					t.Fatalf("n=%d %+v %dx%d plane %d sample %d: %d want %d", n, f, w, h, p, i, got[p].Pix[i], want[p].Pix[i])
				}
			}
		}
	}
}

func TestFilmGrainChangesPicture(t *testing.T) {
	f := Format{3, 1, 1, 8}
	rng := rand.New(rand.NewSource(3))
	fg := randomFG(rng, f)
	fg.NumYPoints, fg.PointYValue[0], fg.PointYScaling[0] = 1, 0, 200
	fg.ClipToRestrictedRange = false
	src := fgPlanes(f, 64, 64, rng)
	got := clonePlanes(src)
	var g Grain
	if err := g.Apply(fg, f, false, 64, 64, got); err != nil {
		t.Fatal(err)
	}
	diff := 0
	for i := range src[0].Pix {
		if src[0].Pix[i] != got[0].Pix[i] {
			diff++
		}
	}
	if diff < len(src[0].Pix)/4 {
		t.Fatalf("only %d samples changed", diff)
	}
	fg.NumYPoints = 0
	fg.NumCbPoints, fg.NumCrPoints, fg.ChromaScalingFromLuma = 0, 0, false
	same := clonePlanes(src)
	if err := g.Apply(fg, f, false, 64, 64, same); err != nil {
		t.Fatal(err)
	}
	for p := 0; p < 3; p++ {
		for i := range src[p].Pix {
			if src[p].Pix[i] != same[p].Pix[i] {
				t.Fatalf("no points: plane %d changed", p)
			}
		}
	}
}

func TestFilmGrainRandom(t *testing.T) {
	var g Grain
	g.rnd = 1
	if v := g.random(8); v != 128 || g.rnd != 32768 {
		t.Fatalf("%d %d", v, g.rnd)
	}
	// bit = r ^ r>>1 ^ r>>3 ^ r>>12 for r = 0x8001 is 1 ^ 0 ^ 0 ^ 0 = 1.
	g.rnd = 0x8001
	if v := g.random(11); g.rnd != 0xc000 || v != 0xc000>>5 {
		t.Fatalf("%d %x", v, g.rnd)
	}
}

func TestFilmGrainScalingLut(t *testing.T) {
	var g Grain
	fg := &header.FilmGrain{NumYPoints: 3}
	fg.PointYValue[0], fg.PointYScaling[0] = 64, 10
	fg.PointYValue[1], fg.PointYScaling[1] = 192, 138
	fg.PointYValue[2], fg.PointYScaling[2] = 200, 20
	g.fg, g.numPlanes, g.bitDepth = fg, 1, 8
	g.initScaling()
	cases := map[int]int32{0: 10, 63: 10, 64: 10, 128: 74, 191: 137, 192: 138, 196: 79, 199: 35, 200: 20, 255: 20}
	for x, want := range cases {
		if g.lut[0][x] != want {
			t.Errorf("lut[%d] = %d want %d", x, g.lut[0][x], want)
		}
	}
	// 10 bit interpolation between table entries.
	g.bitDepth = 10
	if v, want := g.scaleLut(0, 4*128+2), 74+round2((int(g.lut[0][129])-74)*2, 2); v != want {
		t.Errorf("scaleLut = %d want %d", v, want)
	}
	if v := g.scaleLut(0, 1023); v != 20 {
		t.Errorf("scaleLut(1023) = %d", v)
	}
	g.bitDepth = 12
	if v, want := g.scaleLut(0, 16*100+8), 46+round2((int(g.lut[0][101])-46)*8, 4); v != want || v != 47 {
		t.Errorf("12 bit scaleLut = %d want %d", v, want)
	}
	// Without points the table is all zero, including stale content.
	g.lut[0][5] = 9
	g.fg = &header.FilmGrain{}
	g.initScaling()
	if g.lut[0][5] != 0 {
		t.Error("lut not cleared")
	}
}

func TestFilmGrainValidate(t *testing.T) {
	f := Format{3, 1, 1, 8}
	ok := &header.FilmGrain{}
	if err := ValidateFilmGrain(ok, f); err != nil {
		t.Fatal(err)
	}
	bad := []func(*header.FilmGrain, *Format){
		func(g *header.FilmGrain, f *Format) { f.BitDepth = 9 },
		func(g *header.FilmGrain, f *Format) { f.NumPlanes = 2 },
		func(g *header.FilmGrain, f *Format) { f.NumPlanes = 0 },
		func(g *header.FilmGrain, f *Format) { g.NumYPoints = 15 },
		func(g *header.FilmGrain, f *Format) { g.NumCbPoints = 11 },
		func(g *header.FilmGrain, f *Format) { g.NumCrPoints = 11 },
		func(g *header.FilmGrain, f *Format) { g.NumYPoints = 2 },
		func(g *header.FilmGrain, f *Format) { g.NumCbPoints, g.PointCbValue[1] = 2, 1; g.PointCbValue[0] = 1 },
		func(g *header.FilmGrain, f *Format) { g.NumCrPoints = 2 },
		func(g *header.FilmGrain, f *Format) { g.ArCoeffLag = 4 },
		func(g *header.FilmGrain, f *Format) { g.ArCoeffShiftMinus6 = 4 },
		func(g *header.FilmGrain, f *Format) { g.GrainScaleShift = 4 },
		func(g *header.FilmGrain, f *Format) { g.GrainScalingMinus8 = 4 },
		func(g *header.FilmGrain, f *Format) { g.CbOffset = 512 },
		func(g *header.FilmGrain, f *Format) { g.CrOffset = 512 },
	}
	for i, mut := range bad {
		g, ff := *ok, f
		mut(&g, &ff)
		if err := ValidateFilmGrain(&g, ff); err != ErrFilmGrain {
			t.Errorf("case %d: %v", i, err)
		}
	}
	// Strictly increasing is required, equal is refused, increasing accepted.
	g := header.FilmGrain{NumYPoints: 2}
	g.PointYValue[1] = 1
	if err := ValidateFilmGrain(&g, f); err != nil {
		t.Errorf("increasing: %v", err)
	}
}

func TestFilmGrainValidateCountsWithValidPoints(t *testing.T) {
	// Counts one past the array sizes, with increasing points so that only the
	// count check can refuse them.
	f := Format{3, 1, 1, 8}
	inc := func(v []uint8) {
		for i := range v {
			v[i] = uint8(i + 1)
		}
	}
	var g header.FilmGrain
	inc(g.PointYValue[:])
	g.NumYPoints = 15
	if err := ValidateFilmGrain(&g, f); err != ErrFilmGrain {
		t.Errorf("15 luma points: %v", err)
	}
	g = header.FilmGrain{}
	inc(g.PointCbValue[:])
	g.NumCbPoints = 11
	if err := ValidateFilmGrain(&g, f); err != ErrFilmGrain {
		t.Errorf("11 cb points: %v", err)
	}
	g = header.FilmGrain{}
	inc(g.PointCrValue[:])
	g.NumCrPoints = 11
	if err := ValidateFilmGrain(&g, f); err != ErrFilmGrain {
		t.Errorf("11 cr points: %v", err)
	}
}

func TestFilmGrainMonoLeavesChromaGrainUntouched(t *testing.T) {
	f := Format{1, 0, 0, 8}
	fg := &header.FilmGrain{GrainSeed: 99, NumYPoints: 1, NumCbPoints: 1, NumCrPoints: 1}
	src := fgPlanes(f, 16, 16, rand.New(rand.NewSource(2)))
	var g Grain
	if err := g.Apply(fg, f, false, 16, 16, src); err != nil {
		t.Fatal(err)
	}
	for i := range g.cb {
		if g.cb[i] != 0 || g.cr[i] != 0 {
			t.Fatal("chroma grain generated for a monochrome picture")
		}
	}
}

func TestFilmGrainApplyRefusals(t *testing.T) {
	f := Format{3, 1, 1, 8}
	rng := rand.New(rand.NewSource(1))
	src := fgPlanes(f, 16, 16, rng)
	var g Grain
	fg := &header.FilmGrain{}
	if err := g.Apply(fg, f, false, 0, 16, src); err != ErrFilmGrain {
		t.Errorf("w=0: %v", err)
	}
	if err := g.Apply(fg, f, false, 16, 0, src); err != ErrFilmGrain {
		t.Errorf("h=0: %v", err)
	}
	if err := g.Apply(fg, f, false, 17, 16, src); err != ErrFilmGrain {
		t.Errorf("luma too narrow: %v", err)
	}
	if err := g.Apply(fg, f, false, 16, 17, src); err != ErrFilmGrain {
		t.Errorf("luma too short: %v", err)
	}
	src[1].W = 7
	if err := g.Apply(fg, f, false, 16, 16, src); err != ErrFilmGrain {
		t.Errorf("chroma too narrow: %v", err)
	}
	src[1].W, src[1].H = 8, 7
	if err := g.Apply(fg, f, false, 16, 16, src); err != ErrFilmGrain {
		t.Errorf("chroma too short: %v", err)
	}
	src[1].H = 8
	if err := g.Apply(fg, f, false, 16, 16, src); err != nil {
		t.Errorf("valid: %v", err)
	}
	bad := &header.FilmGrain{ArCoeffLag: 9}
	if err := g.Apply(bad, f, false, 16, 16, src); err != ErrFilmGrain {
		t.Errorf("bad params: %v", err)
	}
}

func TestFilmGrainNoAllocs(t *testing.T) {
	f := Format{3, 1, 1, 10}
	rng := rand.New(rand.NewSource(5))
	fg := randomFG(rng, f)
	fg.NumYPoints = 1
	src := fgPlanes(f, 100, 70, rng)
	var g Grain
	if err := g.Apply(fg, f, false, 100, 70, src); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(5, func() { _ = g.Apply(fg, f, false, 100, 70, src) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}
