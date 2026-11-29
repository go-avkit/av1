package block

import (
	"testing"

	"github.com/go-avkit/av1/recon"
)

// recon cannot import block, so the constants it shares with it are written
// twice; they must agree.
func TestReconConstantsAgree(t *testing.T) {
	pairs := []struct {
		name string
		a, b int
	}{
		{"TX_4X4", TX_4X4, recon.TX4X4}, {"TX_8X8", TX_8X8, recon.TX8X8},
		{"TX_16X16", TX_16X16, recon.TX16X16}, {"TX_32X32", TX_32X32, recon.TX32X32},
		{"TX_64X64", TX_64X64, recon.TX64X64}, {"TX_4X8", TX_4X8, recon.TX4X8},
		{"TX_8X4", TX_8X4, recon.TX8X4}, {"TX_8X16", TX_8X16, recon.TX8X16},
		{"TX_16X8", TX_16X8, recon.TX16X8}, {"TX_16X32", TX_16X32, recon.TX16X32},
		{"TX_32X16", TX_32X16, recon.TX32X16}, {"TX_32X64", TX_32X64, recon.TX32X64},
		{"TX_64X32", TX_64X32, recon.TX64X32}, {"TX_4X16", TX_4X16, recon.TX4X16},
		{"TX_16X4", TX_16X4, recon.TX16X4}, {"TX_8X32", TX_8X32, recon.TX8X32},
		{"TX_32X8", TX_32X8, recon.TX32X8}, {"TX_16X64", TX_16X64, recon.TX16X64},
		{"TX_64X16", TX_64X16, recon.TX64X16}, {"TX_SIZES_ALL", TX_SIZES_ALL, recon.TxSizesAll},
		{"DCT_DCT", DCT_DCT, recon.DCT_DCT}, {"ADST_DCT", ADST_DCT, recon.ADST_DCT},
		{"DCT_ADST", DCT_ADST, recon.DCT_ADST}, {"ADST_ADST", ADST_ADST, recon.ADST_ADST},
		{"FLIPADST_DCT", FLIPADST_DCT, recon.FLIPADST_DCT}, {"DCT_FLIPADST", DCT_FLIPADST, recon.DCT_FLIPADST},
		{"FLIPADST_FLIPADST", FLIPADST_FLIPADST, recon.FLIPADST_FLIPADST},
		{"ADST_FLIPADST", ADST_FLIPADST, recon.ADST_FLIPADST}, {"FLIPADST_ADST", FLIPADST_ADST, recon.FLIPADST_ADST},
		{"IDTX", IDTX, recon.IDTX}, {"V_DCT", V_DCT, recon.V_DCT}, {"H_DCT", H_DCT, recon.H_DCT},
		{"V_ADST", V_ADST, recon.V_ADST}, {"H_ADST", H_ADST, recon.H_ADST},
		{"V_FLIPADST", V_FLIPADST, recon.V_FLIPADST}, {"H_FLIPADST", H_FLIPADST, recon.H_FLIPADST},
		{"DC_PRED", DC_PRED, recon.DC_PRED}, {"V_PRED", V_PRED, recon.V_PRED}, {"H_PRED", H_PRED, recon.H_PRED},
		{"D45_PRED", D45_PRED, recon.D45_PRED}, {"D135_PRED", D135_PRED, recon.D135_PRED},
		{"D113_PRED", D113_PRED, recon.D113_PRED}, {"D157_PRED", D157_PRED, recon.D157_PRED},
		{"D203_PRED", D203_PRED, recon.D203_PRED}, {"D67_PRED", D67_PRED, recon.D67_PRED},
		{"SMOOTH_PRED", SMOOTH_PRED, recon.SMOOTH_PRED}, {"SMOOTH_V_PRED", SMOOTH_V_PRED, recon.SMOOTH_V_PRED},
		{"SMOOTH_H_PRED", SMOOTH_H_PRED, recon.SMOOTH_H_PRED}, {"PAETH_PRED", PAETH_PRED, recon.PAETH_PRED},
		{"UV_CFL_PRED", UV_CFL_PRED, recon.UV_CFL_PRED},
	}
	for _, p := range pairs {
		if p.a != p.b {
			t.Errorf("%s: block %d, recon %d", p.name, p.a, p.b)
		}
	}
	for tx := 0; tx < TX_SIZES_ALL; tx++ {
		if TxWidthLog2[tx] != recon.TxWidthLog2[tx] || TxHeightLog2[tx] != recon.TxHeightLog2[tx] {
			t.Errorf("tx size %d: log2 sizes differ", tx)
		}
	}
}
