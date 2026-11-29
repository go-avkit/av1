package bits

import (
	"errors"
	"testing"
)

func TestFAndPos(t *testing.T) {
	r := New([]byte{0xA5, 0xFF})
	if v := r.F(4); v != 0xA {
		t.Fatalf("F(4)=%x", v)
	}
	if r.Pos() != 4 || r.Len() != 16 {
		t.Fatalf("pos %d len %d", r.Pos(), r.Len())
	}
	if v := r.F(12); v != 0x5FF {
		t.Fatalf("F(12)=%x", v)
	}
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	if r.F(1) != 0 || !errors.Is(r.Err(), ErrTruncated) {
		t.Fatal("read past end must fail")
	}
	// sticky: a later read returns zero and keeps the error
	if r.F(0) != 0 || !errors.Is(r.Err(), ErrTruncated) {
		t.Fatal("error must be sticky")
	}
}

func TestFBadWidth(t *testing.T) {
	for _, n := range []int{-1, 33} {
		r := New(make([]byte, 16))
		r.F(n)
		if !errors.Is(r.Err(), ErrTruncated) {
			t.Fatalf("F(%d) accepted", n)
		}
	}
	r := New([]byte{0xff, 0xff, 0xff, 0xff})
	if r.F(32) != 0xffffffff || r.Err() != nil {
		t.Fatal("F(32)")
	}
}

func TestFail(t *testing.T) {
	r := New(nil)
	e1, e2 := errors.New("a"), errors.New("b")
	r.Fail(e1)
	r.Fail(e2)
	if r.Err() != e1 {
		t.Fatal("first error must win")
	}
}

func TestSu(t *testing.T) {
	cases := []struct {
		data []byte
		n    int
		want int
	}{
		{[]byte{0b01110000}, 4, 7},
		{[]byte{0b10000000}, 4, -8},
		{[]byte{0b11110000}, 4, -1},
		{[]byte{0b00000000}, 4, 0},
	}
	for _, c := range cases {
		r := New(c.data)
		if got := r.Su(c.n); got != c.want {
			t.Errorf("Su(%d) of %08b = %d, want %d", c.n, c.data[0], got, c.want)
		}
	}
	for _, n := range []int{0, 33} {
		r := New(make([]byte, 8))
		r.Su(n)
		if !errors.Is(r.Err(), ErrSyntax) {
			t.Errorf("Su(%d) accepted", n)
		}
	}
}

func TestNs(t *testing.T) {
	// ns(5): w=3, m=3; values 0..2 use 2 bits, 3..4 use 3 bits.
	cases := []struct {
		bits string
		want uint32
	}{
		{"00", 0}, {"01", 1}, {"10", 2}, {"110", 3}, {"111", 4},
	}
	for _, c := range cases {
		r := New(pack(c.bits))
		if got := r.Ns(5); got != c.want || r.Err() != nil {
			t.Errorf("Ns(5) of %s = %d (%v), want %d", c.bits, got, r.Err(), c.want)
		}
		if int(r.Pos()) != len(c.bits) {
			t.Errorf("Ns(5) of %s consumed %d bits", c.bits, r.Pos())
		}
	}
	r := New([]byte{0})
	if r.Ns(1) != 0 || r.Pos() != 0 || r.Err() != nil {
		t.Error("ns(1) reads no bits")
	}
	r = New([]byte{0})
	r.Ns(0)
	if !errors.Is(r.Err(), ErrSyntax) {
		t.Error("ns(0) accepted")
	}
	// the largest argument must not overflow
	r = New([]byte{0xff, 0xff, 0xff, 0xff, 0xff})
	if got := r.Ns(1<<32 - 1); got != 1<<32-2 || r.Err() != nil {
		t.Errorf("Ns(max)=%d %v", got, r.Err())
	}
}

func pack(s string) []byte {
	out := make([]byte, (len(s)+7)/8)
	for i, c := range s {
		if c == '1' {
			out[i/8] |= 0x80 >> uint(i%8)
		}
	}
	return out
}

func TestUvlc(t *testing.T) {
	cases := []struct {
		bits string
		want uint32
	}{
		{"1", 0}, {"010", 1}, {"011", 2}, {"00100", 3}, {"00111", 6},
	}
	for _, c := range cases {
		r := New(pack(c.bits))
		if got := r.Uvlc(); got != c.want || r.Err() != nil || int(r.Pos()) != len(c.bits) {
			t.Errorf("Uvlc(%s)=%d pos %d err %v", c.bits, got, r.Pos(), r.Err())
		}
	}
	// 32 leading zeros: value 2^32-1 and every zero consumed.
	data := make([]byte, 5)
	data[4] = 0x80
	r := New(data)
	if got := r.Uvlc(); got != 1<<32-1 || r.Pos() != 33 || r.Err() != nil {
		t.Errorf("Uvlc 32 zeros = %d pos %d err %v", got, r.Pos(), r.Err())
	}
	// all zeros: truncated, not an endless loop
	r = New(make([]byte, 100))
	r.Uvlc()
	if !errors.Is(r.Err(), ErrTruncated) {
		t.Error("unterminated uvlc accepted")
	}
	// leading zeros then the data runs out
	r = New([]byte{0x01})
	r.Uvlc()
	if !errors.Is(r.Err(), ErrTruncated) {
		t.Error("short uvlc accepted")
	}
}

func TestLe(t *testing.T) {
	r := New([]byte{1, 2, 3, 4})
	if got := r.Le(3); got != 0x030201 {
		t.Fatalf("Le(3)=%x", got)
	}
	r = New([]byte{1, 2})
	r.Le(3)
	if r.Err() == nil {
		t.Fatal("short Le accepted")
	}
}

func TestLeb128(t *testing.T) {
	r := New([]byte{0xE5, 0x8E, 0x26})
	if v, ok := r.Leb128(); v != 624485 || !ok {
		t.Fatalf("v=%d ok=%v", v, ok)
	}
	r = New([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0x0F})
	if v, ok := r.Leb128(); v != 1<<32-1 || !ok {
		t.Fatalf("2^32-1: v=%d ok=%v", v, ok)
	}
	r = New([]byte{0x80, 0x80, 0x80, 0x80, 0x10})
	if _, ok := r.Leb128(); ok {
		t.Fatal("2^32 accepted")
	}
	r = New([]byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01})
	if _, ok := r.Leb128(); ok {
		t.Fatal("9-byte leb128 accepted")
	}
	r = New([]byte{0x80})
	if _, ok := r.Leb128(); ok || r.Err() == nil {
		t.Fatal("truncated leb128 accepted")
	}
}

func TestByteAlign(t *testing.T) {
	r := New([]byte{0b10100000, 0xAA})
	r.F(3)
	if !r.ByteAlign() || r.Pos() != 8 || r.Err() != nil {
		t.Fatal("zero padding must be accepted")
	}
	r = New([]byte{0b10100001})
	r.F(3)
	if r.ByteAlign() || !errors.Is(r.Err(), ErrSyntax) {
		t.Fatal("non-zero padding accepted")
	}
	r = New([]byte{0xFF})
	r.F(8)
	if !r.ByteAlign() {
		t.Fatal("aligned reader")
	}
	r = New(nil)
	r.F(1)
	if r.ByteAlign() {
		t.Fatal("errored reader must not align")
	}
}
