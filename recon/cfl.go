package recon

// PredictPalette is 7.11.4: it writes palette[cmap[(y*4+i)*cmapStride + x*4+j]]
// into the w x h block at (startX, startY) of pl. x and y are in 4x4 units
// relative to the block origin, as in the specification.
func PredictPalette[P Pixel](pl []P, stride, startX, startY, x, y, txSz int, palette []uint16, cmap []uint8, cmapStride int) {
	w, h := 1<<TxWidthLog2[txSz], 1<<TxHeightLog2[txSz]
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			pl[(startY+i)*stride+startX+j] = P(palette[cmap[(y*4+i)*cmapStride+x*4+j]])
		}
	}
}

// CflParams are the inputs of the chroma-from-luma process (7.11.5).
type CflParams struct {
	StartX, StartY     int // top-left sample in the chroma plane
	TxSz               int
	SubX, SubY         int
	Alpha              int // CflAlphaU or CflAlphaV
	MaxLumaW, MaxLumaH int
	BitDepth           int
}

// PredictCfl is 7.11.5. chroma holds the DC prediction already written by the
// intra process; luma is the reconstructed luma plane.
func PredictCfl[P Pixel](chroma []P, cstride int, luma []P, lstride int, p CflParams) {
	w, h := 1<<TxWidthLog2[p.TxSz], 1<<TxHeightLog2[p.TxSz]
	var L [32 * 32]int // chroma transform blocks are at most 32x32
	avg := 0
	for i := 0; i < h; i++ {
		ly := min((p.StartY+i)<<p.SubY, p.MaxLumaH-(1<<p.SubY))
		for j := 0; j < w; j++ {
			lx := min((p.StartX+j)<<p.SubX, p.MaxLumaW-(1<<p.SubX))
			t := 0
			for dy := 0; dy <= p.SubY; dy++ {
				for dx := 0; dx <= p.SubX; dx++ {
					t += int(luma[(ly+dy)*lstride+lx+dx])
				}
			}
			v := t << (3 - p.SubX - p.SubY)
			L[i*w+j] = v
			avg += v
		}
	}
	avg = rnd2(avg, uint(TxWidthLog2[p.TxSz]+TxHeightLog2[p.TxSz]))
	maxV := 1<<p.BitDepth - 1
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			o := (p.StartY+i)*cstride + p.StartX + j
			s := round2s(p.Alpha*(L[i*w+j]-avg), 6)
			chroma[o] = P(min(maxV, max(0, int(chroma[o])+s)))
		}
	}
}
