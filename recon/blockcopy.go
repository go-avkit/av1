package recon

// BlockCopyScratch is the working space of PredictBlockCopy: one row more
// than the largest block (128 rows of 128 samples).
type BlockCopyScratch [129 * 128]int32

// BlockCopyParams describes one intra block copy prediction (7.11.3 with
// use_intrabc equal to 1).
type BlockCopyParams struct {
	// X, Y: top-left sample of the block in the plane; W, H: its size.
	X, Y, W, H int
	// MvRow, MvCol: the motion vector in 1/8 luma samples (Mv[0], Mv[1]).
	MvRow, MvCol int
	// SubX, SubY: the subsampling of the plane.
	SubX, SubY int
	// LastX, LastY: the bottom-right sample of the reference plane, that is
	// ((MiCols*4 + subX) >> subX) - 1 and the same for rows (step 11 of 7.11.3.1).
	LastX, LastY int
	// OutW, OutH: how much of the W x H block fits in the buffer; the rest is
	// computed by no one (it lies beyond the frame padding and is never read).
	OutW, OutH int
	BitDepth   int
}

// BlockCopyStart is the motion vector scaling process (7.11.3.3) for a
// reference of the size of the current frame (xScale = yScale = 1 << 14): the
// position of the block in the reference in 1/1024 sample.
func BlockCopyStart(x, y, mvRow, mvCol, subX, subY int) (startX, startY int) {
	const halfSample = 8 // 1 << (SUBPEL_BITS - 1)
	origX := x<<4 + (2*mvCol)>>subX + halfSample
	origY := y<<4 + (2*mvRow)>>subY + halfSample
	baseX := origX<<14 - halfSample<<14
	baseY := origY<<14 - halfSample<<14
	return round2Signed(baseX, 8) + 32, round2Signed(baseY, 8) + 32
}

func round2Signed(x int, n uint) int {
	if x < 0 {
		return -((-x + 1<<(n-1)) >> n)
	}
	return (x + 1<<(n-1)) >> n
}

// PredictBlockCopy is the block inter prediction process (7.11.3.4) for intra
// block copy: the reference is the plane being decoded (pix itself), the step
// is 1024, the filter is BILINEAR (whose taps are 128 - 8f and 8f at positions
// 0 and 1), and the rounding variables are those of a non-compound block
// (InterRound0 = 3, InterRound1 = 11, InterPostRound = 0). Source samples are
// clamped to the plane (0..LastX, 0..LastY). tmp must be a BlockCopyScratch
// (or a slice of at least (H+1)*W entries).
func PredictBlockCopy(pix []uint16, stride int, p BlockCopyParams, tmp []int32) {
	startX, startY := BlockCopyStart(p.X, p.Y, p.MvRow, p.MvCol, p.SubX, p.SubY)
	fx, fy := int32(startX>>6)&15, int32(startY>>6)&15
	x0, y0 := startX>>10, startY>>10
	w, h := p.W, p.H
	hx0, hx1 := 128-8*fx, 8*fx
	vy0, vy1 := 128-8*fy, 8*fy
	for r := 0; r <= h; r++ {
		row := pix[min(max(y0+r, 0), p.LastY)*stride:]
		for c := 0; c < w; c++ {
			a := int32(row[min(max(x0+c, 0), p.LastX)])
			b := int32(row[min(max(x0+c+1, 0), p.LastX)])
			tmp[r*w+c] = (hx0*a + hx1*b + 4) >> 3
		}
	}
	mx := int32(1)<<p.BitDepth - 1
	for r := 0; r < min(h, p.OutH); r++ {
		out := pix[(p.Y+r)*stride+p.X:]
		for c := 0; c < min(w, p.OutW); c++ {
			s := vy0*tmp[r*w+c] + vy1*tmp[(r+1)*w+c]
			out[c] = uint16(min(max((s+1<<10)>>11, 0), mx))
		}
	}
}
