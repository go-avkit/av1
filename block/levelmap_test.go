package block

import (
	"math/rand/v2"
	"testing"
)

// The spec-form context functions below read the int32 levels of the block with
// explicit edge tests. They are the oracle of the padded byte map.

func abs32(v int32) int {
	if v < 0 {
		return int(-v)
	}
	return int(v)
}

// specCoeffBaseCtx is get_coeff_base_ctx for a non-last coefficient.
func specCoeffBaseCtx(quant []int32, txSz, class, pos int) int {
	adj := AdjustedTxSize[txSz]
	bwl := TxWidthLog2[adj]
	width, height := 1<<bwl, TxHeight[adj]
	row := pos >> bwl
	col := pos - row<<bwl
	mag := 0
	for _, off := range SigRefDiffOffset[class] {
		rr, cc := row+off[0], col+off[1]
		if rr >= 0 && cc >= 0 && rr < height && cc < width {
			mag += min(abs32(quant[(rr<<bwl)+cc]), 3)
		}
	}
	ctx := min((mag+1)>>1, 4)
	if class == txClass2D {
		if row == 0 && col == 0 {
			return 0
		}
		return ctx + CoeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)]
	}
	idx := col
	if class == txClassVert {
		idx = row
	}
	return ctx + CoeffBasePosCtxOffset[min(idx, 2)]
}

// specCoeffBrCtx is the context of coeff_br (8.3.2).
func specCoeffBrCtx(quant []int32, txSz, class, pos int) int {
	adj := AdjustedTxSize[txSz]
	bwl := TxWidthLog2[adj]
	txw, txh := TxWidth[adj], TxHeight[adj]
	row := pos >> bwl
	col := pos - row<<bwl
	mag := 0
	for _, off := range MagRefOffsetWithTxClass[class] {
		rr, cc := row+off[0], col+off[1]
		if rr >= 0 && cc >= 0 && rr < txh && cc < 1<<bwl {
			mag += min(int(quant[rr*txw+cc]), coeffBaseRange+numBaseLevels+1)
		}
	}
	mag = min((mag+1)>>1, 6)
	switch {
	case pos == 0:
		return mag
	case class == txClass2D:
		if row < 2 && col < 2 {
			return mag + 7
		}
		return mag + 14
	case class == txClassHoriz:
		if col == 0 {
			return mag + 7
		}
		return mag + 14
	}
	if row == 0 {
		return mag + 7
	}
	return mag + 14
}

// checkLevelContexts fills a dirty map and the oracle's array with the same
// levels and compares both context functions at every coded position, for
// every class. The levels of the padding are what clearLevels leaves.
func checkLevelContexts(t *testing.T, txSz int, level func(pos int) uint8) {
	t.Helper()
	adj := AdjustedTxSize[txSz]
	bwl, height := TxWidthLog2[adj], TxHeight[adj]
	n := height << bwl
	var m levelMap
	for i := range m {
		m[i] = 0xaa
	}
	m.clearLevels(bwl, height)
	quant := make([]int32, n)
	for pos := range n {
		v := level(pos)
		quant[pos] = int32(v)
		m[levelIndex(bwl, pos)] = v
	}
	for class := range 3 {
		for pos := range n {
			if got, want := m.coeffBaseCtx(&CoeffBaseCtxOffset[txSz], class, bwl, pos), specCoeffBaseCtx(quant, txSz, class, pos); got != want {
				t.Fatalf("base ctx: tx %d class %d pos %d: %d, want %d", txSz, class, pos, got, want)
			}
			if got, want := m.coeffBrCtx(class, bwl, pos), specCoeffBrCtx(quant, txSz, class, pos); got != want {
				t.Fatalf("br ctx: tx %d class %d pos %d: %d, want %d", txSz, class, pos, got, want)
			}
		}
	}
}

// The contexts of the map equal the spec's for every transform size and class,
// on sparse, dense and saturated planes. Neither depends on the plane type.
func TestLevelMapContextsMatchSpec(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for txSz := range len(TxWidth) {
		for round := range 24 {
			checkLevelContexts(t, txSz, func(int) uint8 {
				switch round % 4 {
				case 0:
					return 15
				case 1:
					return uint8(r.IntN(16))
				case 2:
					return uint8(r.IntN(4))
				}
				if r.IntN(8) != 0 {
					return 0
				}
				return uint8(r.IntN(16))
			})
		}
	}
}

func FuzzLevelMapContexts(f *testing.F) {
	f.Add(byte(0), []byte{})
	f.Add(byte(4), []byte{15, 0, 3, 1})
	f.Add(byte(17), []byte{2, 3, 4, 5, 6, 7, 8})
	f.Add(byte(18), []byte{15})
	f.Fuzz(func(t *testing.T, txSz byte, data []byte) {
		checkLevelContexts(t, int(txSz)%len(TxWidth), func(pos int) uint8 {
			if len(data) == 0 {
				return 0
			}
			return (data[pos%len(data)] + uint8(pos/len(data))) % 16
		})
	})
}

// The guard of the masked indices: for every transform size the padded area
// fits the map, every neighbour of every coded position lies inside that area
// (so the mask never wraps) and every scan position is a coded one.
func TestLevelMapHoldsEveryTransform(t *testing.T) {
	if levelMapLen&(levelMapLen-1) != 0 {
		t.Fatalf("levelMapLen %d is not a power of two", levelMapLen)
	}
	largest := 0
	for txSz := range len(TxWidth) {
		adj := AdjustedTxSize[txSz]
		bwl, height := TxWidthLog2[adj], TxHeight[adj]
		stride := 1<<bwl + levelPad
		area := stride * (height + levelPad)
		largest = max(largest, area)
		if area > levelMapLen {
			t.Errorf("tx %d: area %d > %d", txSz, area, levelMapLen)
		}
		last := height<<bwl - 1
		for class := range 3 {
			for _, off := range SigRefDiffOffset[class] {
				if off[0] < 0 || off[1] < 0 || off[0] > levelPad || off[1] > levelPad {
					t.Errorf("class %d: offset %v outside the padding", class, off)
				}
				if i := levelIndex(bwl, last) + off[0]*stride + off[1]; i >= area {
					t.Errorf("tx %d class %d: neighbour %d outside %d", txSz, class, i, area)
				}
			}
		}
		for txType := range H_FLIPADST + 1 {
			for _, pos := range getScan(txSz, txType) {
				if int(pos) > last {
					t.Errorf("tx %d type %d: scan position %d > %d", txSz, txType, pos, last)
				}
			}
		}
	}
	if largest != 36*36 {
		t.Errorf("largest area %d, want %d", largest, 36*36)
	}
}
