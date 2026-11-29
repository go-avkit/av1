package recon

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

// The oracle: a second transcription of 7.13 in math/big, written from the
// specification text as flat step lists (not sharing code with itx.go), so
// that a slip in either is caught by the comparison.

type bigT struct {
	t []*big.Int
	r uint
}

func bi(v int64) *big.Int { return big.NewInt(v) }

func bRound2(x *big.Int, n uint) *big.Int {
	if n == 0 {
		return new(big.Int).Set(x)
	}
	y := new(big.Int).Add(x, new(big.Int).Lsh(bi(1), n-1))
	return y.Rsh(y, n) // Rsh on big.Int is an arithmetic (floor) shift
}

func bClip(lo, hi, x *big.Int) *big.Int {
	if x.Cmp(lo) < 0 {
		return new(big.Int).Set(lo)
	}
	if x.Cmp(hi) > 0 {
		return new(big.Int).Set(hi)
	}
	return x
}

func oCos(angle int) int64 {
	a := angle & 255
	switch {
	case a >= 0 && a <= 64:
		return int64(Cos128Lookup[a])
	case a > 64 && a <= 128:
		return -int64(Cos128Lookup[128-a])
	case a > 128 && a <= 192:
		return -int64(Cos128Lookup[a-128])
	}
	return int64(Cos128Lookup[256-a])
}

func (z *bigT) B(a, b, angle, flip int) {
	c, s := bi(oCos(angle)), bi(oCos(angle-64))
	x := new(big.Int).Sub(new(big.Int).Mul(z.t[a], c), new(big.Int).Mul(z.t[b], s))
	y := new(big.Int).Add(new(big.Int).Mul(z.t[a], s), new(big.Int).Mul(z.t[b], c))
	z.t[a], z.t[b] = bRound2(x, 12), bRound2(y, 12)
	if flip == 1 {
		z.t[a], z.t[b] = z.t[b], z.t[a]
	}
}

func (z *bigT) H(a, b, flip int) {
	if flip == 1 {
		a, b = b, a
	}
	lo := new(big.Int).Neg(new(big.Int).Lsh(bi(1), z.r-1))
	hi := new(big.Int).Sub(new(big.Int).Lsh(bi(1), z.r-1), bi(1))
	x, y := z.t[a], z.t[b]
	z.t[a] = bClip(lo, hi, new(big.Int).Add(x, y))
	z.t[b] = bClip(lo, hi, new(big.Int).Sub(x, y))
}

func obrev(n, x int) int {
	t := 0
	for i := 0; i < n; i++ {
		t += ((x >> i) & 1) << (n - 1 - i)
	}
	return t
}

// bigDCT follows 7.13.2.3 step by step (numbers are the spec's step numbers).
func (z *bigT) dct(n int) {
	cp := append([]*big.Int(nil), z.t...)
	for i := range cp {
		z.t[i] = cp[obrev(n, i)]
	}
	type op struct {
		h               bool
		a, b, ang, flip int
	}
	var ops []op
	B := func(a, b, ang, f int) { ops = append(ops, op{false, a, b, ang, f}) }
	H := func(a, b, f int) { ops = append(ops, op{true, a, b, 0, f}) }
	for i := 0; i < 16 && n == 6; i++ { // 2
		B(32+i, 63-i, 63-4*obrev(4, i), 0)
	}
	for i := 0; i < 8 && n >= 5; i++ { // 3
		B(16+i, 31-i, 6+(obrev(3, 7-i)<<3), 0)
	}
	for i := 0; i < 16 && n == 6; i++ { // 4
		H(32+i*2, 33+i*2, i&1)
	}
	for i := 0; i < 4 && n >= 4; i++ { // 5
		B(8+i, 15-i, 12+(obrev(2, 3-i)<<4), 0)
	}
	for i := 0; i < 8 && n >= 5; i++ { // 6
		H(16+2*i, 17+2*i, i&1)
	}
	for i := 0; i < 4 && n == 6; i++ { // 7
		for j := 0; j < 2; j++ {
			B(62-i*4-j, 33+i*4+j, 60-16*obrev(2, i)+64*j, 1)
		}
	}
	for i := 0; i < 2 && n >= 3; i++ { // 8
		B(4+i, 7-i, 56-32*i, 0)
	}
	for i := 0; i < 4 && n >= 4; i++ { // 9
		H(8+2*i, 9+2*i, i&1)
	}
	for i := 0; i < 2 && n >= 5; i++ { // 10
		for j := 0; j < 2; j++ {
			B(30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), 1)
		}
	}
	for i := 0; i < 8 && n == 6; i++ { // 11
		for j := 0; j < 2; j++ {
			H(32+i*4+j, 35+i*4-j, i&1)
		}
	}
	for i := 0; i < 2; i++ { // 12
		B(2*i, 2*i+1, 32+16*i, 1-i)
	}
	for i := 0; i < 2 && n >= 3; i++ { // 13
		H(4+2*i, 5+2*i, i)
	}
	for i := 0; i < 2 && n >= 4; i++ { // 14
		B(14-i, 9+i, 48+64*i, 1)
	}
	for i := 0; i < 4 && n >= 5; i++ { // 15
		for j := 0; j < 2; j++ {
			H(16+4*i+j, 19+4*i-j, i&1)
		}
	}
	for i := 0; i < 2 && n == 6; i++ { // 16
		for j := 0; j < 4; j++ {
			B(61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, 1)
		}
	}
	for i := 0; i < 2; i++ { // 17
		H(i, 3-i, 0)
	}
	if n >= 3 { // 18
		B(6, 5, 32, 1)
	}
	for i := 0; i < 2 && n >= 4; i++ { // 19
		for j := 0; j < 2; j++ {
			H(8+4*i+j, 11+4*i-j, i)
		}
	}
	for i := 0; i < 4 && n >= 5; i++ { // 20
		B(29-i, 18+i, 48+(i>>1)*64, 1)
	}
	for i := 0; i < 4 && n == 6; i++ { // 21
		for j := 0; j < 4; j++ {
			H(32+8*i+j, 39+8*i-j, i&1)
		}
	}
	for i := 0; i < 4 && n >= 3; i++ { // 22
		H(i, 7-i, 0)
	}
	for i := 0; i < 2 && n >= 4; i++ { // 23
		B(13-i, 10+i, 32, 1)
	}
	for i := 0; i < 2 && n >= 5; i++ { // 24
		for j := 0; j < 4; j++ {
			H(16+i*8+j, 23+i*8-j, i)
		}
	}
	for i := 0; i < 8 && n == 6; i++ { // 25
		ang := 112
		if i < 4 {
			ang = 48
		}
		B(59-i, 36+i, ang, 1)
	}
	for i := 0; i < 8 && n >= 4; i++ { // 26
		H(i, 15-i, 0)
	}
	for i := 0; i < 4 && n >= 5; i++ { // 27
		B(27-i, 20+i, 32, 1)
	}
	for i := 0; i < 8 && n == 6; i++ { // 28
		H(32+i, 47-i, 0)
		H(48+i, 63-i, 1)
	}
	for i := 0; i < 16 && n >= 5; i++ { // 29
		H(i, 31-i, 0)
	}
	for i := 0; i < 8 && n == 6; i++ { // 30
		B(55-i, 40+i, 32, 1)
	}
	for i := 0; i < 32 && n == 6; i++ { // 31
		H(i, 63-i, 0)
	}
	for _, o := range ops {
		if o.h {
			z.H(o.a, o.b, o.flip)
		} else {
			z.B(o.a, o.b, o.ang, o.flip)
		}
	}
}

func (z *bigT) adst(n int) {
	if n == 2 {
		t := z.t
		m := func(c int64, v *big.Int) *big.Int { return new(big.Int).Mul(bi(c), v) }
		s0, s1, s2 := m(1321, t[0]), m(2482, t[0]), m(3344, t[1])
		s3, s4, s5, s6 := m(3803, t[2]), m(1321, t[2]), m(2482, t[3]), m(3803, t[3])
		a7 := new(big.Int).Sub(t[0], t[2])
		b7 := new(big.Int).Add(a7, t[3])
		s0.Add(s0, s3)
		s1.Sub(s1, s4)
		s3 = s2
		s2 = m(3344, b7)
		s0.Add(s0, s5)
		s1.Sub(s1, s6)
		x0 := new(big.Int).Add(s0, s3)
		x1 := new(big.Int).Add(s1, s3)
		x3 := new(big.Int).Add(s0, s1)
		x3.Sub(x3, s3)
		z.t = []*big.Int{bRound2(x0, 12), bRound2(x1, 12), bRound2(s2, 12), bRound2(x3, 12)}
		return
	}
	n0 := 1 << n
	cp := append([]*big.Int(nil), z.t...)
	for i := 0; i < n0; i++ {
		idx := n0 - i - 1
		if i&1 == 1 {
			idx = i - 1
		}
		z.t[i] = cp[idx]
	}
	if n == 3 {
		for i := 0; i < 4; i++ {
			z.B(2*i, 2*i+1, 60-16*i, 1)
		}
		for i := 0; i < 4; i++ {
			z.H(i, 4+i, 0)
		}
		for i := 0; i < 2; i++ {
			z.B(4+3*i, 5+i, 48-32*i, 1)
		}
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				z.H(4*j+i, 2+4*j+i, 0)
			}
		}
		for i := 0; i < 2; i++ {
			z.B(2+4*i, 3+4*i, 32, 1)
		}
	} else {
		for i := 0; i < 8; i++ {
			z.B(2*i, 2*i+1, 62-8*i, 1)
		}
		for i := 0; i < 8; i++ {
			z.H(i, 8+i, 0)
		}
		for i := 0; i < 2; i++ {
			z.B(8+2*i, 9+2*i, 56-32*i, 1)
			z.B(13+2*i, 12+2*i, 8+32*i, 1)
		}
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				z.H(8*j+i, 4+8*j+i, 0)
			}
		}
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				z.B(4+8*j+3*i, 5+8*j+i, 48-32*i, 1)
			}
		}
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				z.H(4*j+i, 2+4*j+i, 0)
			}
		}
		for i := 0; i < 4; i++ {
			z.B(2+4*i, 3+4*i, 32, 1)
		}
	}
	cp = append([]*big.Int(nil), z.t...)
	for i := 0; i < n0; i++ {
		a := (i >> 3) & 1
		b := ((i >> 2) & 1) ^ ((i >> 3) & 1)
		c := ((i >> 1) & 1) ^ ((i >> 2) & 1)
		d := (i & 1) ^ ((i >> 1) & 1)
		idx := ((d << 3) | (c << 2) | (b << 1) | a) >> (4 - n)
		if i&1 == 1 {
			z.t[i] = new(big.Int).Neg(cp[idx])
		} else {
			z.t[i] = cp[idx]
		}
	}
}

func (z *bigT) ident(n int) {
	for i := range z.t {
		switch n {
		case 2:
			z.t[i] = bRound2(new(big.Int).Mul(z.t[i], bi(5793)), 12)
		case 3:
			z.t[i] = new(big.Int).Mul(z.t[i], bi(2))
		case 4:
			z.t[i] = bRound2(new(big.Int).Mul(z.t[i], bi(11586)), 12)
		default:
			z.t[i] = new(big.Int).Mul(z.t[i], bi(4))
		}
	}
}

func (z *bigT) wht(shift uint) {
	sh := func(v *big.Int) *big.Int { return new(big.Int).Rsh(v, shift) }
	a, c, d, b := sh(z.t[0]), sh(z.t[1]), sh(z.t[2]), sh(z.t[3])
	a.Add(a, c)
	d.Sub(d, b)
	e := new(big.Int).Rsh(new(big.Int).Sub(a, d), 1)
	b = new(big.Int).Sub(e, b)
	c = new(big.Int).Sub(e, c)
	a.Sub(a, b)
	d.Add(d, c)
	z.t = []*big.Int{a, b, c, d}
}

func oracle2D(dq []int32, txSz, txType int, lossless bool, bd int) []int64 {
	log2W, log2H := TxWidthLog2[txSz], TxHeightLog2[txSz]
	w, h := 1<<log2W, 1<<log2H
	rowShift, colShift := uint(TransformRowShift[txSz]), uint(4)
	if lossless {
		rowShift, colShift = 0, 0
	}
	colR := uint(max(bd+6, 16))
	lo := new(big.Int).Neg(new(big.Int).Lsh(bi(1), colR-1))
	hi := new(big.Int).Sub(new(big.Int).Lsh(bi(1), colR-1), bi(1))
	tw := min(w, 32)
	res := make([][]*big.Int, h)
	for i := 0; i < h; i++ {
		z := &bigT{t: make([]*big.Int, w), r: uint(bd + 8)}
		for j := 0; j < w; j++ {
			z.t[j] = bi(0)
			if i < 32 && j < 32 {
				z.t[j] = bi(int64(dq[i*tw+j]))
			}
		}
		if d := log2W - log2H; d == 1 || d == -1 {
			for j := range z.t {
				z.t[j] = bRound2(new(big.Int).Mul(z.t[j], bi(2896)), 12)
			}
		}
		switch {
		case lossless:
			z.wht(2)
		case oRowIs(txType) == 0:
			z.dct(log2W)
		case oRowIs(txType) == 1:
			z.adst(log2W)
		default:
			z.ident(log2W)
		}
		res[i] = make([]*big.Int, w)
		for j := 0; j < w; j++ {
			res[i][j] = bClip(lo, hi, bRound2(z.t[j], rowShift))
		}
	}
	out := make([]int64, w*h)
	for j := 0; j < w; j++ {
		z := &bigT{t: make([]*big.Int, h), r: colR}
		for i := 0; i < h; i++ {
			z.t[i] = res[i][j]
		}
		switch {
		case lossless:
			z.wht(0)
		case oColIs(txType) == 0:
			z.dct(log2H)
		case oColIs(txType) == 1:
			z.adst(log2H)
		default:
			z.ident(log2H)
		}
		for i := 0; i < h; i++ {
			v := bRound2(z.t[i], colShift)
			if !v.IsInt64() {
				panic("residual beyond int64")
			}
			out[i*w+j] = v.Int64()
		}
	}
	return out
}

// oRowIs / oColIs transcribe the type lists of 7.13.3 literally: 0 DCT,
// 1 ADST, 2 identity.
func oRowIs(t int) int {
	switch t {
	case DCT_DCT, ADST_DCT, FLIPADST_DCT, H_DCT:
		return 0
	case DCT_ADST, ADST_ADST, DCT_FLIPADST, FLIPADST_FLIPADST, ADST_FLIPADST, FLIPADST_ADST, H_ADST, H_FLIPADST:
		return 1
	}
	return 2
}

func oColIs(t int) int {
	switch t {
	case DCT_DCT, DCT_ADST, DCT_FLIPADST, V_DCT:
		return 0
	case ADST_DCT, ADST_ADST, FLIPADST_DCT, FLIPADST_FLIPADST, ADST_FLIPADST, FLIPADST_ADST, V_ADST, V_FLIPADST:
		return 1
	}
	return 2
}

// allowedTypes is get_tx_set (6120-6135) as a list of legal types per size.
func allowedTypes(txSz int) []int {
	w, h := TxWidthLog2[txSz], TxHeightLog2[txSz]
	if w == 6 || h == 6 {
		return []int{DCT_DCT}
	}
	if w == 5 || h == 5 {
		return []int{DCT_DCT, IDTX}
	}
	var out []int
	for t := 0; t < TxTypes; t++ {
		if w == 4 && h == 4 && (t >= V_ADST) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func randDQ(rng *rand.Rand, n, bd, mode int) []int32 {
	mx := int64(1) << (7 + bd)
	dq := make([]int32, n)
	for i := range dq {
		switch mode {
		case 0: // uniform full range
			dq[i] = int32(rng.Int63n(2*mx) - mx)
		case 1: // sparse, full range
			if rng.Intn(8) == 0 {
				dq[i] = int32(rng.Int63n(2*mx) - mx)
			}
		case 2: // extremes, alternating signs
			dq[i] = int32(mx - 1)
			if (i+rng.Intn(2))&1 == 1 {
				dq[i] = int32(-mx)
			}
		default: // conforming-ish small values
			dq[i] = int32(rng.Intn(2001) - 1000)
		}
	}
	return dq
}

func TestInverse2DAgainstBigOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	rounds := 6
	if testing.Short() {
		rounds = 1
	}
	for txSz := 0; txSz < TxSizesAll; txSz++ {
		w, h := 1<<TxWidthLog2[txSz], 1<<TxHeightLog2[txSz]
		n := min(w, 32) * min(h, 32)
		for _, bd := range []int{8, 10, 12} {
			for _, tt := range allowedTypes(txSz) {
				for r := 0; r < rounds; r++ {
					dq := randDQ(rng, n, bd, r%4)
					got := make([]int32, w*h)
					Inverse2D(got, dq, txSz, tt, false, bd)
					want := oracle2D(dq, txSz, tt, false, bd)
					for k := range want {
						if int64(got[k]) != want[k] {
							t.Fatalf("txSz %d type %d bd %d mode %d: [%d] got %d want %d", txSz, tt, bd, r%4, k, got[k], want[k])
						}
					}
				}
			}
		}
	}
}

func TestWHTAgainstBigOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for _, bd := range []int{8, 10, 12} {
		for r := 0; r < 2000; r++ {
			dq := randDQ(rng, 16, bd, r%2*3)
			got := make([]int32, 16)
			Inverse2D(got, dq, TX4X4, DCT_DCT, true, bd)
			want := oracle2D(dq, TX4X4, DCT_DCT, true, bd)
			for k := range want {
				if int64(got[k]) != want[k] {
					t.Fatalf("bd %d: [%d] got %d want %d", bd, k, got[k], want[k])
				}
			}
		}
	}
}

// TestCosTable proves the transcribed Cos128_Lookup is 4096*cos(i*pi/128).
func TestCosTable(t *testing.T) {
	for i, v := range Cos128Lookup {
		if want := int32(math.Round(4096 * math.Cos(float64(i)*math.Pi/128))); v != want {
			t.Errorf("Cos128Lookup[%d]=%d want %d", i, v, want)
		}
	}
}

// TestDCTIsADCT checks the step lists against the definition: the inverse
// DCT of a small input equals the float cosine sum, within the rounding
// error of the integer butterflies. A wrong step list in both
// transcriptions would still fail here.
func TestDCTIsADCT(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for n := 2; n <= 6; n++ {
		N := 1 << n
		for r := 0; r < 20; r++ {
			x := make([]int64, N)
			in := make([]int64, N)
			for i := range x {
				x[i] = int64(rng.Intn(2001) - 1000)
				in[i] = x[i]
			}
			z := tx{t: x, r: 30}
			z.dct(n)
			for k := 0; k < N; k++ {
				s := float64(in[0]) * math.Cos(math.Pi/4)
				for m := 1; m < N; m++ {
					s += float64(in[m]) * math.Cos(float64(2*k+1)*float64(m)*math.Pi/float64(2*N))
				}
				if math.Abs(s-float64(x[k])) > 3+float64(n) {
					t.Fatalf("n=%d k=%d: dct %d, float %.2f", n, k, x[k], s)
				}
			}
		}
	}
}
