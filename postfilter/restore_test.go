package postfilter

import (
	"math/rand"
	"testing"

	"github.com/go-avkit/av1/header"
)

func newPlanes(f Format, fh *header.FrameHeader, fill func(plane, y, x int) int) *[3]Plane {
	var ps [3]Plane
	for p := 0; p < f.NumPlanes; p++ {
		w, h := PlaneDims(fh, f, p)
		ps[p] = Plane{Pix: make([]uint16, (w+8)*(h+8)), Stride: w + 8, W: w, H: h}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				ps[p].Pix[y*ps[p].Stride+x] = uint16(fill(p, y, x))
			}
		}
	}
	return &ps
}

func samePlanes(t *testing.T, f Format, fh *header.FrameHeader, a, b *[3]Plane, what string) {
	t.Helper()
	for p := 0; p < f.NumPlanes; p++ {
		w, h := PlaneDims(fh, f, p)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if a[p].Pix[y*a[p].Stride+x] != b[p].Pix[y*b[p].Stride+x] {
					t.Fatalf("%s: plane %d (%d,%d): %d vs %d", what, p, y, x, a[p].Pix[y*a[p].Stride+x], b[p].Pix[y*b[p].Stride+x])
				}
			}
		}
	}
}

func lrSetup(w, h int, f Format, unit [3]int, types [3]uint8) (*header.FrameHeader, *Info) {
	fh := &header.FrameHeader{UpscaledWidth: w, FrameWidth: w, FrameHeight: h}
	fh.Lr.UsesLr = true
	fh.Lr.Type = types
	in := NewInfo((h+7)/8*2, (w+7)/8*2)
	for p := 0; p < f.NumPlanes; p++ {
		pw, ph := PlaneDims(fh, f, p)
		lp := &in.LR[p]
		lp.UnitSize = unit[p]
		lp.UnitCols = max((pw+unit[p]/2)/unit[p], 1)
		lp.UnitRows = max((ph+unit[p]/2)/unit[p], 1)
		lp.Units = make([]LRUnit, lp.UnitRows*lp.UnitCols)
	}
	return fh, in
}

func TestWienerCoeff(t *testing.T) {
	got := wienerCoeff([3]int8{-5, 10, -20})
	want := [7]int{-5, 10, -20, 128 - 2*(-5+10-20), -20, 10, -5}
	if got != want {
		t.Fatalf("%v want %v", got, want)
	}
}

func TestRestoreIdentityAndCopy(t *testing.T) {
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	rng := rand.New(rand.NewSource(1))
	fh, in := lrSetup(75, 50, f, [3]int{64, 32, 32}, [3]uint8{header.RestoreWiener, header.RestoreSgrproj, header.RestoreNone})
	for i := range in.LR[0].Units {
		in.LR[0].Units[i] = LRUnit{Type: header.RestoreWiener}
	}
	for i := range in.LR[1].Units {
		in.LR[1].Units[i] = LRUnit{Type: header.RestoreSgrproj, SgrSet: 14}
	}
	cdef := newPlanes(f, fh, func(p, y, x int) int { return rng.Intn(256) })
	cur := newPlanes(f, fh, func(p, y, x int) int { return rng.Intn(256) })
	out := newPlanes(f, fh, func(p, y, x int) int { return 7 })
	var r Restorer
	r.Restore(fh, f, in, cur, cdef, out)
	samePlanes(t, f, fh, out, cdef, "identity filters")

	fh.Lr.UsesLr = false
	in.LR[0].Units[0].Wiener[0] = [3]int8{9, 9, 9}
	out = newPlanes(f, fh, func(p, y, x int) int { return 7 })
	r.Restore(fh, f, in, cur, cdef, out)
	samePlanes(t, f, fh, out, cdef, "no lr")
}

// restoreRef is the loop over 4x4 blocks of 7.17 and 7.17.1.
func restoreRef(fh *header.FrameHeader, f Format, in *Info, cur, cdef, lr *[3]Plane) {
	var r refRestorer
	for y := 0; y < fh.FrameHeight; y += 4 {
		for x := 0; x < fh.UpscaledWidth; x += 4 {
			for plane := 0; plane < f.NumPlanes; plane++ {
				if fh.Lr.Type[plane] == header.RestoreNone {
					continue
				}
				subX, subY := 0, 0
				if plane > 0 {
					subX, subY = f.SubX, f.SubY
				}
				row, col := y>>2, x>>2
				stripe := (row*4 + 8) / 64
				b := lrBlock{cur: &cur[plane], cdef: &cdef[plane], bitDepth: f.BitDepth}
				b.stripeStart = (-8 + stripe*64) >> uint(subY)
				b.stripeEnd = b.stripeStart + (64 >> uint(subY)) - 1
				lp := &in.LR[plane]
				unitRow := min(lp.UnitRows-1, ((row*4+8)>>uint(subY))/lp.UnitSize)
				unitCol := min(lp.UnitCols-1, (col*4>>uint(subX))/lp.UnitSize)
				pw, ph := PlaneDims(fh, f, plane)
				b.planeEndX, b.planeEndY = pw-1, ph-1
				bx, by := col*4>>uint(subX), row*4>>uint(subY)
				w := min(4>>uint(subX), b.planeEndX-bx+1)
				h := min(4>>uint(subY), b.planeEndY-by+1)
				u := &lp.Units[unitRow*lp.UnitCols+unitCol]
				switch u.Type {
				case header.RestoreWiener:
					r.wiener(&b, &lr[plane], u, bx, by, w, h)
				case header.RestoreSgrproj:
					r.selfGuided(&b, &lr[plane], u, bx, by, w, h)
				}
			}
		}
	}
}

// TestRestoreUnit256PositiveW0 compares the kernel path with the scalar spec
// oracle at the largest unit size lr_params can declare (256, so blocks of up
// to 1.5 * 256 = 384 samples at the right edge) with Wiener filters whose
// outermost tap (W0) is positive, up to its maximum 10 (wiener_taps_max).
func TestRestoreUnit256PositiveW0(t *testing.T) {
	taps := [][2][3]int8{
		{{10, 8, 46}, {10, 8, 46}},
		{{1, -23, -17}, {7, 0, 20}},
		{{5, -9, 30}, {-5, -23, -17}},
	}
	cases := []struct {
		w, h int
		f    Format
	}{
		{380, 70, Format{3, 1, 1, 8}},   // one unit of 380 samples, below the 384 bound
		{520, 140, Format{3, 1, 1, 10}}, // 256 and 264 samples
		{300, 67, Format{1, 0, 0, 8}},
		{512, 66, Format{1, 0, 0, 10}},
	}
	for ci, c := range cases {
		rng := rand.New(rand.NewSource(int64(100 + ci)))
		fh, in := lrSetup(c.w, c.h, c.f, [3]int{256, 128, 128}, [3]uint8{header.RestoreSwitchable, header.RestoreSwitchable, header.RestoreSwitchable})
		if err := checkRestorationUnits(fh, c.f, in); err != nil {
			t.Fatalf("case %d: %v", ci, err)
		}
		for p := 0; p < c.f.NumPlanes; p++ {
			for i := range in.LR[p].Units {
				u := &in.LR[p].Units[i]
				u.Type = header.RestoreWiener
				if i%3 == 2 {
					u.Type = header.RestoreSgrproj
					u.SgrSet = uint8(rng.Intn(16))
					u.SgrXqd = [2]int8{int8(rng.Intn(96) - 96), int8(rng.Intn(128) - 32)}
				}
				u.Wiener = taps[(i+p)%len(taps)]
				if p > 0 {
					u.Wiener[0][0], u.Wiener[1][0] = 0, 0
				}
			}
		}
		maxV := 1<<uint(c.f.BitDepth) - 1
		fill := func(p, y, x int) int { return (x*5 + y*3 + rng.Intn(maxV/3+1) + p*11) & maxV }
		cdef := newPlanes(c.f, fh, fill)
		cur := newPlanes(c.f, fh, fill)
		want := newPlanes(c.f, fh, func(p, y, x int) int { return int(cdef[p].Pix[y*cdef[p].Stride+x]) })
		restoreRef(fh, c.f, in, cur, cdef, want)
		got := newPlanes(c.f, fh, func(p, y, x int) int { return 0 })
		var r Restorer
		r.Restore(fh, c.f, in, cur, cdef, got)
		samePlanes(t, c.f, fh, got, want, "unit 256")
		changed := false
		for y := 0; y < want[0].H && !changed; y++ {
			for x := 0; x < want[0].W; x++ {
				if want[0].Pix[y*want[0].Stride+x] != cdef[0].Pix[y*cdef[0].Stride+x] {
					changed = true
					break
				}
			}
		}
		if !changed {
			t.Fatalf("case %d: the filters changed nothing", ci)
		}
	}
}

func TestRestoreMatchesBlockwiseSpec(t *testing.T) {
	cases := []struct {
		w, h int
		f    Format
		unit [3]int
	}{
		{100, 70, Format{3, 1, 1, 8}, [3]int{64, 32, 32}},
		{131, 150, Format{3, 1, 1, 10}, [3]int{64, 64, 64}},
		{70, 133, Format{3, 0, 0, 8}, [3]int{128, 64, 64}},
		{67, 90, Format{3, 1, 0, 12}, [3]int{64, 64, 64}},
		{40, 41, Format{1, 0, 0, 8}, [3]int{64, 64, 64}},
	}
	for ci, c := range cases {
		rng := rand.New(rand.NewSource(int64(ci)))
		fh, in := lrSetup(c.w, c.h, c.f, c.unit, [3]uint8{header.RestoreSwitchable, header.RestoreSwitchable, header.RestoreSwitchable})
		for p := 0; p < c.f.NumPlanes; p++ {
			for i := range in.LR[p].Units {
				u := &in.LR[p].Units[i]
				u.Type = uint8(rng.Intn(3))
				for k := 0; k < 3; k++ {
					u.Wiener[0][k] = int8(rng.Intn(40) - 20)
					u.Wiener[1][k] = int8(rng.Intn(40) - 20)
				}
				if p > 0 {
					u.Wiener[0][0], u.Wiener[1][0] = 0, 0
				}
				u.SgrSet = uint8(rng.Intn(16))
				u.SgrXqd = [2]int8{int8(rng.Intn(96) - 96), int8(rng.Intn(128) - 32)}
			}
		}
		maxV := 1<<uint(c.f.BitDepth) - 1
		fill := func(p, y, x int) int { return (x*7 + y*3 + rng.Intn(maxV/4+1) + p*5) & maxV }
		cdef := newPlanes(c.f, fh, fill)
		cur := newPlanes(c.f, fh, fill)
		want := newPlanes(c.f, fh, func(p, y, x int) int { return int(cdef[p].Pix[y*cdef[p].Stride+x]) })
		restoreRef(fh, c.f, in, cur, cdef, want)
		got := newPlanes(c.f, fh, func(p, y, x int) int { return 0 })
		var r Restorer
		r.Restore(fh, c.f, in, cur, cdef, got)
		samePlanes(t, c.f, fh, got, want, "case")
		changed := false
		for p := 0; p < c.f.NumPlanes && !changed; p++ {
			for y := 0; y < want[p].H && !changed; y++ {
				for x := 0; x < want[p].W; x++ {
					if want[p].Pix[y*want[p].Stride+x] != cdef[p].Pix[y*cdef[p].Stride+x] {
						changed = true
						break
					}
				}
			}
		}
		if !changed {
			t.Fatalf("case %d: the filters changed nothing", ci)
		}
	}
}

func TestRestoreStripeUsesPreCdefOutside(t *testing.T) {
	// Luma 8-bit, one Wiener unit. Rows of cur differ from rows of cdef; the
	// output of the first row of stripe 1 (y = 56) reads cur above y = 56 and
	// at most two lines up.
	f := Format{NumPlanes: 1, BitDepth: 8}
	fh, in := lrSetup(16, 128, f, [3]int{256}, [3]uint8{header.RestoreWiener})
	in.LR[0].Units[0] = LRUnit{Type: header.RestoreWiener, Wiener: [2][3]int8{{0, 0, 0}, {0, 0, 0}}}
	in.LR[0].Units[0].Wiener[0] = [3]int8{3, 0, 0} // vertical taps at +-3
	cdef := newPlanes(f, fh, func(p, y, x int) int { return 100 })
	cur := newPlanes(f, fh, func(p, y, x int) int { return 100 + y })
	out := newPlanes(f, fh, func(p, y, x int) int { return 0 })
	var r Restorer
	r.Restore(fh, f, in, cur, cdef, out)
	// y=56 is in stripe 1 (starts at 56): rows 53 and 54..55 lie above. Tap -3
	// (row 53) is replaced by row 54 of cur; tap +3 (row 59) comes from cdef.
	cur54 := int(cur[0].Pix[54*cur[0].Stride])
	want := round2(3*cur54+(128-6)*100+3*100, 7)
	if got := int(out[0].Pix[56*out[0].Stride]); got != want {
		t.Fatalf("stripe edge: got %d want %d", got, want)
	}
	// y=55 is in stripe 0 (ends at 55): rows below come from cur, at most 2 down.
	cur57 := int(cur[0].Pix[57*cur[0].Stride])
	want = round2(3*100+(128-6)*100+3*cur57, 7)
	if got := int(out[0].Pix[55*out[0].Stride]); got != want {
		t.Fatalf("stripe edge below: got %d want %d", got, want)
	}
}

func TestSgrFlatPlane(t *testing.T) {
	f := Format{NumPlanes: 1, BitDepth: 10}
	fh, in := lrSetup(20, 20, f, [3]int{64}, [3]uint8{header.RestoreSgrproj})
	for set := 0; set < 16; set++ {
		in.LR[0].Units[0] = LRUnit{Type: header.RestoreSgrproj, SgrSet: uint8(set), SgrXqd: [2]int8{-30, 40}}
		flat := newPlanes(f, fh, func(p, y, x int) int { return 600 })
		out := newPlanes(f, fh, func(p, y, x int) int { return 0 })
		var r Restorer
		r.Restore(fh, f, in, flat, flat, out)
		for y := 0; y < 20; y++ {
			for x := 0; x < 20; x++ {
				if v := out[0].Pix[y*out[0].Stride+x]; v < 599 || v > 601 {
					t.Fatalf("set %d (%d,%d): %d", set, y, x, v)
				}
			}
		}
	}
}

// TestSgrExtremeRange puts a 0 half beside a bdMax half, where the box sums
// and their products are largest (spec/kernels-S4.md section 5.2): far from
// the edge each half must stay flat, which a 32-bit overflow would break.
func TestSgrExtremeRange(t *testing.T) {
	for _, bd := range []int{8, 10, 12} {
		bdMax := 1<<uint(bd) - 1
		f := Format{NumPlanes: 1, BitDepth: bd}
		fh, in := lrSetup(64, 32, f, [3]int{64}, [3]uint8{header.RestoreSgrproj})
		for set := 0; set < 16; set++ {
			in.LR[0].Units[0] = LRUnit{Type: header.RestoreSgrproj, SgrSet: uint8(set), SgrXqd: [2]int8{-96, 31}}
			a := newPlanes(f, fh, func(p, y, x int) int {
				if x < 32 {
					return 0
				}
				return bdMax
			})
			out := newPlanes(f, fh, func(p, y, x int) int { return 0 })
			var r Restorer
			r.Restore(fh, f, in, a, a, out)
			for y := 0; y < 32; y++ {
				for x := 0; x < 64; x++ {
					v := int(out[0].Pix[y*out[0].Stride+x])
					if v < 0 || v > bdMax {
						t.Fatalf("bd %d set %d (%d,%d): %d out of range", bd, set, y, x, v)
					}
					switch {
					case x < 24 && v > bdMax/64:
						t.Fatalf("bd %d set %d (%d,%d): %d in the 0 half", bd, set, y, x, v)
					case x >= 40 && v < bdMax-bdMax/64:
						t.Fatalf("bd %d set %d (%d,%d): %d in the max half", bd, set, y, x, v)
					}
				}
			}
		}
	}
}

func TestRestoreNoAllocs(t *testing.T) {
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	fh, in := lrSetup(80, 80, f, [3]int{64, 32, 32}, [3]uint8{header.RestoreSwitchable, header.RestoreSwitchable, header.RestoreSwitchable})
	for p := 0; p < 3; p++ {
		for i := range in.LR[p].Units {
			in.LR[p].Units[i] = LRUnit{Type: uint8(1 + i&1), SgrSet: uint8(i), SgrXqd: [2]int8{-20, 30}}
		}
	}
	a := newPlanes(f, fh, func(p, y, x int) int { return (x ^ y) & 255 })
	out := newPlanes(f, fh, func(p, y, x int) int { return 0 })
	var r Restorer
	r.Restore(fh, f, in, a, a, out)
	if n := testing.AllocsPerRun(5, func() { r.Restore(fh, f, in, a, a, out) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}

func TestUpscale(t *testing.T) {
	f := Format{NumPlanes: 1, BitDepth: 8}
	fh := &header.FrameHeader{FrameWidth: 8, UpscaledWidth: 16, FrameHeight: 2, MiCols: 2}
	src := newPlanes(f, &header.FrameHeader{UpscaledWidth: 8, FrameHeight: 2}, func(p, y, x int) int { return 10*x + y })
	dst := newPlanes(f, fh, func(p, y, x int) int { return 0 })
	Upscale(fh, f, src, dst)
	// Hand derivation of x = 0: stepX 8192, initialSubpelX 12417, srcX -3967,
	// srcXPx -1, phase 48.
	sum := 0
	for k := 0; k < 8; k++ {
		sum += int(src[0].Pix[clip3(0, 7, -1+k-3)]) * int(UpscaleFilter[48][k])
	}
	if got, want := int(dst[0].Pix[0]), clip3(0, 255, round2(sum, 7)); got != want {
		t.Fatalf("x=0: %d want %d", got, want)
	}
	// A constant row stays constant: every filter phase sums to 128.
	flat := newPlanes(f, &header.FrameHeader{UpscaledWidth: 8, FrameHeight: 2}, func(p, y, x int) int { return 77 })
	Upscale(fh, f, flat, dst)
	for x := 0; x < 16; x++ {
		if dst[0].Pix[x] != 77 || dst[0].Pix[dst[0].Stride+x] != 77 {
			t.Fatalf("flat x=%d: %d", x, dst[0].Pix[x])
		}
	}
	// Clipping: an overshooting filter result is clipped to the bit depth.
	sharp := newPlanes(f, &header.FrameHeader{UpscaledWidth: 8, FrameHeight: 2}, func(p, y, x int) int { return 255 * (x & 1) })
	Upscale(fh, f, sharp, dst)
	seen := map[uint16]bool{}
	for x := 0; x < 16; x++ {
		seen[dst[0].Pix[x]] = true
	}
	if !seen[0] || !seen[255] {
		t.Fatalf("expected both clip bounds, got %v", seen)
	}
}

func TestUpscaleChromaDims(t *testing.T) {
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	fh := &header.FrameHeader{FrameWidth: 33, UpscaledWidth: 65, FrameHeight: 9}
	if w, h := PlaneDims(fh, f, 1); w != 33 || h != 5 {
		t.Fatalf("%d x %d", w, h)
	}
	if w, h := PlaneDims(fh, f, 0); w != 65 || h != 9 {
		t.Fatalf("%d x %d", w, h)
	}
}
