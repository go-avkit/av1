package postfilter

import (
	"math/rand"
	"testing"
)

// edgePlane is a 64x64 plane filled for a deblocking test: smooth ramps with
// small noise (the filters trigger) mixed with random and extreme samples.
func edgePlane(rng *rand.Rand, depth, kind int) *Plane {
	const w = 64
	maxV := 1<<uint(depth) - 1
	p := &Plane{Pix: make([]uint16, w*w), Stride: w, W: w, H: w}
	base := rng.Intn(maxV + 1)
	for i := range p.Pix {
		var v int
		switch kind {
		case 0: // smooth with noise: the flat and wide paths
			v = base + rng.Intn(3<<uint(depth-8)) - 1
		case 1: // random
			v = rng.Intn(maxV + 1)
		case 2: // extremes
			v = maxV * rng.Intn(2)
		default: // a step across the middle
			v = base
			if i%w >= w/2 {
				v += rng.Intn(9) << uint(depth-8)
			}
		}
		p.Pix[i] = uint16(min(max(v, 0), maxV))
	}
	return p
}

// TestFilterEdgeRoutedEqualsRef holds the kernel routing of one edge unit
// equal to the line-by-line specification code for every filter size, both
// directions, every supported bit depth and a spread of strengths.
func TestFilterEdgeRoutedEqualsRef(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for _, depth := range []int{8, 10, 12} {
		for _, size := range []int{4, 8, 16} {
			for _, chroma := range []bool{false, true} {
				if chroma && size == 16 {
					continue
				}
				plane := 0
				if chroma {
					plane = 1
				}
				for dx := 0; dx < 2; dx++ {
					dy := 1 - dx
					for rep := 0; rep < 60; rep++ {
						a := edgePlane(rng, depth, rep%4)
						b := &Plane{Pix: append([]uint16(nil), a.Pix...), Stride: a.Stride, W: a.W, H: a.H}
						lvl := rng.Intn(64)
						limit := max(1, lvl>>uint(rng.Intn(3)))
						blimit, thresh := 2*(lvl+2)+limit, lvl>>4
						xP, yP := 16+4*rng.Intn(8), 16+4*rng.Intn(8)
						if !edgeWindowFits(a, xP, yP, dx, size, chroma) {
							t.Fatalf("window does not fit at (%d,%d) size %d", xP, yP, size)
						}
						filterEdge(a, depth, xP, yP, plane, limit, blimit, thresh, dx, dy, size)
						filterEdgeRef(b, depth, xP, yP, plane, limit, blimit, thresh, dx, dy, size)
						for i := range a.Pix {
							if a.Pix[i] != b.Pix[i] {
								t.Fatalf("depth %d size %d chroma %v dx %d rep %d: sample %d is %d, want %d",
									depth, size, chroma, dx, rep, i, a.Pix[i], b.Pix[i])
							}
						}
					}
				}
			}
		}
	}
}

// TestEdgeWindowFits pins the window check: a window that crosses the plane
// border or the end of the slice is not given to the kernel.
func TestEdgeWindowFits(t *testing.T) {
	p := &Plane{Pix: make([]uint16, 32*32), Stride: 32, W: 32, H: 32}
	for _, c := range []struct {
		name         string
		xP, yP, dx   int
		size         int
		chroma, want bool
	}{
		{"vertical inside", 16, 8, 1, 16, false, true},
		{"vertical left edge", 6, 8, 1, 16, false, false},
		{"vertical right edge", 26, 8, 1, 16, false, false},
		{"vertical exact right", 25, 8, 1, 16, false, true},
		{"vertical bottom", 16, 29, 1, 4, false, false},
		{"vertical last rows", 16, 28, 1, 4, false, true},
		{"horizontal inside", 8, 16, 0, 16, false, true},
		{"horizontal top", 8, 6, 0, 16, false, false},
		{"horizontal bottom", 8, 26, 0, 16, false, false},
		{"horizontal exact bottom", 8, 25, 0, 16, false, true},
		{"horizontal right", 29, 16, 0, 4, false, false},
		{"horizontal last columns", 28, 16, 0, 4, false, true},
		{"chroma 8 reach 3", 3, 8, 1, 8, true, true},
		{"chroma 8 too close", 2, 8, 1, 8, true, false},
		{"luma 8 reach 4", 4, 8, 1, 8, false, true},
		{"luma 8 too close", 3, 8, 1, 8, false, false},
		{"size 4 reach 2", 2, 8, 1, 4, false, true},
		{"size 4 too close", 1, 8, 1, 4, false, false},
		{"chroma 16", 16, 16, 1, 16, true, false},
		{"size 6", 16, 16, 1, 6, false, false},
		{"negative y", 16, -4, 1, 4, false, false},
	} {
		if got := edgeWindowFits(p, c.xP, c.yP, c.dx, c.size, c.chroma); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// TestFilterEdgeFallsBackOnShortPlane runs an edge whose window leaves the
// slice: the routed code takes the specification path, which panics exactly
// as it did before the kernel was routed.
func TestFilterEdgeFallsBackOnShortPlane(t *testing.T) {
	p := &Plane{Pix: make([]uint16, 16*8), Stride: 16, W: 16, H: 8}
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for a window outside the plane")
		}
	}()
	filterEdge(p, 8, 8, 6, 0, 4, 20, 1, 1, 0, 16)
}

// TestFilterEdgeTakesTheKernel proves the routing: a fitting window reaches
// the kernels call exactly once, a window that does not fit never does.
func TestFilterEdgeTakesTheKernel(t *testing.T) {
	calls := 0
	old := edgeKernel
	edgeKernel = func(pix []uint16, off, stride int, vertical bool, size int, chroma bool, lines int, limit, blimit, thresh, bitDepth int) {
		calls++
		old(pix, off, stride, vertical, size, chroma, lines, limit, blimit, thresh, bitDepth)
	}
	defer func() { edgeKernel = old }()
	p := edgePlane(rand.New(rand.NewSource(5)), 8, 0)
	filterEdge(p, 8, 24, 24, 0, 8, 30, 1, 1, 0, 8)
	if calls != 1 {
		t.Fatalf("fitting window: %d kernel calls, want 1", calls)
	}
	filterEdge(p, 8, 2, 24, 0, 8, 30, 1, 1, 0, 8) // reach 4 > xP: window outside
	if calls != 1 {
		t.Fatalf("window outside the plane reached the kernel (%d calls)", calls)
	}
}

// TestFilterEdgeAllocs holds the routed edge filter free of allocations.
func TestFilterEdgeAllocs(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	p := edgePlane(rng, 8, 0)
	for _, dx := range []int{0, 1} {
		if n := testing.AllocsPerRun(50, func() {
			filterEdge(p, 8, 24, 24, 0, 8, 30, 1, dx, 1-dx, 16)
		}); n != 0 {
			t.Errorf("dx %d: %v allocations", dx, n)
		}
	}
}
