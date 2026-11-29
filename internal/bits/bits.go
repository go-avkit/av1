// Package bits implements the AV1 bit-level descriptors of spec section 4.10
// over a byte slice. Reads past the end set a sticky error and return zero, so
// callers can parse a whole structure and check Err once.
package bits

import (
	"errors"
	"fmt"
)

// ErrTruncated is returned (via Err) when a read goes past the end of the data.
var ErrTruncated = errors.New("av1: truncated bitstream")

// ErrSyntax is returned (via Err) for a value the syntax forbids.
var ErrSyntax = errors.New("av1: invalid syntax")

// Reader reads bits MSB first.
type Reader struct {
	data []byte
	pos  uint64 // bit position
	err  error
}

// New returns a Reader over data.
func New(data []byte) *Reader { return &Reader{data: data} }

// Err returns the sticky error, nil if every read so far succeeded.
func (r *Reader) Err() error { return r.err }

// Pos returns the current position in bits.
func (r *Reader) Pos() uint64 { return r.pos }

// Len returns the total length of the data in bits.
func (r *Reader) Len() uint64 { return uint64(len(r.data)) * 8 }

// Fail sets the sticky error if none is set yet.
func (r *Reader) Fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// F reads an n-bit unsigned value, n <= 32 (descriptor f(n)).
func (r *Reader) F(n int) uint32 {
	if r.err != nil {
		return 0
	}
	if n < 0 || n > 32 || r.pos+uint64(n) > r.Len() {
		r.err = ErrTruncated
		return 0
	}
	var v uint64
	for i := 0; i < n; i++ {
		p := r.pos + uint64(i)
		v = v<<1 | uint64(r.data[p>>3]>>(7-p&7)&1)
	}
	r.pos += uint64(n)
	return uint32(v)
}

// Bool reads one bit as a flag.
func (r *Reader) Bool() bool { return r.F(1) != 0 }

// Int reads f(n) as an int, n <= 31.
func (r *Reader) Int(n int) int { return int(r.F(n)) }

// Su reads an n-bit two's complement signed value (descriptor su(n)).
func (r *Reader) Su(n int) int {
	if n < 1 || n > 32 {
		r.Fail(fmt.Errorf("%w: su(%d)", ErrSyntax, n))
		return 0
	}
	v := int64(r.F(n))
	signMask := int64(1) << (n - 1)
	if v&signMask != 0 {
		v -= 2 * signMask
	}
	return int(v)
}

// Ns reads a non-symmetric unsigned value in [0, n) (descriptor ns(n)).
func (r *Reader) Ns(n uint32) uint32 {
	if n == 0 {
		r.Fail(fmt.Errorf("%w: ns(0)", ErrSyntax))
		return 0
	}
	w := 0
	for x := n; x != 0; x >>= 1 {
		w++
	}
	m := (uint64(1) << uint(w)) - uint64(n)
	v := uint64(r.F(w - 1))
	if v < m {
		return uint32(v)
	}
	extra := uint64(r.F(1))
	return uint32((v << 1) - m + extra)
}

// Uvlc reads a variable-length unsigned value (descriptor uvlc()).
func (r *Reader) Uvlc() uint32 {
	lz := 0
	// a dry reader stops the loop; its value is then meaningless anyway
	for r.err == nil && r.F(1) == 0 {
		lz++
	}
	if lz >= 32 {
		return 1<<32 - 1
	}
	return r.F(lz) + (1 << uint(lz)) - 1
}

// Le reads an n-byte little-endian value (descriptor le(n)), n <= 4.
func (r *Reader) Le(n int) uint32 {
	var t uint32
	for i := 0; i < n; i++ {
		t += r.F(8) << (uint(i) * 8)
	}
	return t
}

// Leb128 reads a LEB128 value of at most 8 bytes (descriptor leb128()). The
// bool reports a value that does not fit 32 bits or a malformed encoding.
func (r *Reader) Leb128() (uint64, bool) {
	var v uint64
	for i := 0; i < 8; i++ {
		b := r.F(8)
		if r.err != nil {
			return 0, false
		}
		v |= uint64(b&0x7f) << (uint(i) * 7)
		if b&0x80 == 0 {
			return v, v <= 1<<32-1
		}
	}
	return v, false
}

// ByteAlign skips to the next byte boundary (byte_alignment()). A non-zero
// skipped bit sets the sticky error (ErrSyntax) and ByteAlign returns false.
func (r *Reader) ByteAlign() bool {
	for r.pos&7 != 0 && r.err == nil {
		if r.F(1) != 0 {
			r.err = fmt.Errorf("%w: non-zero byte_alignment bit", ErrSyntax)
		}
	}
	return r.err == nil
}
