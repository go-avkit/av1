package entropy

import (
	"errors"
	"math/rand"
	"testing"
	"time"
)

// specDecoder is a literal port of specification 8.2 (bit-at-a-time), the
// oracle for the windowed decoder.
type specDecoder struct {
	buf       []byte
	bitpos    int
	value     int
	rng       int
	maxBits   int
	noAdapt   bool
	bitsTotal int
}

func (s *specDecoder) f(n int) int {
	x := 0
	for i := 0; i < n; i++ {
		b := int(s.buf[s.bitpos>>3]>>(7-uint(s.bitpos&7))) & 1
		s.bitpos++
		x = x<<1 | b
	}
	return x
}

func newSpec(buf []byte, noAdapt bool) *specDecoder {
	s := &specDecoder{buf: buf, noAdapt: noAdapt}
	numBits := min(len(buf)*8, 15)
	b := s.f(numBits)
	padded := b << uint(15-numBits)
	s.value = ((1 << 15) - 1) ^ padded
	s.rng = 1 << 15
	s.maxBits = 8*len(buf) - 15
	return s
}

func floorLog2(x int) int {
	n := -1
	for x > 0 {
		x >>= 1
		n++
	}
	return n
}

func (s *specDecoder) symbol(cdf []uint16) int {
	n := len(cdf) - 1
	cur := s.rng
	sym := -1
	var prev int
	for {
		sym++
		prev = cur
		f := (1 << 15) - int(cdf[sym])
		cur = ((s.rng >> 8) * (f >> 6)) >> 1
		cur += 4 * (n - sym - 1)
		if !(s.value < cur) {
			break
		}
	}
	s.rng = prev - cur
	s.value -= cur
	bits := 15 - floorLog2(s.rng)
	s.rng <<= uint(bits)
	numBits := min(bits, max(0, s.maxBits))
	nd := s.f(numBits)
	padded := nd << uint(bits-numBits)
	s.value = padded ^ (((s.value + 1) << uint(bits)) - 1)
	s.maxBits -= bits
	s.bitsTotal += bits
	if !s.noAdapt {
		rate := 3 + b2i(cdf[n] > 15) + b2i(cdf[n] > 31) + min(floorLog2(n), 2)
		tmp := 0
		for i := 0; i < n-1; i++ {
			if i == sym {
				tmp = 1 << 15
			}
			if tmp < int(cdf[i]) {
				cdf[i] -= uint16((int(cdf[i]) - tmp) >> uint(rate))
			} else {
				cdf[i] += uint16((tmp - int(cdf[i])) >> uint(rate))
			}
		}
		if cdf[n] < 32 {
			cdf[n]++
		}
	}
	return sym
}

func (s *specDecoder) bool() int {
	c := []uint16{1 << 14, 1 << 15, 0}
	return s.symbol(c)
}

// runPair decodes the same random operation sequence with both decoders and
// compares symbols, range-derived consumption and CDF state.
func runPair(t *testing.T, buf []byte, noAdapt bool, seed int64, ops int) {
	t.Helper()
	var d Decoder
	if err := d.Init(buf, noAdapt); err != nil {
		if len(buf) >= 2 {
			t.Fatal(err)
		}
		return
	}
	s := newSpec(buf, noAdapt)
	r := rand.New(rand.NewSource(seed))
	cdfs := make([][]uint16, 8)
	ref := make([][]uint16, 8)
	for i := range cdfs {
		cdfs[i] = freshCDF(r, 2+r.Intn(15))
		ref[i] = append([]uint16(nil), cdfs[i]...)
	}
	for k := 0; k < ops; k++ {
		if s.maxBits < -60 {
			return // the specification's padding model is exhausted
		}
		if r.Intn(4) == 0 {
			if a, b := d.Bool(), s.bool(); a != b {
				t.Fatalf("op %d bool: %d vs %d", k, a, b)
			}
		} else {
			i := r.Intn(len(cdfs))
			if a, b := d.Symbol(cdfs[i]), s.symbol(ref[i]); a != b {
				t.Fatalf("op %d symbol: %d vs %d", k, a, b)
			}
			for j := range ref[i] {
				if ref[i][j] != cdfs[i][j] {
					t.Fatalf("op %d cdf %d differs at %d", k, i, j)
				}
			}
		}
		if d.BitsConsumed() != s.bitsTotal || d.MaxBits() != s.maxBits {
			t.Fatalf("op %d: T %d vs %d, maxBits %d vs %d", k, d.BitsConsumed(), s.bitsTotal, d.MaxBits(), s.maxBits)
		}
	}
}

func TestDecoderMatchesSpecPort(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for iter := 0; iter < 400; iter++ {
		buf := make([]byte, 2+r.Intn(200))
		r.Read(buf)
		runPair(t, buf, iter%5 == 0, int64(iter), 3000)
	}
}

func TestDecoderPastEnd(t *testing.T) {
	// Short tiles run into the padding quickly.
	r := rand.New(rand.NewSource(2))
	for iter := 0; iter < 200; iter++ {
		buf := make([]byte, 2+r.Intn(4))
		r.Read(buf)
		runPair(t, buf, false, int64(iter), 200)
	}
}

func TestInitRefusals(t *testing.T) {
	var d Decoder
	for _, n := range []int{0, 1} {
		if err := d.Init(make([]byte, n), false); !errors.Is(err, ErrTileTooShort) {
			t.Fatalf("len %d: %v", n, err)
		}
	}
	if err := d.Init(make([]byte, 2), false); err != nil {
		t.Fatal(err)
	}
}

func TestExitOverreadAndPadding(t *testing.T) {
	var d Decoder
	if err := d.Init([]byte{0xFF, 0xFF}, true); err != nil {
		t.Fatal(err)
	}
	cdf := []uint16{16384, 32768, 0}
	for i := 0; i < 64; i++ {
		d.Symbol(cdf)
	}
	if err := d.Exit(false); !errors.Is(err, ErrOverread) {
		t.Fatalf("overread: %v", err)
	}
	// A tile that ends cleanly: strict padding is checked.
	if err := d.Init([]byte{0x80, 0x00}, true); err != nil {
		t.Fatal(err)
	}
	if err := d.Exit(true); err != nil {
		t.Fatalf("clean exit: %v", err)
	}
	if err := d.Init([]byte{0x00, 0x00}, true); err != nil {
		t.Fatal(err)
	}
	if err := d.Exit(true); !errors.Is(err, ErrPadding) {
		t.Fatalf("missing trailing bit: %v", err)
	}
	if err := d.Exit(false); err != nil {
		t.Fatalf("lenient exit: %v", err)
	}
}

func TestGolombRefusesLongZeroRun(t *testing.T) {
	// An all-zero tile decodes as zero bits forever: Golomb must refuse, and
	// must return rather than loop.
	var d Decoder
	if err := d.Init(make([]byte, 64), true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := d.Golomb(); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrGolomb) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Golomb did not return")
	}
}

func TestGolombBound(t *testing.T) {
	var d Decoder
	if err := d.Init(make([]byte, 64), true); err != nil {
		t.Fatal(err)
	}
	// An all-zero stream decodes as ... whatever the symbols are; a stream of
	// 0xFF bytes makes every Bool 0 or 1 deterministically. Find one that
	// yields a long zero run by brute force over a few fills.
	for _, fill := range []byte{0x00, 0xFF, 0x55, 0xAA} {
		buf := make([]byte, 64)
		for i := range buf {
			buf[i] = fill
		}
		if err := d.Init(buf, true); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Golomb(); err != nil && !errors.Is(err, ErrGolomb) {
			t.Fatal(err)
		}
	}
}

func TestAdaptRateExhaustive(t *testing.T) {
	// The adaptation rate formula of the specification against the
	// reference's closed form (S1 spec section 3.3), for every N and count.
	for n := 2; n <= 16; n++ {
		for c := 0; c <= 32; c++ {
			spec := 3 + b2i(c > 15) + b2i(c > 31) + min(floorLog2(n), 2)
			ref := 4 + (c >> 4) + b2i(n-1 > 2)
			if spec != ref {
				t.Fatalf("n=%d count=%d: %d vs %d", n, c, spec, ref)
			}
		}
	}
}

func FuzzDecoder(f *testing.F) {
	f.Add([]byte{0x12, 0x34, 0x56, 0x78}, int64(1))
	f.Add([]byte{0xFF, 0xFF}, int64(2))
	f.Add([]byte{0x00, 0x00, 0x00}, int64(3))
	f.Fuzz(func(t *testing.T, buf []byte, seed int64) {
		if len(buf) > 512 {
			return
		}
		runPair(t, buf, seed&1 == 0, seed, 500)
	})
}
