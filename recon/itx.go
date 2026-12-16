// Package recon implements AV1 stage S2: dequantisation, inverse transforms and
// intra prediction, ported literally from the AV1 Bitstream & Decoding Process
// Specification (7.11.2, 7.11.5, 7.12, 7.13). The code here is the equality
// oracle for any faster kernel: it is plain int64 arithmetic, never wrapping.
package recon

import "github.com/go-videodsp/kernels/itx"

// Transform sizes (spec TX_*), in the spec's numbering.
const (
	TX4X4 = iota
	TX8X8
	TX16X16
	TX32X32
	TX64X64
	TX4X8
	TX8X4
	TX8X16
	TX16X8
	TX16X32
	TX32X16
	TX32X64
	TX64X32
	TX4X16
	TX16X4
	TX8X32
	TX32X8
	TX16X64
	TX64X16
	TxSizesAll
)

// Transform types (spec DCT_DCT ... H_FLIPADST), in the spec's numbering. The
// first word is the column (vertical) kernel, the second the row kernel.
const (
	DCT_DCT = iota
	ADST_DCT
	DCT_ADST
	ADST_ADST
	FLIPADST_DCT
	DCT_FLIPADST
	FLIPADST_FLIPADST
	ADST_FLIPADST
	FLIPADST_ADST
	IDTX
	V_DCT
	H_DCT
	V_ADST
	H_ADST
	V_FLIPADST
	H_FLIPADST
	TxTypes
)

// TxWidthLog2 and TxHeightLog2 are Tx_Width_Log2 and Tx_Height_Log2.
var (
	TxWidthLog2  = [TxSizesAll]int{2, 3, 4, 5, 6, 2, 3, 3, 4, 4, 5, 5, 6, 2, 4, 3, 5, 4, 6}
	TxHeightLog2 = [TxSizesAll]int{2, 3, 4, 5, 6, 3, 2, 4, 3, 5, 4, 6, 5, 4, 2, 5, 3, 6, 4}
)

type kind uint8

const (
	kDCT kind = iota
	kADST
	kIdent
)

// rowKind and colKind give the 1-D kernel used along rows and columns
// (7.13.3), and flips the flipUD/flipLR of 7.12.3.
var rowKind, colKind [TxTypes]kind
var flipUD, flipLR [TxTypes]bool

func init() {
	for _, t := range []int{DCT_DCT, ADST_DCT, FLIPADST_DCT, H_DCT} {
		rowKind[t] = kDCT
	}
	for _, t := range []int{DCT_ADST, ADST_ADST, DCT_FLIPADST, FLIPADST_FLIPADST, ADST_FLIPADST,
		FLIPADST_ADST, H_ADST, H_FLIPADST} {
		rowKind[t] = kADST
	}
	for _, t := range []int{IDTX, V_DCT, V_ADST, V_FLIPADST} {
		rowKind[t] = kIdent
	}
	for _, t := range []int{DCT_DCT, DCT_ADST, DCT_FLIPADST, V_DCT} {
		colKind[t] = kDCT
	}
	for _, t := range []int{ADST_DCT, ADST_ADST, FLIPADST_DCT, FLIPADST_FLIPADST, ADST_FLIPADST,
		FLIPADST_ADST, V_ADST, V_FLIPADST} {
		colKind[t] = kADST
	}
	for _, t := range []int{IDTX, H_DCT, H_ADST, H_FLIPADST} {
		colKind[t] = kIdent
	}
	for _, t := range []int{FLIPADST_DCT, FLIPADST_ADST, V_FLIPADST, FLIPADST_FLIPADST} {
		flipUD[t] = true
	}
	for _, t := range []int{DCT_FLIPADST, ADST_FLIPADST, H_FLIPADST, FLIPADST_FLIPADST} {
		flipLR[t] = true
	}
}

// FlipUD and FlipLR report the spec's flipUD / flipLR for a transform type.
func FlipUD(txType int) bool { return flipUD[txType] }

// FlipLR reports the spec's flipLR for a transform type.
func FlipLR(txType int) bool { return flipLR[txType] }

func round2(x int64, n uint) int64 {
	return (x + (1<<n)>>1) >> n // n = 0 adds 0
}

func clip3(lo, hi, x int64) int64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func brev(numBits int, x int) int {
	t := 0
	for i := 0; i < numBits; i++ {
		t += ((x >> i) & 1) << (numBits - 1 - i)
	}
	return t
}

func cos128(angle int) int64 {
	a := angle & 255
	switch {
	case a <= 64:
		return int64(Cos128Lookup[a])
	case a <= 128:
		return -int64(Cos128Lookup[128-a])
	case a <= 192:
		return -int64(Cos128Lookup[a-128])
	}
	return int64(Cos128Lookup[256-a])
}

func sin128(angle int) int64 { return cos128(angle - 64) }

// tx is the array T of 7.13.2 together with the clamping range r.
type tx struct {
	t []int64
	r uint
}

func (x *tx) b(a, b, angle int, flip bool) {
	ta, tb := x.t[a], x.t[b]
	c, s := cos128(angle), sin128(angle)
	u := round2(ta*c-tb*s, 12)
	v := round2(ta*s+tb*c, 12)
	if flip {
		u, v = v, u
	}
	x.t[a], x.t[b] = u, v
}

func (x *tx) h(a, b int, flip bool) {
	if flip {
		a, b = b, a
	}
	u, v := x.t[a], x.t[b]
	lo, hi := -(int64(1) << (x.r - 1)), int64(1)<<(x.r-1)-1
	x.t[a] = clip3(lo, hi, u+v)
	x.t[b] = clip3(lo, hi, u-v)
}

func (x *tx) dct(n int) {
	var cpbuf [64]int64
	cp := cpbuf[:1<<n]
	copy(cp, x.t)
	for i := range cp {
		x.t[i] = cp[brev(n, i)]
	}
	b := func(a, bb, angle int, flip int) { x.b(a, bb, angle, flip != 0) }
	h := func(a, bb, flip int) { x.h(a, bb, flip != 0) }
	if n == 6 {
		for i := 0; i < 16; i++ {
			b(32+i, 63-i, 63-4*brev(4, i), 0)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			b(16+i, 31-i, 6+(brev(3, 7-i)<<3), 0)
		}
	}
	if n == 6 {
		for i := 0; i < 16; i++ {
			h(32+i*2, 33+i*2, i&1)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			b(8+i, 15-i, 12+(brev(2, 3-i)<<4), 0)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			h(16+2*i, 17+2*i, i&1)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				b(62-i*4-j, 33+i*4+j, 60-16*brev(2, i)+64*j, 1)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			b(4+i, 7-i, 56-32*i, 0)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			h(8+2*i, 9+2*i, i&1)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				b(30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), 1)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			for j := 0; j < 2; j++ {
				h(32+i*4+j, 35+i*4-j, i&1)
			}
		}
	}
	for i := 0; i < 2; i++ {
		b(2*i, 2*i+1, 32+16*i, 1-i)
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			h(4+2*i, 5+2*i, i)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			b(14-i, 9+i, 48+64*i, 1)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				h(16+4*i+j, 19+4*i-j, i&1)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				b(61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, 1)
			}
		}
	}
	for i := 0; i < 2; i++ {
		h(i, 3-i, 0)
	}
	if n >= 3 {
		b(6, 5, 32, 1)
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				h(8+4*i+j, 11+4*i-j, i)
			}
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			b(29-i, 18+i, 48+(i>>1)*64, 1)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				h(32+8*i+j, 39+8*i-j, i&1)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 4; i++ {
			h(i, 7-i, 0)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			b(13-i, 10+i, 32, 1)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				h(16+i*8+j, 23+i*8-j, i)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			a := 112
			if i < 4 {
				a = 48
			}
			b(59-i, 36+i, a, 1)
		}
	}
	if n >= 4 {
		for i := 0; i < 8; i++ {
			h(i, 15-i, 0)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			b(27-i, 20+i, 32, 1)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			h(32+i, 47-i, 0)
			h(48+i, 63-i, 1)
		}
	}
	if n >= 5 {
		for i := 0; i < 16; i++ {
			h(i, 31-i, 0)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			b(55-i, 40+i, 32, 1)
		}
	}
	if n == 6 {
		for i := 0; i < 32; i++ {
			h(i, 63-i, 0)
		}
	}
}

func (x *tx) adstIn(n int) {
	n0 := 1 << n
	var cpbuf [16]int64
	cp := cpbuf[:n0]
	copy(cp, x.t)
	for i := 0; i < n0; i++ {
		idx := n0 - i - 1
		if i&1 != 0 {
			idx = i - 1
		}
		x.t[i] = cp[idx]
	}
}

func (x *tx) adstOut(n int) {
	n0 := 1 << n
	var cpbuf [16]int64
	cp := cpbuf[:n0]
	copy(cp, x.t)
	for i := 0; i < n0; i++ {
		a := (i >> 3) & 1
		b := ((i >> 2) & 1) ^ ((i >> 3) & 1)
		c := ((i >> 1) & 1) ^ ((i >> 2) & 1)
		d := (i & 1) ^ ((i >> 1) & 1)
		idx := ((d << 3) | (c << 2) | (b << 1) | a) >> (4 - n)
		if i&1 != 0 {
			x.t[i] = -cp[idx]
		} else {
			x.t[i] = cp[idx]
		}
	}
}

const (
	sinpi19 = 1321
	sinpi29 = 2482
	sinpi39 = 3344
	sinpi49 = 3803
)

func (x *tx) adst4() {
	t := x.t
	var s [7]int64
	s[0] = sinpi19 * t[0]
	s[1] = sinpi29 * t[0]
	s[2] = sinpi39 * t[1]
	s[3] = sinpi49 * t[2]
	s[4] = sinpi19 * t[2]
	s[5] = sinpi29 * t[3]
	s[6] = sinpi49 * t[3]
	a7 := t[0] - t[2]
	b7 := a7 + t[3]
	s[0] += s[3]
	s[1] -= s[4]
	s[3] = s[2]
	s[2] = sinpi39 * b7
	s[0] += s[5]
	s[1] -= s[6]
	x0 := s[0] + s[3]
	x1 := s[1] + s[3]
	x2 := s[2]
	x3 := s[0] + s[1]
	x3 -= s[3]
	t[0], t[1], t[2], t[3] = round2(x0, 12), round2(x1, 12), round2(x2, 12), round2(x3, 12)
}

func (x *tx) adst8() {
	b := func(a, bb, angle int) { x.b(a, bb, angle, true) }
	h := func(a, bb int) { x.h(a, bb, false) }
	x.adstIn(3)
	for i := 0; i < 4; i++ {
		b(2*i, 2*i+1, 60-16*i)
	}
	for i := 0; i < 4; i++ {
		h(i, 4+i)
	}
	for i := 0; i < 2; i++ {
		b(4+3*i, 5+i, 48-32*i)
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			h(4*j+i, 2+4*j+i)
		}
	}
	for i := 0; i < 2; i++ {
		b(2+4*i, 3+4*i, 32)
	}
	x.adstOut(3)
}

func (x *tx) adst16() {
	b := func(a, bb, angle int) { x.b(a, bb, angle, true) }
	h := func(a, bb int) { x.h(a, bb, false) }
	x.adstIn(4)
	for i := 0; i < 8; i++ {
		b(2*i, 2*i+1, 62-8*i)
	}
	for i := 0; i < 8; i++ {
		h(i, 8+i)
	}
	for i := 0; i < 2; i++ {
		b(8+2*i, 9+2*i, 56-32*i)
		b(13+2*i, 12+2*i, 8+32*i)
	}
	for i := 0; i < 4; i++ {
		for j := 0; j < 2; j++ {
			h(8*j+i, 4+8*j+i)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			b(4+8*j+3*i, 5+8*j+i, 48-32*i)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 4; j++ {
			h(4*j+i, 2+4*j+i)
		}
	}
	for i := 0; i < 4; i++ {
		b(2+4*i, 3+4*i, 32)
	}
	x.adstOut(4)
}

func (x *tx) adst(n int) {
	switch n {
	case 2:
		x.adst4()
	case 3:
		x.adst8()
	default:
		x.adst16()
	}
}

func (x *tx) wht(shift uint) {
	t := x.t
	a, c, d, b := t[0]>>shift, t[1]>>shift, t[2]>>shift, t[3]>>shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	t[0], t[1], t[2], t[3] = a, b, c, d
}

func (x *tx) ident(n int) {
	for i := 0; i < 1<<n; i++ {
		switch n {
		case 2:
			x.t[i] = round2(x.t[i]*5793, 12)
		case 3:
			x.t[i] *= 2
		case 4:
			x.t[i] = round2(x.t[i]*11586, 12)
		default:
			x.t[i] *= 4
		}
	}
}

func (x *tx) run(k kind, n int) {
	switch k {
	case kDCT:
		x.dct(n)
	case kADST:
		x.adst(n)
	default:
		x.ident(n)
	}
}

// Inverse2D is the 2D inverse transform process of 7.13.3. dq holds Dequant
// as min(h,32) rows of min(w,32) entries; res receives the h rows of w
// entries of Residual, before the flips of 7.12.3. The caller guarantees
// that dq is within the Dequant range (see Dequant); the result is then
// exact for every input, including non-conforming streams.
//
// Blocks of at most 16x16 at 8 or 10 bits (not lossless) run on the
// go-videodsp/kernels AVX2 or NEON transforms, which equal the spec
// transcription below for every dq in the Dequant range; every other call, and
// every call the kernels refuse, takes the portable path.
func Inverse2D(res, dq []int32, txSz, txType int, lossless bool, bitDepth int) {
	if useKernels && !lossless && TxWidthLog2[txSz] <= 4 && TxHeightLog2[txSz] <= 4 &&
		kernelInverse2D(res, dq, TxWidthLog2[txSz], TxHeightLog2[txSz],
			itx.AV1Kind(rowKind[txType]), itx.AV1Kind(colKind[txType]),
			int(TransformRowShift[txSz]), bitDepth) {
		return
	}
	inverse2DPortable(res, dq, txSz, txType, lossless, bitDepth)
}

// useKernels is the test toggle between the kernels and the portable path.
var useKernels = true

// kernelInverse2D is the kernels' entry point, a variable so a test can count
// the calls that reach it.
var kernelInverse2D = itx.AV1Inverse2D

// kernelKinds pins the numbering the kernels' AV1Kind shares with kind.
var _ = [1]struct{}{}[kDCT-kind(itx.AV1DCT)]
var _ = [1]struct{}{}[kADST-kind(itx.AV1ADST)]
var _ = [1]struct{}{}[kIdent-kind(itx.AV1Identity)]

// inverse2DPortable is the literal transcription of 7.13.3, the oracle.
func inverse2DPortable(res, dq []int32, txSz, txType int, lossless bool, bitDepth int) {
	log2W, log2H := TxWidthLog2[txSz], TxHeightLog2[txSz]
	w, h := 1<<log2W, 1<<log2H
	tw, th := min(w, 32), min(h, 32)
	rowShift, colShift := uint(TransformRowShift[txSz]), uint(4)
	if lossless {
		rowShift, colShift = 0, 0
	}
	rowR := uint(bitDepth + 8)
	colR := uint(max(bitDepth+6, 16))
	lo, hi := -(int64(1) << (colR - 1)), int64(1)<<(colR-1)-1
	// The row pass keeps its output in res itself (it is clipped to colR <= 22
	// bits, so it fits an int32) and the column pass overwrites each column
	// after reading it: no allocation.
	var tbuf [64]int64
	t := tbuf[:max(w, h)]
	for i := 0; i < h; i++ {
		row := tx{t: t[:w], r: rowR}
		for j := 0; j < w; j++ {
			row.t[j] = 0
			if i < th && j < tw {
				row.t[j] = int64(dq[i*tw+j])
			}
		}
		if d := log2W - log2H; d == 1 || d == -1 {
			for j := 0; j < w; j++ {
				row.t[j] = round2(row.t[j]*2896, 12)
			}
		}
		if lossless {
			row.wht(2)
		} else {
			row.run(rowKind[txType], log2W)
		}
		for j := 0; j < w; j++ {
			res[i*w+j] = int32(clip3(lo, hi, round2(row.t[j], rowShift)))
		}
	}
	for j := 0; j < w; j++ {
		col := tx{t: t[:h], r: colR}
		for i := 0; i < h; i++ {
			col.t[i] = int64(res[i*w+j])
		}
		if lossless {
			col.wht(0)
		} else {
			col.run(colKind[txType], log2H)
		}
		for i := 0; i < h; i++ {
			res[i*w+j] = int32(round2(col.t[i], colShift))
		}
	}
}

// Pixel is the sample type of a plane: uint8 at 8 bits, uint16 above.
type Pixel interface{ ~uint8 | ~uint16 }

// AddResidual is step 3 of 7.12.3: dst += res with flips and Clip1.
func AddResidual[P Pixel](dst []P, stride int, res []int32, txSz, txType, bitDepth int) {
	w, h := 1<<TxWidthLog2[txSz], 1<<TxHeightLog2[txSz]
	mx := int32(1)<<bitDepth - 1
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			xx, yy := j, i
			if flipLR[txType] {
				xx = w - j - 1
			}
			if flipUD[txType] {
				yy = h - i - 1
			}
			p := &dst[yy*stride+xx]
			*p = P(min(max(int32(*p)+res[i*w+j], 0), mx))
		}
	}
}
