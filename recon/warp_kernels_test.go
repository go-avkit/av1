package recon

import (
	"math/rand"
	"testing"
)

// countWarp swaps the kernels' warp entry point for a counting one.
func countWarp(t *testing.T) *int {
	n := new(int)
	warpHook = func() { *n++ }
	t.Cleanup(func() { warpHook = nil })
	return n
}

// warpParams draws warp parameters near the identity, the shape real streams
// have; shear controls how far from it (0 is a pure translation).
func warpParams(r *rand.Rand, shear int) [6]int32 {
	d := func() int32 { return int32(r.Intn(2*shear+1) - shear) }
	return [6]int32{
		int32(r.Intn(60<<16) - 30<<16), int32(r.Intn(60<<16) - 30<<16),
		1<<16 + d(), d(), d(), 1<<16 + d(),
	}
}

func validWarpParams(r *rand.Rand, shear int) [6]int32 {
	for {
		wp := warpParams(r, shear)
		if ok, _, _, _, _ := SetupShear(&wp); ok {
			return wp
		}
	}
}

// BlockWarp on the kernels equals the portable transcription for every
// section of blocks inside, on and far outside the reference, every shear
// size, subsampling, bit depth and rounding; the calls reach the kernels.
func TestBlockWarpKernelsEqualPortable(t *testing.T) {
	r := rand.New(rand.NewSource(31))
	calls := countWarp(t)
	patches := 0
	warpPatchHook = func() { patches++ }
	t.Cleanup(func() { warpPatchHook = nil })
	defer func() {
		if patches == 0 || patches >= *calls {
			t.Errorf("%d of %d sections took the edge copy: both paths must run", patches, *calls)
		}
	}()
	for _, bd := range []int{8, 10, 12} {
		const pw, ph = 120, 100
		ref := interTestPlane(r, pw, ph, bd)
		padded := interTestPlane(r, pw+9, ph, bd)
		padded.LastX = pw - 1
		for _, rp := range []*RefPlane{&ref, &padded} {
			for _, rr := range [][2]uint{{3, 11}, {3, 7}, {5, 9}, {5, 7}} {
				for _, shear := range []int{0, 300, 1500, 4000} {
					for _, sz := range [][2]int{{8, 8}, {16, 8}, {8, 32}, {16, 16}, {64, 64}, {128, 128}, {12, 20}, {4, 4}} {
						for _, sub := range [][2]int{{0, 0}, {1, 1}, {1, 0}} {
							wp := validWarpParams(r, shear)
							w, h := sz[0], sz[1]
							x, y := r.Intn(pw+60)-30, r.Intn(ph+60)-30
							want := make([]int32, w*h)
							got := make([]int32, w*h)
							for i8 := 0; i8 <= (h-1)>>3; i8++ {
								for j8 := 0; j8 <= (w-1)>>3; j8++ {
									blockWarpPortable(want, rp, &wp, x, y, i8, j8, w, h, sub[0], sub[1], rr[0], rr[1])
									before := *calls
									BlockWarp(got, rp, &wp, x, y, i8, j8, w, h, sub[0], sub[1], rr[0], rr[1], bd)
									if *calls != before+1 {
										t.Fatalf("bd=%d %dx%d section %d,%d did not reach the kernels", bd, w, h, i8, j8)
									}
								}
							}
							for i := range want {
								if got[i] != want[i] {
									t.Fatalf("bd=%d r=%v shear=%d %dx%d sub=%v at %d,%d wp=%v: pred[%d]=%d, portable %d",
										bd, rr, shear, w, h, sub, x, y, wp, i, got[i], want[i])
								}
							}
						}
					}
				}
			}
		}
	}
}

// An invalid shear, the disabled toggle and an unsupported bit depth never
// reach the kernels and still answer like the portable loops.
func TestBlockWarpRouting(t *testing.T) {
	r := rand.New(rand.NewSource(33))
	calls := countWarp(t)
	ref := interTestPlane(r, 96, 96, 10)
	good := validWarpParams(r, 300)
	// 7*beta >= 1<<16: an invalid shear whose filter offsets stay in the table
	// at this position, so the portable loops can still answer.
	bad := [6]int32{0, 0, 1 << 16, 9400, 0, 1 << 16}
	if ok, _, _, _, _ := SetupShear(&bad); ok {
		t.Fatal("test parameters are meant to be an invalid shear")
	}
	for _, tc := range []struct {
		name  string
		wp    [6]int32
		off   bool
		bd    int
		reach bool
	}{
		{"valid", good, false, 10, true},
		{"toggle off", good, true, 10, false},
		{"invalid shear", bad, false, 10, false},
		{"bit depth 13", good, false, 13, false},
	} {
		useWarpKernels = !tc.off
		want := make([]int32, 16*16)
		got := make([]int32, 16*16)
		wp := tc.wp
		blockWarpPortable(want, &ref, &wp, 20, 20, 1, 1, 16, 16, 0, 0, 3, 11)
		before := *calls
		BlockWarp(got, &ref, &wp, 20, 20, 1, 1, 16, 16, 0, 0, 3, 11, tc.bd)
		useWarpKernels = true
		if reached := *calls == before+1; reached != tc.reach {
			t.Fatalf("%s: reached the kernels = %v, want %v", tc.name, reached, tc.reach)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: pred[%d]=%d, portable %d", tc.name, i, got[i], want[i])
			}
		}
	}
}

// BlockWarp never allocates, in the plane or at its edge (the clamped copy
// lives on the stack).
func TestBlockWarpAllocFree(t *testing.T) {
	r := rand.New(rand.NewSource(35))
	ref := interTestPlane(r, 200, 200, 10)
	wp := validWarpParams(r, 300)
	pred := make([]int32, 32*32)
	for _, pos := range [][2]int{{80, 80}, {-30, 190}} {
		n := testing.AllocsPerRun(20, func() {
			for i8 := 0; i8 < 4; i8++ {
				for j8 := 0; j8 < 4; j8++ {
					BlockWarp(pred, &ref, &wp, pos[0], pos[1], i8, j8, 32, 32, 0, 0, 3, 11, 10)
				}
			}
		})
		if n != 0 {
			t.Fatalf("at %v: %v allocations per call, want 0", pos, n)
		}
	}
}

// The table converted for the kernels keeps every tap.
func TestWarpFilters16(t *testing.T) {
	for i := range WarpedFilters {
		for j, v := range WarpedFilters[i] {
			if int32(int16(v)) != v {
				t.Fatalf("tap %d,%d = %d does not fit 16 bits", i, j, v)
			}
		}
	}
}

func BenchmarkBlockWarp(b *testing.B) {
	r := rand.New(rand.NewSource(37))
	ref := interTestPlane(r, 256, 256, 8)
	wp := validWarpParams(r, 300)
	pred := make([]int32, 64*64)
	for _, tc := range []struct {
		name string
		on   bool
	}{{"kernels", true}, {"portable", false}} {
		b.Run(tc.name, func(b *testing.B) {
			useWarpKernels = tc.on
			defer func() { useWarpKernels = true }()
			for i := 0; i < b.N; i++ {
				for i8 := 0; i8 < 8; i8++ {
					for j8 := 0; j8 < 8; j8++ {
						BlockWarp(pred, &ref, &wp, 100, 100, i8, j8, 64, 64, 0, 0, 3, 11, 8)
					}
				}
			}
		})
	}
}
