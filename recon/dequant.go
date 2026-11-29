package recon

// NoQM is the SegQMLevel value for which the quantiser matrix is not used.
const NoQM = 15

// DcQ is dc_q(b) of 7.12.2 for the given bit depth (8, 10 or 12).
func DcQ(bitDepth, b int) int32 {
	return DcQlookup[(bitDepth-8)>>1][clip3i(0, 255, b)]
}

// AcQ is ac_q(b) of 7.12.2.
func AcQ(bitDepth, b int) int32 {
	return AcQlookup[(bitDepth-8)>>1][clip3i(0, 255, b)]
}

func clip3i(lo, hi, x int) int {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

// DequantDenom is dqDenom of 7.12.3.
func DequantDenom(txSz int) int64 {
	switch txSz {
	case TX32X32, TX16X32, TX32X16, TX16X64, TX64X16:
		return 2
	case TX64X64, TX32X64, TX64X32:
		return 4
	}
	return 1
}

// Dequant is step 1 of 7.12.3. quant holds the signed coefficient tokens
// (already masked to 20 bits), min(h,32) rows of min(w,32) entries; dq
// receives Dequant in the same layout. dcQ and acQ are get_dc_quant and
// get_ac_quant of the plane. qmLevel is SegQMLevel[plane][segment_id] when
// using_qmatrix is set, or NoQM; chroma selects the matrix set (plane > 0).
func Dequant(dq, quant []int32, txSz, txType int, dcQ, acQ int32, qmLevel int, chroma bool, bitDepth int) {
	tw := min(1<<TxWidthLog2[txSz], 32)
	th := min(1<<TxHeightLog2[txSz], 32)
	denom := DequantDenom(txSz)
	useQM := qmLevel < NoQM && txType < IDTX
	c := 0
	if chroma {
		c = 1
	}
	lim := int64(1) << (7 + bitDepth)
	for i := 0; i < th; i++ {
		for j := 0; j < tw; j++ {
			q := int64(acQ)
			if i == 0 && j == 0 {
				q = int64(dcQ)
			}
			if useQM {
				m := int64(QuantizerMatrix[qmLevel][c][int(QmOffset[txSz])+i*tw+j])
				q = (q*m + 16) >> 5
			}
			v := int64(quant[i*tw+j]) * q
			neg := v < 0
			if neg {
				v = -v
			}
			v = (v & 0xFFFFFF) / denom
			if neg {
				v = -v
			}
			dq[i*tw+j] = int32(clip3(-lim, lim-1, v))
		}
	}
}
