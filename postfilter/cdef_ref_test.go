package postfilter

import (
	"math/rand"
	"testing"
)

// constrainRef is the constrain function of 7.15.3 written as the
// specification states it, with the early return for a zero threshold.
func constrainRef(diff, threshold, damping int) int {
	if threshold == 0 {
		return 0
	}
	dampingAdj := max(0, damping-floorLog2(threshold))
	v := clip3(0, abs(diff), threshold-(abs(diff)>>uint(dampingAdj)))
	if diff < 0 {
		return -v
	}
	return v
}

// cdefFilterRef is the CDEF filter process (7.15.3) transcribed from the
// specification, sample by sample with cdef_get_at as a function. It is the
// oracle of the optimised cdefFilter.
func cdefFilterRef(f Format, in *Info, src, dst *[3]Plane, plane, r, c, priStr, secStr, damping, dir int) {
	coeffShift := uint(f.BitDepth - 8)
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.SubX, f.SubY
	}
	x0, y0 := (c*4)>>uint(subX), (r*4)>>uint(subY)
	w, h := 8>>uint(subX), 8>>uint(subY)
	s, d := &src[plane], &dst[plane]
	get := func(i, j, dir, k, sign int) (int, bool) {
		y := y0 + i + sign*int(CdefDirections[dir][k][0])
		x := x0 + j + sign*int(CdefDirections[dir][k][1])
		cr, cc := (y<<uint(subY))>>2, (x<<uint(subX))>>2
		if cc >= 0 && cc < in.MiCols && cr >= 0 && cr < in.MiRows {
			return int(s.Pix[y*s.Stride+x]), true
		}
		return 0, false
	}
	t := (priStr >> coeffShift) & 1
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			sum := 0
			x := int(s.Pix[(y0+i)*s.Stride+x0+j])
			mx, mn := x, x
			for k := 0; k < 2; k++ {
				for sign := -1; sign <= 1; sign += 2 {
					if p, ok := get(i, j, dir, k, sign); ok {
						sum += cdefPriTaps[t][k] * constrainRef(p-x, priStr, damping)
						mx, mn = max(p, mx), min(p, mn)
					}
					for dirOff := -2; dirOff <= 2; dirOff += 4 {
						if sv, ok := get(i, j, (dir+dirOff)&7, k, sign); ok {
							sum += cdefSecTaps[t][k] * constrainRef(sv-x, secStr, damping)
							mx, mn = max(sv, mx), min(sv, mn)
						}
					}
				}
			}
			neg := 0
			if sum < 0 {
				neg = 1
			}
			d.Pix[(y0+i)*d.Stride+x0+j] = uint16(clip3(mn, mx, x+((8+sum-neg)>>4)))
		}
	}
}

func TestConstrainMatchesSpec(t *testing.T) {
	for th := 0; th <= 80; th++ {
		for damping := 1; damping <= 9; damping++ {
			for diff := -1100; diff <= 1100; diff += 7 {
				if got, want := constrain(diff, th, damping), constrainRef(diff, th, damping); got != want {
					t.Fatalf("constrain(%d,%d,%d) = %d, want %d", diff, th, damping, got, want)
				}
			}
		}
	}
}

// A zero threshold needs the whole damping as its shift (the spec returns
// before using it), and constrainWith then yields 0 for any difference.
func TestConstrainShiftZeroThreshold(t *testing.T) {
	for damping := 1; damping <= 9; damping++ {
		if got := constrainShift(0, damping); got != damping {
			t.Fatalf("constrainShift(0,%d) = %d", damping, got)
		}
		if got := constrainShift(1, damping); got != damping {
			t.Fatalf("constrainShift(1,%d) = %d", damping, got)
		}
	}
}

// cdefRandomFrame fills the planes of a frame with noisy samples of the bit
// depth, so that constrain sees every regime.
func cdefRandomFrame(rng *rand.Rand, miRows, miCols int, f Format) (*Info, *[3]Plane) {
	in, src, _, _ := testFrame(miRows, miCols, func(y, x int) int { return 0 })
	for p := 0; p < f.NumPlanes; p++ {
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = f.SubX, f.SubY
		}
		w, h := (miCols*4)>>uint(subX), (miRows*4)>>uint(subY)
		src[p] = Plane{Pix: make([]uint16, (w+64)*(h+64)), Stride: w + 64, W: w, H: h}
		top := 1 << uint(f.BitDepth)
		smooth := rng.Intn(2) == 0
		for y := 0; y < h+64; y++ {
			for x := 0; x < w+64; x++ {
				v := rng.Intn(top)
				if smooth {
					v = top/2 + rng.Intn(40) - 20 + (x+y)%5
				}
				src[p].Pix[y*src[p].Stride+x] = uint16(v)
			}
		}
	}
	return in, src
}

func TestCdefFilterMatchesSpec(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	formats := []Format{
		{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8},
		{NumPlanes: 3, SubX: 1, SubY: 0, BitDepth: 10},
		{NumPlanes: 3, SubX: 0, SubY: 0, BitDepth: 12},
		{NumPlanes: 1, BitDepth: 8},
	}
	for _, f := range formats {
		for _, dims := range [][2]int{{4, 4}, {6, 8}, {10, 6}, {2, 2}, {8, 6}} {
			// MiRows and MiCols are always even, so every 8x8 block lies inside the frame.
			in, src := cdefRandomFrame(rng, dims[0], dims[1], f)
			d1 := &[3]Plane{}
			d2 := &[3]Plane{}
			for p := 0; p < f.NumPlanes; p++ {
				d1[p] = Plane{Pix: append([]uint16(nil), src[p].Pix...), Stride: src[p].Stride, W: src[p].W, H: src[p].H}
				d2[p] = Plane{Pix: append([]uint16(nil), src[p].Pix...), Stride: src[p].Stride, W: src[p].W, H: src[p].H}
			}
			for n := 0; n < 600; n++ {
				plane := rng.Intn(f.NumPlanes)
				r := rng.Intn((dims[0]+1)/2) * 2
				c := rng.Intn((dims[1]+1)/2) * 2
				shift := uint(f.BitDepth - 8)
				pri := rng.Intn(16) << shift
				sec := []int{0, 1, 2, 4}[rng.Intn(4)] << shift
				if rng.Intn(5) == 0 {
					pri = 0
				}
				damping := 3 + int(shift) + rng.Intn(4)
				dir := rng.Intn(8)
				cdefFilter(f, in, src, d1, plane, r, c, pri, sec, damping, dir)
				cdefFilterRef(f, in, src, d2, plane, r, c, pri, sec, damping, dir)
			}
			for p := 0; p < f.NumPlanes; p++ {
				for i := range d1[p].Pix {
					if d1[p].Pix[i] != d2[p].Pix[i] {
						t.Fatalf("%+v %v plane %d sample %d: %d, spec %d", f, dims, p, i, d1[p].Pix[i], d2[p].Pix[i])
					}
				}
			}
		}
	}
}

func BenchmarkCdefFilter(b *testing.B) {
	rng := rand.New(rand.NewSource(2))
	f := Format{NumPlanes: 3, SubX: 1, SubY: 1, BitDepth: 8}
	in, src := cdefRandomFrame(rng, 32, 32, f)
	dst := &[3]Plane{}
	for p := 0; p < 3; p++ {
		dst[p] = Plane{Pix: make([]uint16, len(src[p].Pix)), Stride: src[p].Stride, W: src[p].W, H: src[p].H}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for r := 0; r < 32; r += 2 {
			for c := 0; c < 32; c += 2 {
				cdefFilter(f, in, src, dst, 0, r, c, 4, 2, 5, (r+c)&7)
				cdefFilter(f, in, src, dst, 1, r, c, 2, 1, 4, (r+c)&7)
			}
		}
	}
}
