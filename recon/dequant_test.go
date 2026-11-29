package recon

import (
	"math/big"
	"math/rand"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// bigDequant is 7.12.3 step 1 for one coefficient in math/big.
func bigDequant(tok int64, q, qm int64, useQM bool, denom int64, bd int) int64 {
	q2 := bi(q)
	if useQM {
		q2 = bRound2(new(big.Int).Mul(bi(q), bi(qm)), 5)
	}
	dq := new(big.Int).Mul(bi(tok), q2)
	sign := int64(1)
	if dq.Sign() < 0 {
		sign = -1
	}
	a := new(big.Int).And(new(big.Int).Abs(dq), bi(0xFFFFFF))
	a.Quo(a, bi(denom))
	v := a.Int64() * sign
	lim := int64(1) << (7 + bd)
	return max(-lim, min(lim-1, v))
}

func TestDequantTokenSweep(t *testing.T) {
	// every 20-bit magnitude, both signs, at representative quantisers
	step := 1009 // prime stride over the 20-bit range; AV1_FULL=1 sweeps every token
	if os.Getenv("AV1_FULL") != "" {
		step = 1
	}
	for _, bd := range []int{8, 10, 12} {
		for _, q := range []int32{DcQ(bd, 0), DcQ(bd, 255), AcQ(bd, 255), AcQ(bd, 100), 4} {
			for _, txSz := range []int{TX4X4, TX32X32, TX64X64} {
				n := min(1<<TxWidthLog2[txSz], 32) * min(1<<TxHeightLog2[txSz], 32)
				dq, quant := make([]int32, n), make([]int32, n)
				toks := []int{1<<20 - 1}
				for tok := 0; tok < 1<<20; tok += step {
					toks = append(toks, tok)
				}
				for _, tok := range toks {
					for _, s := range []int{1, -1} {
						quant[0] = int32(tok * s)
						Dequant(dq, quant, txSz, DCT_DCT, q, q, NoQM, false, bd)
						if want := bigDequant(int64(quant[0]), int64(q), 0, false, DequantDenom(txSz), bd); int64(dq[0]) != want {
							t.Fatalf("bd %d q %d tx %d tok %d: %d want %d", bd, q, txSz, quant[0], dq[0], want)
						}
					}
				}
			}
		}
	}
}

func TestDequantQM(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	for txSz := 0; txSz < TxSizesAll; txSz++ {
		w, h := min(1<<TxWidthLog2[txSz], 32), min(1<<TxHeightLog2[txSz], 32)
		quant, dq := make([]int32, w*h), make([]int32, w*h)
		for _, bd := range []int{8, 10, 12} {
			for lvl := 0; lvl <= NoQM; lvl++ {
				for c := 0; c < 2; c++ {
					for _, tt := range []int{DCT_DCT, IDTX, V_DCT} {
						for i := range quant {
							quant[i] = int32(rng.Intn(1<<21) - 1<<20)
						}
						dcq, acq := DcQ(bd, rng.Intn(256)), AcQ(bd, rng.Intn(256))
						Dequant(dq, quant, txSz, tt, dcq, acq, lvl, c == 1, bd)
						for i := 0; i < h; i++ {
							for j := 0; j < w; j++ {
								q := int64(acq)
								if i == 0 && j == 0 {
									q = int64(dcq)
								}
								qm := int64(0)
								use := lvl < 15 && tt < IDTX
								if use {
									qm = int64(QuantizerMatrix[lvl][c][int(QmOffset[txSz])+i*w+j])
								}
								want := bigDequant(int64(quant[i*w+j]), q, qm, use, DequantDenom(txSz), bd)
								if int64(dq[i*w+j]) != want {
									t.Fatalf("tx %d lvl %d type %d (%d,%d): %d want %d", txSz, lvl, tt, i, j, dq[i*w+j], want)
								}
							}
						}
					}
				}
			}
		}
	}
}

func TestQuantLookupEdges(t *testing.T) {
	for _, bd := range []int{8, 10, 12} {
		k := (bd - 8) >> 1
		if DcQ(bd, -50) != DcQlookup[k][0] || DcQ(bd, 999) != DcQlookup[k][255] ||
			AcQ(bd, -50) != AcQlookup[k][0] || AcQ(bd, 999) != AcQlookup[k][255] ||
			DcQ(bd, 77) != DcQlookup[k][77] || AcQ(bd, 77) != AcQlookup[k][77] {
			t.Errorf("bd %d: lookup clamp wrong", bd)
		}
	}
	// the first and last entries are the well-known anchors of the tables
	if DcQlookup[0][0] != 4 || AcQlookup[0][0] != 4 || DcQlookup[0][255] != 1336 || AcQlookup[0][255] != 1828 ||
		DcQlookup[2][255] != 21387 || AcQlookup[2][255] != 29247 {
		t.Error("quantiser table anchors differ")
	}
}

// TestQMTablesAgainstSpecText re-reads Quantizer_Matrix with a second,
// independent scanner (a flat number scan with no brace parsing) and checks
// the layout invariants of Qm_Offset.
func TestQMTablesAgainstSpecText(t *testing.T) {
	p := os.Getenv("AV1_SPEC")
	if p == "" {
		p = "../../go-avkit-av1-design/ref/av1-spec.txt"
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Skipf("specification text not available: %v", err)
	}
	text := string(raw)
	at := strings.Index(text, "Quantizer_Matrix[ 15 ][ 2 ][ QM_TOTAL_SIZE ] = {")
	if at < 0 {
		t.Fatal("Quantizer_Matrix not found")
	}
	furn := regexp.MustCompile(`(?m)^\s*(Section: .*|AV1 Bitstream.*Specification)\s*$`)
	body := furn.ReplaceAllString(text[at+len("Quantizer_Matrix[ 15 ][ 2 ][ QM_TOTAL_SIZE ] = "):], "")
	depth, start, end := 0, -1, -1
	for i, ch := range body {
		if ch == '{' {
			depth++
			if start < 0 {
				start = i
			}
		} else if ch == '}' {
			depth--
			if depth == 0 {
				end = i
				break
			}
		}
	}
	// comments such as "/* Size 4x4 */" and "/* Level 3 */" carry digits
	table := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(body[start:end], "")
	nums := regexp.MustCompile(`\d+`).FindAllString(table, -1)
	if len(nums) != 15*2*3344 {
		t.Fatalf("%d numbers in the text, want %d", len(nums), 15*2*3344)
	}
	k := 0
	for l := 0; l < 15; l++ {
		for c := 0; c < 2; c++ {
			for i := 0; i < 3344; i++ {
				v, _ := strconv.Atoi(nums[k])
				if int(QuantizerMatrix[l][c][i]) != v {
					t.Fatalf("[%d][%d][%d]: table %d, text %d", l, c, i, QuantizerMatrix[l][c][i], v)
				}
				k++
			}
		}
	}
	// Qm_Offset partitions the 3344 entries by min(w,32)*min(h,32): distinct
	// shapes (sizes sharing a clamped shape share an offset) tile exactly.
	seen := map[[2]int]int{}
	total := 0
	for s := 0; s < TxSizesAll; s++ {
		shape := [2]int{min(1<<TxWidthLog2[s], 32), min(1<<TxHeightLog2[s], 32)}
		if off, ok := seen[shape]; ok {
			if off != int(QmOffset[s]) {
				t.Errorf("size %d: shared shape %v has offset %d, want %d", s, shape, QmOffset[s], off)
			}
			continue
		}
		seen[shape] = int(QmOffset[s])
		total += shape[0] * shape[1]
	}
	// 64-wide shapes alias the 32-wide ones and add no storage
	if total != 3344 {
		t.Errorf("distinct shapes cover %d entries, want 3344", total)
	}
}
