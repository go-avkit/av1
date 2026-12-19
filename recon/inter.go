package recon

import (
	"math/bits"
	"unsafe"

	"github.com/go-videodsp/kernels/mc"
)

// Constants of the inter prediction processes (section 3 of the AV1 spec).
const (
	SubpelBits          = 4
	SubpelMask          = 15
	ScaleSubpelBits     = 10
	FilterBits          = 7
	WarpedModelPrecBits = 16
	warpedDiffPrecBits  = 10
	warpedPixelPrecSh   = 1 << 6
	warpParamReduceBits = 6
	divLutBits          = 8
	divLutPrecBits      = 14
	lsMvMax             = 256
	warpedTransClamp    = 1 << 23
	warpedNonDiagClamp  = 1 << 13
)

// RefPlane is one plane of a reference picture. Pix[y*Stride+x] is the sample
// at column x and row y; LastX and LastY are the coordinates of the bottom
// right sample that prediction may read (the edge is replicated beyond it).
type RefPlane struct {
	Pix          []uint16
	Stride       int
	LastX, LastY int
}

func (r *RefPlane) at(y, x int) int {
	return int(r.Pix[clip3i(0, r.LastY, y)*r.Stride+clip3i(0, r.LastX, x)])
}

// narrowFilter maps an interpolation filter to its 4-tap variant when the block
// dimension is at most 4 (7.11.3.4).
func narrowFilter(f, size int) int {
	if size <= 4 {
		switch f {
		case 0, 2: // EIGHTTAP, EIGHTTAP_SHARP
			return 4
		case 1: // EIGHTTAP_SMOOTH
			return 5
		}
	}
	return f
}

// InterBufLen is the length of the intermediate buffer BlockInter needs for a
// block of at most w by h samples predicted with a vertical step of at most
// 2048 (twice the reference scale): (2h+16) rows of w samples.
func InterBufLen(w, h int) int { return (2*h + 16) * w }

// BlockInter is the block inter prediction process (7.11.3.4). x and y give the
// block position in the reference in 1/1024 samples, stepX and stepY the sample
// step. filtH and filtV are InterpFilters[..][1] and [..][0]. pred receives h
// rows of w samples (stride w); inter is scratch of at least InterBufLen(w, h).
//
// An unscaled block whose whole 8-tap footprint lies inside the reference (the
// common case: no edge replication) runs on the go-videodsp/kernels AVX2 or
// NEON two-pass filter, which equals the loops of blockInterPortable for
// samples below 1<<bitDepth; every other block, and every call the kernels
// refuse, takes the portable loops.
func BlockInter(pred, inter []int32, ref *RefPlane, x, y, stepX, stepY, w, h, filtH, filtV int, round0, round1 uint, bitDepth int) {
	if useInterKernels && stepX == 1<<ScaleSubpelBits && stepY == 1<<ScaleSubpelBits &&
		w <= 128 && h <= 128 && bitDepth >= 8 && bitDepth <= 12 && kernelWidthOK(w) {
		x0, y0 := (x>>ScaleSubpelBits)-3, (y>>ScaleSubpelBits)-3
		need := ((h+7)*w + 1) / 2 // int32 cells of the kernel's int16 scratch
		if len(pred) >= w*h && len(inter) >= need {
			fh := &subpelFilters16[narrowFilter(filtH, w)][(x>>6)&SubpelMask]
			fv := &subpelFilters16[narrowFilter(filtV, h)][(y>>6)&SubpelMask]
			// The int32 scratch holds twice as many int16 values.
			scratch := unsafe.Slice((*int16)(unsafe.Pointer(&inter[0])), need*2)
			if x0 >= 0 && y0 >= 0 && x0+w+6 <= ref.LastX && y0+h+6 <= ref.LastY &&
				(y0+h+6)*ref.Stride+x0+w+7 <= len(ref.Pix) {
				kernelInter(pred, w, h, ref.Pix[y0*ref.Stride+x0:], ref.Stride, fh, fv, round0, round1, bitDepth, scratch)
				return
			}
			// An edge block: the footprint is copied with the edge replicated
			// (7.11.3.4's clamps) into the rest of the scratch, then filtered
			// as an interior one.
			pn := (h + 7) * (w + 7)
			if len(inter) >= need+(pn+1)/2 {
				patch := unsafe.Slice((*uint16)(unsafe.Pointer(&inter[need])), pn)
				for r := 0; r < h+7; r++ {
					row := ref.Pix[clip3i(0, ref.LastY, y0+r)*ref.Stride:]
					out := patch[r*(w+7) : r*(w+7)+w+7]
					for c := range out {
						out[c] = row[clip3i(0, ref.LastX, x0+c)]
					}
				}
				kernelInter(pred, w, h, patch, w+7, fh, fv, round0, round1, bitDepth, scratch)
				return
			}
		}
	}
	blockInterPortable(pred, inter, ref, x, y, stepX, stepY, w, h, filtH, filtV, round0, round1)
}

// kernelWidthOK reports whether mc.AV1Inter runs a SIMD routine for a block w
// samples wide on this machine. For any other width the kernels fall back to a
// scalar loop that allocates, so the caller keeps the allocation-free portable
// loops instead.
func kernelWidthOK(w int) bool { return mc.AV1InterFast(w) }

// useInterKernels is the test toggle between the kernels and the portable path.
var useInterKernels = true

// kernelInter is the kernels' entry point, a variable so a test can count the
// calls that reach it.
var kernelInter = mc.AV1Inter

// subpelFilters16 is SubpelFilters as the kernels take it (taps fit 16 bits).
var subpelFilters16 = func() (t [6][16][8]int16) {
	for i := range SubpelFilters {
		for j := range SubpelFilters[i] {
			for k, v := range SubpelFilters[i][j] {
				t[i][j][k] = int16(v)
			}
		}
	}
	return t
}()

// blockInterPortable is the literal transcription of 7.11.3.4, the oracle.
func blockInterPortable(pred, inter []int32, ref *RefPlane, x, y, stepX, stepY, w, h, filtH, filtV int, round0, round1 uint) {
	ih := (((h-1)*stepY + (1 << ScaleSubpelBits) - 1) >> ScaleSubpelBits) + 8
	fh := &SubpelFilters[narrowFilter(filtH, w)]
	fv := &SubpelFilters[narrowFilter(filtV, h)]
	rnd0 := int32(1) << round0 >> 1
	for r := 0; r < ih; r++ {
		row := inter[r*w : r*w+w]
		yy := clip3i(0, ref.LastY, (y>>ScaleSubpelBits)+r-3)
		src := ref.Pix[yy*ref.Stride:]
		for c := range row {
			p := x + stepX*c
			f := &fh[(p>>6)&SubpelMask]
			x0 := (p >> ScaleSubpelBits) - 3
			var s int32
			if x0 >= 0 && x0+7 <= ref.LastX {
				for t := 0; t < 8; t++ {
					s += f[t] * int32(src[x0+t])
				}
			} else {
				for t := 0; t < 8; t++ {
					s += f[t] * int32(src[clip3i(0, ref.LastX, x0+t)])
				}
			}
			row[c] = (s + rnd0) >> round0
		}
	}
	rnd1 := int32(1) << round1 >> 1
	for r := 0; r < h; r++ {
		p := (y & 1023) + stepY*r
		f := &fv[(p>>6)&SubpelMask]
		base := (p >> ScaleSubpelBits) * w
		out := pred[r*w : r*w+w]
		for c := range out {
			var s int32
			for t := 0; t < 8; t++ {
				s += f[t] * inter[base+t*w+c]
			}
			out[c] = (s + rnd1) >> round1
		}
	}
}

// ResolveDivisor is the resolve divisor process (7.11.3.7).
func ResolveDivisor(d int64) (divShift int, divFactor int64) {
	a := d
	if a < 0 {
		a = -a
	}
	n := bits.Len64(uint64(a)) - 1
	e := a - 1<<uint(n)
	var f int64
	if n > divLutBits {
		f = round2(e, uint(n-divLutBits))
	} else {
		f = e << uint(divLutBits-n)
	}
	divFactor = int64(DivLut[f])
	if d < 0 {
		divFactor = -divFactor
	}
	return n + divLutPrecBits, divFactor
}

func r2s64(x int64, n uint) int64 {
	// For n == 0, 1<<(n-1) shifts by a huge count and is 0 in Go, so both
	// branches return x (TestR2s64 pins n == 0).
	if x >= 0 {
		return (x + 1<<(n-1)) >> n
	}
	return -((-x + 1<<(n-1)) >> n)
}

// SetupShear is the setup shear process (7.11.3.6).
func SetupShear(wp *[6]int32) (valid bool, alpha, beta, gamma, delta int32) {
	p2, p3, p4, p5 := int64(wp[2]), int64(wp[3]), int64(wp[4]), int64(wp[5])
	alpha0 := clip3(-32768, 32767, p2-1<<WarpedModelPrecBits)
	beta0 := clip3(-32768, 32767, p3)
	divShift, divFactor := ResolveDivisor(p2)
	v := p4 << WarpedModelPrecBits
	gamma0 := clip3(-32768, 32767, r2s64(v*divFactor, uint(divShift)))
	w := p3 * p4
	delta0 := clip3(-32768, 32767, p5-r2s64(w*divFactor, uint(divShift))-1<<WarpedModelPrecBits)
	red := func(x int64) int32 { return int32(r2s64(x, warpParamReduceBits) << warpParamReduceBits) }
	alpha, beta, gamma, delta = red(alpha0), red(beta0), red(gamma0), red(delta0)
	absI := func(x int32) int64 {
		if x < 0 {
			return -int64(x)
		}
		return int64(x)
	}
	if 4*absI(alpha)+7*absI(beta) >= 1<<WarpedModelPrecBits {
		return false, alpha, beta, gamma, delta
	}
	if 4*absI(gamma)+4*absI(delta) >= 1<<WarpedModelPrecBits {
		return false, alpha, beta, gamma, delta
	}
	return true, alpha, beta, gamma, delta
}

// useWarpKernels is the test toggle between the kernels and the portable path.
var useWarpKernels = true

// warpHook, when set by a test, is called once per kernel call. It is a plain
// func() so the kernel is called directly and the patch stays on the stack.
var warpHook func()

// warpPatchHook, when set by a test, is called once per section read from the
// clamped copy (the edge path); the others are read in place.
var warpPatchHook func()

// warpFilters16 is WarpedFilters as the kernels take it (taps fit 16 bits).
var warpFilters16 = func() *mc.AV1WarpFilters {
	var t [193][8]int16
	for i := range WarpedFilters {
		for j, v := range WarpedFilters[i] {
			t[i][j] = int16(v)
		}
	}
	return mc.NewAV1WarpFilters(&t)
}()

// warpFootprint is the side of the reference square one 8x8 section reads.
const warpFootprint = 15

// BlockWarp is the block warp process (7.11.3.5) for the 8x8 section at (i8, j8)
// of a block of w by h samples at (x, y) in a plane subsampled by subX, subY.
// pred has stride w. Samples of ref are below 1<<bitDepth.
//
// A section with a valid shear runs on the go-videodsp/kernels warp routine
// (AVX2, NEON, or its scalar loops), which equals blockWarpPortable; the 15 by
// 15 footprint is read in place when it lies inside the reference and from a
// clamped copy otherwise. An invalid shear takes the portable loops.
func BlockWarp(pred []int32, ref *RefPlane, wp *[6]int32, x, y, i8, j8, w, h, subX, subY int, round0, round1 uint, bitDepth int) {
	if !useWarpKernels || bitDepth < 8 || bitDepth > 12 {
		blockWarpPortable(pred, ref, wp, x, y, i8, j8, w, h, subX, subY, round0, round1)
		return
	}
	valid, alpha, beta, gamma, delta := SetupShear(wp)
	nc, nr := min(8, w-j8*8), min(8, h-i8*8)
	if !valid || nc < 1 || nr < 1 || round0 > 30 || round1 > 30 || len(pred) < (i8*8+nr-1)*w+j8*8+nc {
		blockWarpPortable(pred, ref, wp, x, y, i8, j8, w, h, subX, subY, round0, round1)
		return
	}
	ix4, iy4, sx4, sy4 := warpPosition(wp, x, y, i8, j8, subX, subY)
	x0, y0 := ix4-7, iy4-7
	src, ss := ref.Pix, ref.Stride
	if x0 >= 0 && y0 >= 0 && x0+warpFootprint-1 <= ref.LastX && y0+warpFootprint-1 <= ref.LastY &&
		(y0+warpFootprint-1)*ref.Stride+x0+warpFootprint <= len(ref.Pix) {
		src = ref.Pix[y0*ss+x0:]
	} else {
		var patch [warpFootprint * warpFootprint]uint16
		for r := 0; r < warpFootprint; r++ {
			for c := 0; c < warpFootprint; c++ {
				patch[r*warpFootprint+c] = uint16(ref.at(y0+r, x0+c))
			}
		}
		src, ss = patch[:], warpFootprint
		if warpPatchHook != nil {
			warpPatchHook()
		}
	}
	if warpHook != nil {
		warpHook()
	}
	mc.AV1WarpBlock(pred[i8*8*w+j8*8:], w, nc, nr, src, ss, warpFilters16,
		sx4, sy4, int(alpha), int(beta), int(gamma), int(delta), round0, round1, bitDepth)
}

// warpPosition is the position step of 7.11.3.5: the integer and the 1/65536
// parts of the warped centre of the section.
func warpPosition(wp *[6]int32, x, y, i8, j8, subX, subY int) (ix4, iy4, sx4, sy4 int) {
	srcX := int64((x + j8*8 + 4) << uint(subX))
	srcY := int64((y + i8*8 + 4) << uint(subY))
	dstX := int64(wp[2])*srcX + int64(wp[3])*srcY + int64(wp[0])
	dstY := int64(wp[4])*srcX + int64(wp[5])*srcY + int64(wp[1])
	x4 := dstX >> uint(subX)
	y4 := dstY >> uint(subY)
	return int(x4 >> WarpedModelPrecBits), int(y4 >> WarpedModelPrecBits),
		int(x4 & (1<<WarpedModelPrecBits - 1)), int(y4 & (1<<WarpedModelPrecBits - 1))
}

// blockWarpPortable is the literal transcription of 7.11.3.5, the oracle.
func blockWarpPortable(pred []int32, ref *RefPlane, wp *[6]int32, x, y, i8, j8, w, h, subX, subY int, round0, round1 uint) {
	_, alpha, beta, gamma, delta := SetupShear(wp)
	ix4, iy4, sx4, sy4 := warpPosition(wp, x, y, i8, j8, subX, subY)
	var inter [15][8]int32
	for i1 := -7; i1 < 8; i1++ {
		for i2 := -4; i2 < 4; i2++ {
			sx := sx4 + int(alpha)*i2 + int(beta)*i1
			offs := int(round2(int64(sx), warpedDiffPrecBits)) + warpedPixelPrecSh
			var s int32
			for i3 := 0; i3 < 8; i3++ {
				s += WarpedFilters[offs][i3] * int32(ref.at(iy4+i1, ix4+i2-3+i3))
			}
			inter[i1+7][i2+4] = int32(round2(int64(s), round0))
		}
	}
	for i1 := -4; i1 < min(4, h-i8*8-4); i1++ {
		for i2 := -4; i2 < min(4, w-j8*8-4); i2++ {
			sy := sy4 + int(gamma)*i2 + int(delta)*i1
			offs := int(round2(int64(sy), warpedDiffPrecBits)) + warpedPixelPrecSh
			var s int32
			for i3 := 0; i3 < 8; i3++ {
				s += WarpedFilters[offs][i3] * inter[i1+i3+4][i2+4]
			}
			pred[(i8*8+i1+4)*w+j8*8+i2+4] = int32(round2(int64(s), round1))
		}
	}
}

func lsProduct(a, b int64) int64 { return ((a * b) >> 2) + (a + b) }

// WarpEstimate is the warp estimation process (7.11.3.8). cand holds the
// samples (sy, sx, dy, dx) in 1/8 samples; midY and midX locate the block
// centre in luma samples and mv is Mv[0]. The result is LocalWarpParams and
// LocalValid.
func WarpEstimate(cand [][4]int32, midY, midX int, mv [2]int32) (params [6]int32, valid bool) {
	var a [2][2]int64
	var bx, by [2]int64
	suy := int64(midY) * 8
	sux := int64(midX) * 8
	duy := suy + int64(mv[0])
	dux := sux + int64(mv[1])
	for _, c := range cand {
		sy := int64(c[0]) - suy
		sx := int64(c[1]) - sux
		dy := int64(c[2]) - duy
		dx := int64(c[3]) - dux
		if abs64(sx-dx) < lsMvMax && abs64(sy-dy) < lsMvMax {
			a[0][0] += lsProduct(sx, sx) + 8
			a[0][1] += lsProduct(sx, sy) + 4
			a[1][1] += lsProduct(sy, sy) + 8
			bx[0] += lsProduct(sx, dx) + 8
			bx[1] += lsProduct(sy, dx) + 4
			by[0] += lsProduct(sx, dy) + 4
			by[1] += lsProduct(sy, dy) + 8
		}
	}
	det := a[0][0]*a[1][1] - a[0][1]*a[0][1]
	if det == 0 {
		return params, false
	}
	divShift, divFactor := ResolveDivisor(det)
	divShift -= WarpedModelPrecBits
	if divShift < 0 {
		divFactor <<= uint(-divShift)
		divShift = 0
	}
	nondiag := func(v int64) int32 {
		return int32(clip3(-warpedNonDiagClamp+1, warpedNonDiagClamp-1, r2s64(v*divFactor, uint(divShift))))
	}
	diag := func(v int64) int32 {
		return int32(clip3(1<<WarpedModelPrecBits-warpedNonDiagClamp+1, 1<<WarpedModelPrecBits+warpedNonDiagClamp-1,
			r2s64(v*divFactor, uint(divShift))))
	}
	params[2] = diag(a[1][1]*bx[0] - a[0][1]*bx[1])
	params[3] = nondiag(-a[0][1]*bx[0] + a[0][0]*bx[1])
	params[4] = nondiag(a[1][1]*by[0] - a[0][1]*by[1])
	params[5] = diag(-a[0][1]*by[0] + a[0][0]*by[1])
	vx := int64(mv[1])*(1<<(WarpedModelPrecBits-3)) -
		(int64(midX)*(int64(params[2])-1<<WarpedModelPrecBits) + int64(midY)*int64(params[3]))
	vy := int64(mv[0])*(1<<(WarpedModelPrecBits-3)) -
		(int64(midX)*int64(params[4]) + int64(midY)*(int64(params[5])-1<<WarpedModelPrecBits))
	params[0] = int32(clip3(-warpedTransClamp, warpedTransClamp-1, vx))
	params[1] = int32(clip3(-warpedTransClamp, warpedTransClamp-1, vy))
	return params, true
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
