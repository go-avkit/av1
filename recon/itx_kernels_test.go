package recon

import (
	"math/rand"
	"testing"

	"github.com/go-videodsp/kernels/itx"
)

// TestInverse2DKernelsEqualPortable: for every covered size and type, at 8 and
// 10 bits, the kernel route equals the spec transcription on random inputs of
// every shape of randDQ, and the sizes the kernels do not cover (32 and 64,
// 12 bits, lossless) still produce the portable result.
func TestInverse2DKernelsEqualPortable(t *testing.T) {
	rng := rand.New(rand.NewSource(31))
	rounds := 40
	if testing.Short() {
		rounds = 8
	}
	covered := 0
	for txSz := 0; txSz < TxSizesAll; txSz++ {
		w, h := 1<<TxWidthLog2[txSz], 1<<TxHeightLog2[txSz]
		n := min(w, 32) * min(h, 32)
		isCovered := TxWidthLog2[txSz] <= 4 && TxHeightLog2[txSz] <= 4
		for _, bd := range []int{8, 10, 12} {
			for _, tt := range allowedTypes(txSz) {
				for r := 0; r < rounds; r++ {
					dq := randDQ(rng, n, bd, r%4)
					got := make([]int32, w*h)
					want := make([]int32, w*h)
					Inverse2D(got, dq, txSz, tt, false, bd)
					inverse2DPortable(want, dq, txSz, tt, false, bd)
					for k := range want {
						if got[k] != want[k] {
							t.Fatalf("txSz %d type %d bd %d mode %d: [%d] kernel route %d, portable %d", txSz, tt, bd, r%4, k, got[k], want[k])
						}
					}
				}
				if isCovered && bd != 12 {
					covered++
				}
			}
		}
	}
	if covered == 0 {
		t.Fatal("no covered size was exercised")
	}
}

// TestInverse2DRouting holds which calls reach the kernels: covered sizes at 8
// and 10 bits yes; 32 and 64, 12 bits, lossless and the toggle off no.
func TestInverse2DRouting(t *testing.T) {
	calls := 0
	orig := kernelInverse2D
	kernelInverse2D = func(res, dq []int32, lw, lh int, rk, ck itx.AV1Kind, rs, bd int) bool {
		calls++
		return orig(res, dq, lw, lh, rk, ck, rs, bd)
	}
	defer func() { kernelInverse2D = orig; useKernels = true }()
	run := func(txSz, bd int, lossless bool) int {
		calls = 0
		w, h := 1<<TxWidthLog2[txSz], 1<<TxHeightLog2[txSz]
		Inverse2D(make([]int32, w*h), make([]int32, min(w, 32)*min(h, 32)), txSz, DCT_DCT, lossless, bd)
		return calls
	}
	for _, c := range []struct {
		name     string
		txSz, bd int
		lossless bool
		off      bool
		want     int
	}{
		{"4x4 8-bit", TX4X4, 8, false, false, 1},
		{"16x16 10-bit", TX16X16, 10, false, false, 1},
		{"8x16 8-bit", TX8X16, 8, false, false, 1},
		{"32x32", TX32X32, 8, false, false, 0},
		{"16x32", TX16X32, 8, false, false, 0},
		{"12-bit", TX8X8, 12, false, false, 1}, // the kernels refuse; portable answers
		{"lossless", TX4X4, 8, true, false, 0},
		{"toggle off", TX8X8, 8, false, true, 0},
	} {
		useKernels = !c.off
		if got := run(c.txSz, c.bd, c.lossless); got != c.want {
			t.Errorf("%s: %d kernel call(s), want %d", c.name, got, c.want)
		}
	}
}

// TestInverse2DToggle: with the toggle off the portable path answers, and the
// two routes agree on one block (the toggle is not a no-op for the test above
// only if both settings are reachable).
func TestInverse2DToggle(t *testing.T) {
	dq := randDQ(rand.New(rand.NewSource(5)), 64, 8, 0)
	on := make([]int32, 64)
	off := make([]int32, 64)
	Inverse2D(on, dq, TX8X8, DCT_DCT, false, 8)
	useKernels = false
	defer func() { useKernels = true }()
	Inverse2D(off, dq, TX8X8, DCT_DCT, false, 8)
	for k := range on {
		if on[k] != off[k] {
			t.Fatalf("[%d] %d vs %d", k, on[k], off[k])
		}
	}
}
