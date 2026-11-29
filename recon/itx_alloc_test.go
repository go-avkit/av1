package recon

import "testing"

// TestInverse2DNoAlloc holds that the inverse transform needs no memory but
// the caller's dq and res, for every transform size and both the ordinary and
// the lossless path.
func TestInverse2DNoAlloc(t *testing.T) {
	dq := make([]int32, 32*32)
	res := make([]int32, 64*64)
	for i := range dq {
		dq[i] = int32(i%97 - 48)
	}
	for txSz := range TxWidthLog2 {
		types := 1 // DCT_DCT: the only type of a 32 or 64 sample side
		if TxWidthLog2[txSz] <= 4 && TxHeightLog2[txSz] <= 4 {
			types = 16 // every ADST and identity combination
		}
		for txType := 0; txType < types; txType++ {
			lossless := txSz == 0 && txType == 0
			if n := testing.AllocsPerRun(5, func() { Inverse2D(res, dq, txSz, txType, lossless, 8) }); n != 0 {
				t.Errorf("tx size %d type %d: %v allocations", txSz, txType, n)
			}
		}
	}
}
