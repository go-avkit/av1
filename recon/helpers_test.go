package recon

import "testing"

func TestRound2AndClip3(t *testing.T) {
	for _, c := range []struct {
		x    int64
		n    uint
		want int64
	}{{5, 0, 5}, {-5, 0, -5}, {5, 1, 3}, {-5, 1, -2}, {2048, 12, 1}, {2047, 12, 0}, {-2048, 12, 0}, {-2049, 12, -1}} {
		if got := round2(c.x, c.n); got != c.want {
			t.Errorf("round2(%d,%d)=%d want %d", c.x, c.n, got, c.want)
		}
	}
	for _, c := range []struct{ x, want int64 }{{-9, -4}, {-4, -4}, {0, 0}, {3, 3}, {4, 3}, {99, 3}} {
		if got := clip3(-4, 3, c.x); got != c.want {
			t.Errorf("clip3(-4,3,%d)=%d want %d", c.x, got, c.want)
		}
	}
}

func TestFlips(t *testing.T) {
	for tt := 0; tt < TxTypes; tt++ {
		ud := tt == FLIPADST_DCT || tt == FLIPADST_ADST || tt == V_FLIPADST || tt == FLIPADST_FLIPADST
		lr := tt == DCT_FLIPADST || tt == ADST_FLIPADST || tt == H_FLIPADST || tt == FLIPADST_FLIPADST
		if FlipUD(tt) != ud || FlipLR(tt) != lr {
			t.Errorf("type %d: flips %v %v want %v %v", tt, FlipUD(tt), FlipLR(tt), ud, lr)
		}
	}
}

func TestAddResidualFlipAndClip(t *testing.T) {
	// 4x4, residual i*4+j-8 added to a mid-grey block; flipUD+flipLR reverses it.
	res := make([]int32, 16)
	for i := range res {
		res[i] = int32(i - 8)
	}
	for _, tt := range []int{DCT_DCT, FLIPADST_DCT, DCT_FLIPADST, FLIPADST_FLIPADST} {
		dst := make([]uint8, 16)
		for i := range dst {
			dst[i] = 100
		}
		AddResidual(dst, 4, res, TX4X4, tt, 8)
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				yy, xx := i, j
				if FlipUD(tt) {
					yy = 3 - i
				}
				if FlipLR(tt) {
					xx = 3 - j
				}
				if want := uint8(100 + int(res[i*4+j])); dst[yy*4+xx] != want {
					t.Fatalf("type %d (%d,%d): %d want %d", tt, i, j, dst[yy*4+xx], want)
				}
			}
		}
	}
	// clipping at both ends, 10-bit
	d := []uint16{1000, 5, 1000, 5, 1000, 5, 1000, 5, 1000, 5, 1000, 5, 1000, 5, 1000, 5}
	r := make([]int32, 16)
	for i := range r {
		r[i] = 100
		if i&1 == 1 {
			r[i] = -100
		}
	}
	AddResidual(d, 4, r, TX4X4, DCT_DCT, 10)
	for i, v := range d {
		if want := map[int]uint16{0: 1023, 1: 0}[i&1]; v != want {
			t.Fatalf("[%d]=%d want %d", i, v, want)
		}
	}
}
