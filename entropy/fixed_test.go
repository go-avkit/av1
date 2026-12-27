package entropy

import (
	"math/rand"
	"slices"
	"testing"
)

// validCDF returns a CDF as the decoder can hold it: n non-decreasing values
// in 0..32768 ending in 32768, then a count in 0..32. Extremes and ties are
// frequent.
func validCDF(r *rand.Rand, n int) []uint16 {
	c := make([]uint16, n+1)
	for i := 0; i < n-1; i++ {
		switch r.Intn(6) {
		case 0:
			c[i] = 0
		case 1:
			c[i] = 32768
		case 2:
			c[i] = uint16(r.Intn(4) * 64)
		default:
			c[i] = uint16(r.Intn(32769))
		}
	}
	slices.Sort(c[:n-1])
	c[n-1] = 32768
	c[n] = uint16(r.Intn(33))
	return c
}

type fixedCDFs struct {
	two   [3]uint16
	three [4]uint16
	four  [5]uint16
}

// runFixed reads the same stream with the fixed-size readers and with the
// spec-form Symbol, with bools and general reads in between, and compares the
// symbol, the CDF with its count and the whole decoder state after every read.
// The equiprobable bits are read with Bool and with Bit followed by Refill;
// their reference is Symbol on the CDF of 8.2.3, which shares no code with Bit.
// The bit-at-a-time specification port is a third witness.
func runFixed(t *testing.T, buf []byte, noAdapt bool, seed int64, ops int) {
	t.Helper()
	var d, ref Decoder
	if err := d.Init(buf, noAdapt); err != nil {
		return
	}
	ref = d
	s := newSpec(buf, noAdapt)
	r := rand.New(rand.NewSource(seed))
	var fast, slow [4]fixedCDFs
	var port [4][3][]uint16
	for i := range fast {
		c2, c3, c4 := validCDF(r, 2), validCDF(r, 3), validCDF(r, 4)
		fast[i] = fixedCDFs{[3]uint16(c2), [4]uint16(c3), [5]uint16(c4)}
		slow[i] = fast[i]
		port[i] = [3][]uint16{c2, c3, c4}
	}
	for k := 0; k < ops; k++ {
		if s.maxBits < -60 {
			return // the specification's padding model is exhausted
		}
		i, kind := r.Intn(len(fast)), r.Intn(5)
		var a, b, c int
		var got, want []uint16
		switch kind {
		case 0:
			a, b, c = d.Symbol2(&fast[i].two), ref.Symbol(slow[i].two[:]), s.symbol(port[i][0])
			got, want = fast[i].two[:], slow[i].two[:]
		case 1:
			a, b, c = d.Symbol3(&fast[i].three), ref.Symbol(slow[i].three[:]), s.symbol(port[i][1])
			got, want = fast[i].three[:], slow[i].three[:]
		case 2:
			a, b, c = d.Symbol4(&fast[i].four), ref.Symbol(slow[i].four[:]), s.symbol(port[i][2])
			got, want = fast[i].four[:], slow[i].four[:]
		case 3:
			a, b, c = d.Bool(), boolRef(&ref), s.bool()
		default:
			a = d.Bit()
			d.Refill()
			b, c = boolRef(&ref), s.bool()
		}
		if a != b || a != c {
			t.Fatalf("op %d kind %d: symbol %d, Symbol %d, spec %d", k, kind, a, b, c)
		}
		if !slices.Equal(got, want) || (kind < 3 && !slices.Equal(got, port[i][kind])) {
			t.Fatalf("op %d kind %d symbol %d: cdf %v, Symbol %v", k, kind, a, got, want)
		}
		if d.dif != ref.dif || d.cnt != ref.cnt || d.pos != ref.pos || d.rng != ref.rng ||
			d.maxBits != ref.maxBits || d.nsym != ref.nsym {
			t.Fatalf("op %d kind %d: state %d/%x/%d, Symbol %d/%x/%d", k, kind, d.rng, d.dif, d.MaxBits(), ref.rng, ref.dif, ref.MaxBits())
		}
		if d.MaxBits() != s.maxBits || int(d.rng) != s.rng || int(d.dif>>48) != s.value {
			t.Fatalf("op %d kind %d: state %d/%d/%d, spec %d/%d/%d", k, kind, d.rng, d.dif>>48, d.MaxBits(), s.rng, s.value, s.maxBits)
		}
	}
}

func TestFixedReadersMatchSymbol(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for iter := 0; iter < 600; iter++ {
		n := 1 + r.Intn(200)
		if iter%3 == 0 {
			n = 1 + r.Intn(4) // runs into the padding
		}
		buf := make([]byte, n)
		r.Read(buf)
		runFixed(t, buf, iter%5 == 0, int64(iter), 2000)
	}
}

// boolRef is read_bool in its specification form: read_symbol with the CDF
// {16384, 32768}, discarded after the read.
func boolRef(d *Decoder) int {
	cdf := [3]uint16{1 << 14, 1 << 15, 0}
	return d.Symbol(cdf[:])
}

// TestBitRefillEdges reads only bits, far past the end of short and long
// buffers, and requires that every case of Refill was met: nothing to do, with
// an exhausted and with a remaining look-ahead, a load from the buffer and a
// load that ran into the padding. The first buffer reaches an exact tie,
// dif == cur<<48, at its 37th bit.
func TestBitRefillEdges(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	tie := []byte{0x24, 0x3d, 0x42, 0x87, 0x17, 0x6f, 0x7f, 0x6a}
	var idle, empty, loaded, padded int
	for iter := -1; iter < 400; iter++ {
		buf := tie
		if iter >= 0 {
			buf = make([]byte, 1+iter%40)
		}
		switch iter % 4 {
		case -1: // the tie buffer, as is
		case 0: // all zeros
		case 1:
			for i := range buf {
				buf[i] = 0xFF
			}
		default:
			r.Read(buf)
		}
		var d Decoder
		if err := d.Init(buf, false); err != nil {
			t.Fatal(err)
		}
		ref := d
		for k := 0; k < 8*len(buf)+200; k++ {
			a := d.Bit()
			left, cnt, pos, dif := d.MaxBits(), d.cnt, d.pos, d.dif
			d.Refill()
			if d.MaxBits() != left {
				t.Fatalf("len %d op %d: Refill moved MaxBits from %d to %d", len(buf), k, left, d.MaxBits())
			}
			switch {
			case cnt >= 0:
				if d.cnt != cnt || d.pos != pos || d.dif != dif {
					t.Fatalf("len %d op %d: Refill changed a window with %d bits", len(buf), k, cnt)
				}
				idle++
				if cnt == 0 {
					empty++
				}
			case d.cnt-cnt > 8*(d.pos-pos): // more bits than the bytes taken
				padded++
			default:
				loaded++
			}
			if b := boolRef(&ref); a != b {
				t.Fatalf("len %d op %d: Bit %d, Symbol %d", len(buf), k, a, b)
			}
			if d.dif != ref.dif || d.cnt != ref.cnt || d.pos != ref.pos || d.rng != ref.rng ||
				d.maxBits != ref.maxBits || d.nsym != ref.nsym {
				t.Fatalf("len %d op %d: state %d/%x/%d, Symbol %d/%x/%d", len(buf), k, d.rng, d.dif, d.MaxBits(), ref.rng, ref.dif, ref.MaxBits())
			}
		}
	}
	if idle == 0 || empty == 0 || loaded == 0 || padded == 0 {
		t.Fatalf("cases not met: idle %d, empty %d, loaded %d, padded %d", idle, empty, loaded, padded)
	}
}

func FuzzFixedReaders(f *testing.F) {
	f.Add([]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0}, int64(1))
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF}, int64(2))
	f.Add([]byte{0x00, 0x00, 0x00, 0x00}, int64(3))
	f.Add([]byte{0x80}, int64(4))
	f.Fuzz(func(t *testing.T, buf []byte, seed int64) {
		if len(buf) > 512 {
			return
		}
		runFixed(t, buf, seed&1 == 0, seed, 500)
	})
}

// TestAdaptLanesExhaustive checks the lane update of adapt2, adapt3 and adapt4
// against adapt for every value a lane can hold, in every lane position with
// extreme neighbours, every symbol and every count, hence every rate.
func TestAdaptLanesExhaustive(t *testing.T) {
	var buf, want [5]uint16
	for n := 2; n <= 4; n++ {
		for pos := 0; pos < n-1; pos++ {
			for _, around := range [][2]uint16{{0, 0}, {32768, 32768}, {0, 32768}, {32768, 0}} {
				for v := 0; v <= 32768; v++ {
					for cnt := 0; cnt <= 32; cnt++ {
						for sym := 0; sym < n; sym++ {
							for i := 0; i < n-1; i++ {
								switch {
								case i < pos:
									want[i] = around[0]
								case i > pos:
									want[i] = around[1]
								default:
									want[i] = uint16(v)
								}
							}
							want[n-1], want[n] = 32768, uint16(cnt)
							buf = want
							switch n {
							case 2:
								adapt2((*[3]uint16)(buf[:]), sym)
							case 3:
								adapt3((*[4]uint16)(buf[:]), sym)
							default:
								adapt4(&buf, sym)
							}
							adapt(want[:n+1], sym)
							if buf != want {
								t.Fatalf("n=%d pos=%d v=%d around=%v cnt=%d sym=%d: %v, want %v", n, pos, v, around, cnt, sym, buf, want)
							}
						}
					}
				}
			}
		}
	}
}

// TestDefaultCDFsNonDecreasing holds the precondition of the fixed-size
// readers' search on the specification's tables.
func TestDefaultCDFsNonDecreasing(t *testing.T) {
	var c CDFs
	for _, q := range []int{0, 40, 100, 200} {
		c.InitDefaults(q)
		c.Each(func(name string, v []uint16) {
			if !slices.IsSorted(v[:len(v)-1]) || v[len(v)-2] != 32768 {
				t.Fatalf("q %d %s: %v", q, name, v)
			}
		})
	}
}
