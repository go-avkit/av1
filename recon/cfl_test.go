package recon

import (
	"math/rand"
	"testing"
)

// literal port of the 7.11.5 pseudo-code, with big-free plain ints
func cflOracle(chroma, luma func(r, c int) int, p CflParams) map[[2]int]int {
	w, h := 1<<TxWidthLog2[p.TxSz], 1<<TxHeightLog2[p.TxSz]
	L := map[[2]int]int{}
	lumaAvg := 0
	for i := 0; i < h; i++ {
		lumaY := (p.StartY + i) << p.SubY
		lumaY = min(lumaY, p.MaxLumaH-(1<<p.SubY))
		for j := 0; j < w; j++ {
			lumaX := (p.StartX + j) << p.SubX
			lumaX = min(lumaX, p.MaxLumaW-(1<<p.SubX))
			t := 0
			for dy := 0; dy <= p.SubY; dy++ {
				for dx := 0; dx <= p.SubX; dx++ {
					t += luma(lumaY+dy, lumaX+dx)
				}
			}
			v := t << (3 - p.SubX - p.SubY)
			L[[2]int{i, j}] = v
			lumaAvg += v
		}
	}
	lumaAvg = oR2(lumaAvg, uint(TxWidthLog2[p.TxSz]+TxHeightLog2[p.TxSz]))
	out := map[[2]int]int{}
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			dc := chroma(p.StartY+i, p.StartX+j)
			x := p.Alpha * (L[[2]int{i, j}] - lumaAvg)
			var sl int
			if x < 0 {
				sl = -oR2(-x, 6)
			} else {
				sl = oR2(x, 6)
			}
			out[[2]int{i, j}] = min(max(dc+sl, 0), 1<<p.BitDepth-1)
		}
	}
	return out
}

func TestPredictCflAgainstOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	const W = 160
	for it := 0; it < 2000; it++ {
		bd := []int{8, 10}[rng.Intn(2)]
		luma, chroma := make([]uint16, W*W), make([]uint16, W*W)
		for i := range luma {
			luma[i], chroma[i] = uint16(rng.Intn(1<<bd)), uint16(rng.Intn(1<<bd))
		}
		sx, sy := rng.Intn(2), rng.Intn(2)
		txSz := []int{TX4X4, TX8X8, TX16X16, TX32X32, TX4X8, TX8X4, TX8X16, TX16X8, TX16X32, TX32X16, TX4X16, TX16X4, TX8X32, TX32X8}[rng.Intn(14)]
		p := CflParams{StartX: rng.Intn(40), StartY: rng.Intn(40), TxSz: txSz, SubX: sx, SubY: sy,
			Alpha: rng.Intn(33) - 16, BitDepth: bd}
		p.MaxLumaW, p.MaxLumaH = 2*(p.StartX+8)<<0+rng.Intn(60), 2*(p.StartY+8)+rng.Intn(60)
		p.MaxLumaW, p.MaxLumaH = min(p.MaxLumaW, W-2), min(p.MaxLumaH, W-2)
		lf := func(r, c int) int { return int(luma[r*W+c]) }
		cf := func(r, c int) int { return int(chroma[r*W+c]) }
		want := cflOracle(cf, lf, p)
		PredictCfl(chroma, W, luma, W, p)
		for k, v := range want {
			if got := int(chroma[(p.StartY+k[0])*W+p.StartX+k[1]]); got != v {
				t.Fatalf("it %d %+v at %v: %d want %d", it, p, k, got, v)
			}
		}
	}
}

func TestPredictPalette(t *testing.T) {
	pal := []uint16{10, 20, 30, 40, 50, 60, 70, 80}
	cmap := make([]uint8, 16*16)
	for i := range cmap {
		cmap[i] = uint8(i * 7 % 8)
	}
	pl := make([]uint8, 32*32)
	PredictPalette(pl, 32, 5, 6, 1, 2, TX8X4, pal, cmap, 16)
	for i := 0; i < 4; i++ {
		for j := 0; j < 8; j++ {
			if want := uint8(pal[cmap[(2*4+i)*16+1*4+j]]); pl[(6+i)*32+5+j] != want {
				t.Fatalf("(%d,%d): %d want %d", i, j, pl[(6+i)*32+5+j], want)
			}
		}
	}
	if pl[6*32+4] != 0 || pl[10*32+5] != 0 || pl[6*32+13] != 0 {
		t.Error("wrote outside the block")
	}
}
