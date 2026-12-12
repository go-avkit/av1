package postfilter

import (
	"math/rand"
	"testing"
)

// boxFilterRef is the box filter process (7.17.3) as the specification states
// it: every sum is taken with one source fetch per tap.
func boxFilterRef(b *lrBlock, x, y, w, h, set, pass int, F []int32) {
	rad := int(SgrParams[set][pass*2])
	eps := int64(SgrParams[set][pass*2+1])
	aw := w + 2
	A := make([]int32, (h+2)*aw)
	B := make([]int32, (h+2)*aw)
	n := int64((2*rad + 1) * (2*rad + 1))
	n2e := n * n * eps
	s := ((1 << sgrprojMtableBits) + n2e/2) / n2e
	oneOverN := ((1 << sgrprojRecipBits) + n/2) / n
	bd := uint(b.bitDepth - 8)
	for i := -1; i < h+1; i++ {
		for j := -1; j < w+1; j++ {
			var a, bb int64
			for dy := -rad; dy <= rad; dy++ {
				for dx := -rad; dx <= rad; dx++ {
					c := int64(b.source(x+j+dx, y+i+dy))
					a += c * c
					bb += c
				}
			}
			a = (a + 1<<(2*bd)>>1) >> (2 * bd)
			d := (bb + 1<<bd>>1) >> bd
			p := max(0, a*n-d*d)
			z := (p*s + 1<<(sgrprojMtableBits-1)) >> sgrprojMtableBits
			var a2 int64
			switch {
			case z >= 255:
				a2 = 256
			case z == 0:
				a2 = 1
			default:
				a2 = ((z << sgrprojSgrBits) + z/2) / (z + 1)
			}
			b2 := ((1 << sgrprojSgrBits) - a2) * bb * oneOverN
			A[(i+1)*aw+j+1] = int32(a2)
			B[(i+1)*aw+j+1] = int32((b2 + 1<<(sgrprojRecipBits-1)) >> sgrprojRecipBits)
		}
	}
	for i := 0; i < h; i++ {
		shift := uint(5)
		if pass == 0 && i&1 == 1 {
			shift = 4
		}
		for j := 0; j < w; j++ {
			var a, bb int64
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					var weight int64
					if pass == 0 {
						if (i+dy)&1 != 0 {
							weight = 5
							if dx == 0 {
								weight = 6
							}
						}
					} else {
						weight = 3
						if dx == 0 || dy == 0 {
							weight = 4
						}
					}
					a += weight * int64(A[(i+dy+1)*aw+j+dx+1])
					bb += weight * int64(B[(i+dy+1)*aw+j+dx+1])
				}
			}
			v := a*int64(b.cdef.Pix[(y+i)*b.cdef.Stride+x+j]) + bb
			sh := sgrprojSgrBits + shift - sgrprojRstBits
			F[i*w+j] = int32((v + 1<<(sh-1)) >> sh)
		}
	}
}

func TestBoxFilterMatchesSpec(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for _, bd := range []int{8, 10, 12} {
		maxV := 1<<uint(bd) - 1
		for _, dims := range [][2]int{{1, 1}, {3, 5}, {16, 9}, {37, 22}, {64, 64}} {
			pw, ph := dims[0]+7, dims[1]+9
			mk := func() *Plane {
				p := &Plane{Pix: make([]uint16, (pw+4)*(ph+4)), Stride: pw + 4, W: pw, H: ph}
				for i := range p.Pix {
					switch rng.Intn(3) {
					case 0:
						p.Pix[i] = uint16(rng.Intn(maxV + 1))
					case 1:
						p.Pix[i] = uint16(maxV)
					default:
						p.Pix[i] = uint16(maxV/2 + rng.Intn(9) - 4)
					}
				}
				return p
			}
			cur, cdef := mk(), mk()
			for set := 0; set < 16; set++ {
				for pass := 0; pass < 2; pass++ {
					if SgrParams[set][pass*2] == 0 {
						continue
					}
					x, y := rng.Intn(4), rng.Intn(4)
					w, h := dims[0], dims[1]
					b := &lrBlock{cur: cur, cdef: cdef, planeEndX: pw - 1, planeEndY: ph - 1, bitDepth: bd}
					b.stripeStart = rng.Intn(ph) - 4
					b.stripeEnd = max(b.stripeStart+1+rng.Intn(ph), 2)
					want := make([]int32, w*h)
					boxFilterRef(b, x, y, w, h, set, pass, want)
					var r refRestorer
					got := make([]int32, w*h)
					r.boxFilter(b, x, y, w, h, set, pass, got)
					for i := range got {
						if got[i] != want[i] {
							t.Fatalf("bd %d dims %v set %d pass %d sample %d: %d, spec %d", bd, dims, set, pass, i, got[i], want[i])
						}
					}
				}
			}
		}
	}
}
