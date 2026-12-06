package block

// Small lookup tables of section 5.11 that are typed by hand (the large ones
// are generated into tables_gen.go).

// MaxTxDepth is Max_Tx_Depth.
var MaxTxDepth = [BLOCK_SIZES]int{0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4, 4, 4, 4, 4, 2, 2, 3, 3, 4, 4}

// TxTypeInSetIntra is Tx_Type_In_Set_Intra.
var TxTypeInSetIntra = [3][16]uint8{
	{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	{1, 1, 1, 1, 0, 0, 0, 0, 0, 1, 1, 1, 0, 0, 0, 0},
	{1, 1, 1, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0},
}

// TxTypeIntraInvSet1 is Tx_Type_Intra_Inv_Set1.
var TxTypeIntraInvSet1 = [7]uint8{IDTX, DCT_DCT, V_DCT, H_DCT, ADST_ADST, ADST_DCT, DCT_ADST}

// TxTypeIntraInvSet2 is Tx_Type_Intra_Inv_Set2.
var TxTypeIntraInvSet2 = [5]uint8{IDTX, DCT_DCT, ADST_ADST, ADST_DCT, DCT_ADST}

// Loop restoration constants (5.11.58).
var (
	WienerTapsMin = [3]int{-5, -23, -17}
	WienerTapsMax = [3]int{10, 8, 46}
	WienerTapsK   = [3]int{1, 2, 3}
	WienerTapsMid = [3]int{3, -7, 15}

	SgrprojXqdMin = [2]int{-96, -32}
	SgrprojXqdMax = [2]int{31, 95}
	SgrprojXqdMid = [2]int{-32, 31}
)

// sgrRadius reports Sgr_Params[set][2*i] != 0 (7.17.3): the box filter radius
// of pass i. Pass 0 is unused in sets 10 to 13 and pass 1 in sets 14 and 15.
func sgrRadius(set, i int) bool {
	if i == 0 {
		return set < 10 || set > 13
	}
	return set < 14
}

// Block_Width / Block_Height in samples.
func blockWidth(bs int) int  { return 4 * Num4x4BlocksWide[bs] }
func blockHeight(bs int) int { return 4 * Num4x4BlocksHigh[bs] }

// Segmentation feature indices used by the tile syntax.
const (
	segLvlSkip = 6
)

// Constants of the tile syntax.
const (
	deltaQSmall      = 3
	deltaLfSmall     = 3
	frameLfCount     = 4
	numBaseLevels    = 2
	coeffBaseRange   = 12
	brCdfSize        = 4
	paletteNumColors = 8
	sgrprojPrjBits   = 7
	sgrprojPrjSubexp = 4
	sgrprojParamBits = 4
	superresNum      = 8
)

// Caps re-checked by block for headers built by hand: the most av1.RelaxedLimits
// lets a frame be (2^27 samples, so 2^27/16 mi units, and no side above 65536
// samples). header.Limits decides what a decoder accepts; the default is the
// level 6.3 maxima (35651584 samples, sides up to 16384 by 8704), checked by
// header before block sees the frame.
const (
	// MiCols is 2*((w+7)>>3), at most w/4+2, so the mi area is at most
	// 2^27/16 + (w+h)/2 + 4 <= 2^23 + 2^16 + 4 for w*h <= 2^27 and w,h <= 2^16.
	maxMiUnits = 1<<23 + 1<<16 + 4
	maxMiDim   = 65536/4 + 2
)

// miWithinCaps reports whether a frame of rows x cols mi units is allowed.
// int64: 32-bit safe.
func miWithinCaps(rows, cols int) bool {
	return rows > 0 && cols > 0 && int64(rows)*int64(cols) <= maxMiUnits &&
		rows <= maxMiDim && cols <= maxMiDim
}

// Transform classes (get_tx_class).
const (
	txClass2D    = 0
	txClassHoriz = 1
	txClassVert  = 2
)
