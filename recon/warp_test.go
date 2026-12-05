package recon

import "testing"

// oracleR2S is Round2Signed of the spec (4.7): the rounding is of the
// magnitude, whatever the sign.
func oracleR2S(x int64, n uint) int64 {
	m := x
	if m < 0 {
		m = -m
	}
	var r int64
	if n == 0 {
		r = m
	} else {
		r = (m + (1 << (n - 1))) >> n
	}
	if x < 0 {
		return -r
	}
	return r
}

func TestR2s64(t *testing.T) {
	for _, n := range []uint{0, 1, 2, 5, 14, 30} {
		for _, x := range []int64{0, 1, -1, 2, -2, 3, -3, 5, -5, 1 << 20, -(1 << 20), 1<<40 + 12345, -(1<<40 + 12345), 7 << 29, -(7 << 29)} {
			if got, want := r2s64(x, n), oracleR2S(x, n); got != want {
				t.Errorf("r2s64(%d, %d) = %d, want %d", x, n, got, want)
			}
		}
	}
	// A tie rounds away from zero on both sides.
	if r2s64(-5, 1) != -3 || r2s64(5, 1) != 3 || r2s64(-4, 1) != -2 {
		t.Error("ties")
	}
}

func TestAbs64(t *testing.T) {
	if abs64(-7) != 7 || abs64(7) != 7 || abs64(0) != 0 {
		t.Error("abs64")
	}
}

func TestResolveDivisor(t *testing.T) {
	// A power of two has no fractional part: divFactor is DivLut[0].
	for n := 0; n < 20; n++ {
		d := int64(1) << uint(n)
		s, f := ResolveDivisor(d)
		if s != n+divLutPrecBits || f != int64(DivLut[0]) {
			t.Errorf("d=%d: shift %d factor %d", d, s, f)
		}
		if s, f := ResolveDivisor(-d); s != n+divLutPrecBits || f != -int64(DivLut[0]) {
			t.Errorf("d=%d: shift %d factor %d", -d, s, f)
		}
	}
	// 3: n=1, e=1, index e<<(divLutBits-1).
	if s, f := ResolveDivisor(3); s != 1+divLutPrecBits || f != int64(DivLut[1<<(divLutBits-1)]) {
		t.Errorf("3: %d %d", s, f)
	}
	// A large value takes the rounded branch: n=20, e=2^19+...
	d := int64(1<<20) + 1<<19 + 1<<12
	n := 20
	e := d - 1<<uint(n)
	idx := oracleR2S(e, uint(n-divLutBits))
	if s, f := ResolveDivisor(d); s != n+divLutPrecBits || f != int64(DivLut[idx]) {
		t.Errorf("%d: %d %d (index %d)", d, s, f, idx)
	}
}

func TestSetupShear(t *testing.T) {
	// {0,0,p2,p3,p4,p5}: with p2 = 1<<16 the divisor is exact, so
	// alpha = p2-65536, beta = p3, gamma = p4, delta = p5-65536 (when p3 = 0),
	// each rounded to a multiple of 64.
	const one = 1 << WarpedModelPrecBits
	cases := []struct {
		name           string
		p2, p3, p4, p5 int32
		valid          bool
		a, b, g, d     int32
	}{
		{"identity", one, 0, 0, one, true, 0, 0, 0, 0},
		{"alpha -8192", one - 8192, 0, 0, one, true, -8192, 0, 0, 0},
		{"alpha at the limit", one - 16384, 0, 0, one, false, -16384, 0, 0, 0},
		{"alpha +limit", one + 16384, 0, 0, one, false, 16384, 0, 0, 0},
		{"alpha -16000", one - 16000, 0, 0, one, true, -16000, 0, 0, 0},
		{"alpha +16000", one + 16000, 0, 0, one, true, 16000, 0, 0, 0},
		{"beta +9362", one, 9362, 0, one, true, 0, 9344, 0, 0},
		{"beta -9362", one, -9362, 0, one, true, 0, -9344, 0, 0},
		{"beta +9400", one, 9400, 0, one, false, 0, 9408, 0, 0},
		{"beta -9400", one, -9400, 0, one, false, 0, -9408, 0, 0},
		{"gamma/delta at the limit", one, 0, -8192, one - 8192, false, 0, 0, -8192, -8192},
		{"gamma/delta inside", one, 0, -8192, one - 8128, true, 0, 0, -8192, -8128},
		{"gamma/delta +limit", one, 0, 8192, one + 8192, false, 0, 0, 8192, 8192},
		{"gamma +, delta -", one, 0, 8192, one - 8128, true, 0, 0, 8192, -8128},
		{"gamma -, delta +", one, 0, -8192, one + 8128, true, 0, 0, -8192, 8128},
		{"gamma only, over", one, 0, 16384, one, false, 0, 0, 16384, 0},
		{"delta only, over", one, 0, 0, one + 16384, false, 0, 0, 0, 16384},
		{"alpha clamps", one - 100000, 0, 0, one, false, -32768, 0, 0, 0},
	}
	for _, c := range cases {
		wp := [6]int32{0, 0, c.p2, c.p3, c.p4, c.p5}
		valid, a, b, g, d := SetupShear(&wp)
		if valid != c.valid || a != c.a || b != c.b || g != c.g || d != c.d {
			t.Errorf("%s: valid %v (%d,%d,%d,%d), want %v (%d,%d,%d,%d)", c.name, valid, a, b, g, d, c.valid, c.a, c.b, c.g, c.d)
		}
	}
}

// estimateSamples are warp samples around a block centre at (midY, midX)
// translated by mv: (sy, sx, dy, dx) in 1/8 samples.
func estimateSamples(midY, midX int, mv [2]int32, offs [][2]int32) [][4]int32 {
	var out [][4]int32
	for _, o := range offs {
		sy, sx := int32(midY*8)+o[0], int32(midX*8)+o[1]
		out = append(out, [4]int32{sy, sx, sy + mv[0], sx + mv[1]})
	}
	return out
}

func TestWarpEstimate(t *testing.T) {
	midY, midX := 20, 36
	mv := [2]int32{16, -24}
	offs := [][2]int32{{-64, -64}, {-64, 64}, {64, -64}, {64, 64}, {0, 96}}
	good := estimateSamples(midY, midX, mv, offs)
	p, ok := WarpEstimate(good, midY, midX, mv)
	if !ok {
		t.Fatal("pure translation refused")
	}
	// A translation is the identity map plus an offset.
	const one = 1 << WarpedModelPrecBits
	near := func(name string, got, want, tol int32) {
		if d := got - want; d > tol || d < -tol {
			t.Errorf("%s = %d, want %d +- %d", name, got, want, tol)
		}
	}
	near("p2", p[2], one, 128)
	near("p3", p[3], 0, 128)
	near("p4", p[4], 0, 128)
	near("p5", p[5], one, 128)
	near("p0", p[0], mv[1]<<(WarpedModelPrecBits-3), 40000)
	near("p1", p[1], mv[0]<<(WarpedModelPrecBits-3), 40000)

	// Samples whose displacement differs from the block's by lsMvMax or more
	// (in either sign) are ignored.
	for _, o := range [][4]int32{
		{0, 0, 0, -lsMvMax}, {0, 0, 0, lsMvMax}, {0, 0, -lsMvMax, 0}, {0, 0, lsMvMax, 0},
		{0, 0, 0, -1000}, {0, 0, 0, 1000}, {0, 0, -1000, 0}, {0, 0, 1000, 0},
	} {
		sy, sx := int32(midY*8)+40, int32(midX*8)+16
		bad := [4]int32{sy, sx, sy + mv[0] + o[2], sx + mv[1] + o[3]}
		got, ok2 := WarpEstimate(append(append([][4]int32{}, good...), bad), midY, midX, mv)
		if !ok2 || got != p {
			t.Errorf("outlier %v changed the estimate: %v %v, want %v", o, got, ok2, p)
		}
	}
	// One below the limit is kept, so the estimate moves.
	sy, sx := int32(midY*8)+40, int32(midX*8)+16
	kept := [4]int32{sy, sx, sy + mv[0], sx + mv[1] + lsMvMax - 1}
	if got, _ := WarpEstimate(append(append([][4]int32{}, good...), kept), midY, midX, mv); got == p {
		t.Error("a sample just inside the limit was dropped")
	}
	kept = [4]int32{sy, sx, sy + mv[0] - lsMvMax + 1, sx + mv[1]}
	if got, _ := WarpEstimate(append(append([][4]int32{}, good...), kept), midY, midX, mv); got == p {
		t.Error("a sample just inside the limit (negative) was dropped")
	}

	// No samples leave a zero determinant.
	if p, ok := WarpEstimate(nil, midY, midX, mv); ok || p != ([6]int32{}) {
		t.Errorf("no samples: %v %v", p, ok)
	}
}
