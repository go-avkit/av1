package recon

import "sync"

// Wedge directions (7.11.3.11).
const (
	wedgeHorizontal = iota
	wedgeVertical
	wedgeOblique27
	wedgeOblique63
	wedgeOblique117
	wedgeOblique153
)

const (
	maskMasterSize = 64
	wedgeTypes     = 16
)

// wedgeCodebook is Wedge_Codebook[shape][index] = {direction, xoff, yoff}.
var wedgeCodebook = [3][wedgeTypes][3]int{
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeHorizontal, 4, 2}, {wedgeHorizontal, 4, 4}, {wedgeHorizontal, 4, 6}, {wedgeVertical, 4, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeVertical, 2, 4}, {wedgeVertical, 4, 4}, {wedgeVertical, 6, 4}, {wedgeHorizontal, 4, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeHorizontal, 4, 2}, {wedgeHorizontal, 4, 6}, {wedgeVertical, 2, 4}, {wedgeVertical, 6, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
}

type wedgeKey struct{ w, h int }

var (
	wedgeOnce  sync.Once
	wedgeTable map[wedgeKey]*[2][wedgeTypes][]uint8
)

// wedgeSizes are the block sizes with Wedge_Bits > 0.
var wedgeSizes = [][2]int{{8, 8}, {8, 16}, {16, 8}, {16, 16}, {16, 32}, {32, 16}, {32, 32}, {8, 32}, {32, 8}}

func initWedge() {
	var master [6][maskMasterSize][maskMasterSize]uint8
	const w, h = maskMasterSize, maskMasterSize
	for j := 0; j < w; j++ {
		shift := maskMasterSize / 4
		for i := 0; i < h; i += 2 {
			master[wedgeOblique63][i][j] = WedgeMasterObliqueEven[clip3i(0, maskMasterSize-1, j-shift)]
			shift--
			master[wedgeOblique63][i+1][j] = WedgeMasterObliqueOdd[clip3i(0, maskMasterSize-1, j-shift)]
			master[wedgeVertical][i][j] = WedgeMasterVertical[j]
			master[wedgeVertical][i+1][j] = WedgeMasterVertical[j]
		}
	}
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			msk := master[wedgeOblique63][i][j]
			master[wedgeOblique27][j][i] = msk
			master[wedgeOblique117][i][w-1-j] = 64 - msk
			master[wedgeOblique153][w-1-j][i] = 64 - msk
			master[wedgeHorizontal][j][i] = master[wedgeVertical][i][j]
		}
	}
	wedgeTable = make(map[wedgeKey]*[2][wedgeTypes][]uint8)
	for _, sz := range wedgeSizes {
		bw, bh := sz[0], sz[1]
		shape := 2
		if bh > bw {
			shape = 0
		} else if bh < bw {
			shape = 1
		}
		t := new([2][wedgeTypes][]uint8)
		for wedge := 0; wedge < wedgeTypes; wedge++ {
			cb := wedgeCodebook[shape][wedge]
			dir := cb[0]
			xoff := maskMasterSize/2 - (cb[1]*bw)>>3
			yoff := maskMasterSize/2 - (cb[2]*bh)>>3
			sum := 0
			for i := 0; i < bw; i++ {
				sum += int(master[dir][yoff][xoff+i])
			}
			for i := 1; i < bh; i++ {
				sum += int(master[dir][yoff+i][xoff])
			}
			avg := (sum + (bw+bh-1)/2) / (bw + bh - 1)
			flip := 0
			if avg < 32 {
				flip = 1
			}
			a, b := make([]uint8, bw*bh), make([]uint8, bw*bh)
			for i := 0; i < bh; i++ {
				for j := 0; j < bw; j++ {
					m := master[dir][yoff+i][xoff+j]
					a[i*bw+j] = m
					b[i*bw+j] = 64 - m
				}
			}
			t[flip][wedge] = a
			t[1-flip][wedge] = b
		}
		wedgeTable[wedgeKey{bw, bh}] = t
	}
}

// WedgeMask returns WedgeMasks[bsize][sign][index] for a block of bw by bh luma
// samples (row-major, stride bw), or nil when the size has no wedge.
func WedgeMask(bw, bh, sign, index int) []uint8 {
	wedgeOnce.Do(initWedge)
	t := wedgeTable[wedgeKey{bw, bh}]
	if t == nil || sign < 0 || sign > 1 || index < 0 || index >= wedgeTypes {
		return nil
	}
	return t[sign][index]
}

// DiffWeightMask is the difference weight mask process (7.11.3.12). mask has
// stride maskStride; p0 and p1 have stride w.
func DiffWeightMask(mask []uint8, maskStride int, p0, p1 []int32, w, h int, bitDepth int, postRound uint, maskType int) {
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			d := p0[i*w+j] - p1[i*w+j]
			if d < 0 {
				d = -d
			}
			d = int32(round2(int64(d), uint(bitDepth-8)+postRound))
			m := clip3i(0, 64, 38+int(d)/16)
			if maskType != 0 {
				m = 64 - m
			}
			mask[i*maskStride+j] = uint8(m)
		}
	}
}

// IntraVariantMask is the intra mode variant mask process (7.11.3.13).
// mode is 0 for II_DC_PRED, 1 II_V_PRED, 2 II_H_PRED, 3 II_SMOOTH_PRED.
func IntraVariantMask(mask []uint8, maskStride, w, h, mode int) {
	sizeScale := 128 / max(h, w)
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			var m uint8 = 32
			switch mode {
			case 1:
				m = IiWeights1d[i*sizeScale]
			case 2:
				m = IiWeights1d[j*sizeScale]
			case 3:
				m = IiWeights1d[min(i, j)*sizeScale]
			}
			mask[i*maskStride+j] = m
		}
	}
}

// MaskBlend is the mask blend process (7.11.3.14). dst is CurrFrame at the
// region (stride dstStride); preds have stride w; mask has stride maskStride.
// directMask selects the unsubsampled lookup (interintra without a wedge, or no
// subsampling).
func MaskBlend(dst []uint16, dstStride int, p0, p1 []int32, mask []uint8, maskStride, w, h, subX, subY int,
	directMask, interintra bool, postRound uint, bitDepth int) {
	maxV := int32(1)<<uint(bitDepth) - 1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var m int32
			switch {
			case (subX == 0 && subY == 0) || directMask:
				m = int32(mask[y*maskStride+x])
			case subX != 0 && subY == 0:
				m = (int32(mask[y*maskStride+2*x]) + int32(mask[y*maskStride+2*x+1]) + 1) >> 1
			case subX == 0 && subY != 0:
				m = (int32(mask[2*y*maskStride+x]) + int32(mask[(2*y+1)*maskStride+x]) + 1) >> 1
			default:
				m = (int32(mask[2*y*maskStride+2*x]) + int32(mask[2*y*maskStride+2*x+1]) +
					int32(mask[(2*y+1)*maskStride+2*x]) + int32(mask[(2*y+1)*maskStride+2*x+1]) + 2) >> 2
			}
			d := &dst[y*dstStride+x]
			if interintra {
				pred0 := min(max(int32(round2(int64(p0[y*w+x]), postRound)), 0), maxV)
				pred1 := int32(*d)
				*d = uint16((m*pred1 + (64-m)*pred0 + 32) >> 6)
			} else {
				v := int32(round2(int64(m*p0[y*w+x]+(64-m)*p1[y*w+x]), 6+postRound))
				*d = uint16(min(max(v, 0), maxV))
			}
		}
	}
}

// ObmcMask is get_obmc_mask (7.11.3.9).
func ObmcMask(length int) []uint8 {
	switch length {
	case 2:
		return ObmcMask2[:]
	case 4:
		return ObmcMask4[:]
	case 8:
		return ObmcMask8[:]
	case 16:
		return ObmcMask16[:]
	}
	return ObmcMask32[:]
}

// ObmcBlend is the overlap blending process (7.11.3.10). obmc holds the
// neighbour prediction (already clipped, stride predW).
func ObmcBlend(dst []uint16, dstStride int, obmc []int32, predW, predH, pass int, mask []uint8) {
	for i := 0; i < predH; i++ {
		for j := 0; j < predW; j++ {
			var m int32
			if pass == 0 {
				m = int32(mask[i])
			} else {
				m = int32(mask[j])
			}
			d := &dst[i*dstStride+j]
			*d = uint16((m*int32(*d) + (64-m)*obmc[i*predW+j] + 32) >> 6)
		}
	}
}
