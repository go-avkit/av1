package block

import "testing"

func isPermutation(s []uint16) bool {
	seen := make([]bool, len(s))
	for _, v := range s {
		if int(v) >= len(s) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

func TestScanTablesArePermutations(t *testing.T) {
	scans := map[string][]uint16{
		"4x4": DefaultScan4x4[:], "4x8": DefaultScan4x8[:], "8x4": DefaultScan8x4[:],
		"8x8": DefaultScan8x8[:], "8x16": DefaultScan8x16[:], "16x8": DefaultScan16x8[:],
		"16x16": DefaultScan16x16[:], "16x32": DefaultScan16x32[:], "32x16": DefaultScan32x16[:],
		"32x32": DefaultScan32x32[:], "4x16": DefaultScan4x16[:], "16x4": DefaultScan16x4[:],
		"8x32": DefaultScan8x32[:], "32x8": DefaultScan32x8[:],
		"mcol4x4": McolScan4x4[:], "mrow4x4": MrowScan4x4[:], "mcol16x16": McolScan16x16[:],
		"mrow16x16": MrowScan16x16[:], "mcol4x16": McolScan4x16[:], "mrow16x4": MrowScan16x4[:],
	}
	for name, s := range scans {
		if !isPermutation(s) {
			t.Errorf("scan %s is not a permutation", name)
		}
	}
}

func TestBlockAndTxTablesAreConsistent(t *testing.T) {
	for b := 0; b < BLOCK_SIZES; b++ {
		if Num4x4BlocksWide[b] != 1<<MiWidthLog2[b] || Num4x4BlocksHigh[b] != 1<<MiHeightLog2[b] {
			t.Errorf("block %d: 4x4 counts disagree with log2 tables", b)
		}
	}
	for s := 0; s < TX_SIZES_ALL; s++ {
		if TxWidth[s] != 1<<TxWidthLog2[s] || TxHeight[s] != 1<<TxHeightLog2[s] {
			t.Errorf("tx %d: size disagrees with log2 tables", s)
		}
	}
	// PARTITION_SPLIT of a 128x128 block is 64x64, and NONE is the identity
	// for every square size.
	if PartitionSubsize[PARTITION_SPLIT][BLOCK_128X128] != BLOCK_64X64 {
		t.Error("split of 128x128")
	}
	for _, b := range []int{BLOCK_8X8, BLOCK_16X16, BLOCK_32X32, BLOCK_64X64, BLOCK_128X128} {
		if PartitionSubsize[PARTITION_NONE][b] != b {
			t.Errorf("none of %d", b)
		}
	}
}
