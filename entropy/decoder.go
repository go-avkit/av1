// Package entropy implements the AV1 symbol decoder (specification 8.2) and
// the default CDF tables (specification 9.4, generated from the spec text).
//
// The decoder keeps the specification's CDF orientation and works on a
// 64-bit window: SymbolValue sits in the top 16 bits of the window, the stream
// bits that follow it (already inverted, as the specification's renormalisation
// does) sit below. Reading past the end of the tile supplies inverted padding
// zeros, i.e. one bits.
package entropy

import (
	"errors"
	"math/bits"
)

// Errors returned by the symbol decoder.
var (
	// ErrTileTooShort: the tile is empty, so SymbolMaxBits starts
	// at -15, below the -14 the specification allows (8.2.4).
	ErrTileTooShort = errors.New("entropy: tile data too short for the symbol decoder")
	// ErrOverread: more than 14 padding bits were consumed (SymbolMaxBits < -14).
	ErrOverread = errors.New("entropy: symbol decoder read past the end of the tile")
	// ErrPadding: the trailing bit is not 1 or a padding bit is not 0 (8.2.4).
	ErrPadding = errors.New("entropy: invalid trailing or padding bits")
	// ErrGolomb: a Golomb code with more than 32 leading zeros.
	ErrGolomb = errors.New("entropy: golomb code too long")
)

const (
	probShift = 6
	minProb   = 4
)

// Decoder is the symbol decoder state of one tile. The zero value is not
// usable: call Init.
type Decoder struct {
	buf     []byte
	pos     int    // next byte of buf to load
	dif     uint64 // SymbolValue in bits 48..63, inverted look-ahead below
	cnt     int    // valid look-ahead bits below bit 48
	rng     uint32 // SymbolRange
	maxBits int    // SymbolMaxBits
	nsym    int    // symbols and bools decoded
	noAdapt bool   // disable_cdf_update
}

// Init starts decoding a tile (init_symbol, 8.2.2). disableCDFUpdate is the
// frame header flag of the same name.
func (d *Decoder) Init(tile []byte, disableCDFUpdate bool) error {
	*d = Decoder{buf: tile, noAdapt: disableCDFUpdate, rng: 1 << 15, cnt: -15}
	d.maxBits = 8*len(tile) - 15
	// 8.2.2 reads Min(sz*8, 15) bits, so one byte is a legal tile (the
	// padding supplies the rest); only an empty one starts below -14.
	if len(tile) < 1 {
		return ErrTileTooShort
	}
	d.refill()
	return nil
}

// refill loads whole bytes while they fit below the look-ahead; past the end
// of the tile it fills with ones (inverted padding zeros). It is the rare path
// and is kept out of line.
//
//go:noinline
func (d *Decoder) refill() {
	for d.cnt <= 40 {
		if d.pos >= len(d.buf) {
			d.dif |= (uint64(1) << uint(48-d.cnt)) - 1
			d.cnt = 48
			return
		}
		d.dif |= uint64(^d.buf[d.pos]) << uint(40-d.cnt)
		d.pos++
		d.cnt += 8
	}
}

// Symbols returns how many symbols and bools have been decoded.
func (d *Decoder) Symbols() int { return d.nsym }

// BitsConsumed returns T, the sum of the renormalisation shifts: the number of
// bits the decoder has consumed beyond its 15 initial bits. It equals the
// trailing bit position relative to the tile start (S1 spec section 6).
func (d *Decoder) BitsConsumed() int { return 8*len(d.buf) - 15 - d.maxBits }

// MaxBits returns SymbolMaxBits.
func (d *Decoder) MaxBits() int { return d.maxBits }

// renorm applies the renormalisation steps for a new range.
func (d *Decoder) renorm(rng uint32) {
	if d.shift(rng) {
		d.refill()
	}
}

// shift applies the renormalisation steps for a new range and reports that the
// look-ahead ran out: the caller then calls refill. The shift comes before the
// refill, so cnt may be negative (down to -15) when refill runs: refill then
// places the missing bytes where the shift would have moved them. The split
// lets shift be inlined into the fixed-size readers.
func (d *Decoder) shift(rng uint32) bool {
	n := bits.LeadingZeros16(uint16(rng))
	d.rng = rng << uint(n&31)
	d.dif <<= uint(n & 63)
	d.cnt -= n
	d.maxBits -= n
	return d.cnt < 0
}

// Symbol decodes one symbol with cdf (read_symbol, 8.2.6). len(cdf) is N+1:
// N cumulative values ending in 32768, then the adaptation counter.
func (d *Decoder) Symbol(cdf []uint16) int {
	n := len(cdf) - 1
	sv := uint32(d.dif >> 48)
	r8 := d.rng >> 8
	cur := d.rng
	var prev uint32
	sym := -1
	for {
		sym++
		prev = cur
		f := uint32(1<<15) - uint32(cdf[sym])
		cur = ((r8 * (f >> probShift)) >> (7 - probShift)) + minProb*uint32(n-sym-1)
		if sv >= cur {
			break
		}
	}
	d.dif -= uint64(cur) << 48
	d.renorm(prev - cur)
	d.nsym++
	if !d.noAdapt {
		adapt(cdf, sym)
	}
	return sym
}

func adapt(cdf []uint16, sym int) {
	n := len(cdf) - 1
	cnt := cdf[n]
	rate := uint(3 + b2i(cnt > 15) + b2i(cnt > 31) + min(bits.Len(uint(n))-1, 2))
	for i := 0; i < n-1; i++ {
		if i < sym {
			cdf[i] -= cdf[i] >> rate
		} else {
			cdf[i] += (32768 - cdf[i]) >> rate
		}
	}
	if cnt < 32 {
		cdf[n]++
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Bool decodes an equiprobable bit (read_bool, 8.2.3).
func (d *Decoder) Bool() int {
	sv := uint32(d.dif >> 48)
	cur := ((d.rng >> 8) << 7) + minProb
	d.nsym++
	if sv < cur {
		d.renorm(cur)
		return 1
	}
	d.dif -= uint64(cur) << 48
	d.renorm(d.rng - cur)
	return 0
}

// Bit is Bool without the refill of the window, which is what lets it be
// inlined into its callers: a call in its body would exceed the compiler's
// inlining budget. The caller must call Refill before the next read of any
// kind. read_bool is read_symbol with the CDF {16384, 32768}, so
// cur = ((R >> 8) << 7) + 4, and nothing is adapted.
func (d *Decoder) Bit() (b int) {
	c := d.rng>>8<<7 + minProb
	dif := d.dif
	if v := uint64(c) << 48; dif >= v {
		dif, c = dif-v, d.rng-c
	} else {
		b = 1
	}
	n := 16 - bits.Len32(c)
	d.rng, d.dif = c<<n, dif<<n
	d.cnt -= n
	d.maxBits -= n
	d.nsym++
	return
}

// Refill reloads the window if the last Bit used up its look-ahead. It is the
// second half of Bit: inlinable too, with the loading itself out of line.
func (d *Decoder) Refill() {
	if d.cnt < 0 {
		d.refill()
	}
}

// Literal decodes an n-bit unsigned value, most significant bit first
// (read_literal, 8.2.5).
func (d *Decoder) Literal(n int) int {
	x := 0
	for i := 0; i < n; i++ {
		x = 2*x + d.Bool()
	}
	return x
}

// Golomb decodes the Golomb-coded x of 5.11.39 (x >= 1; the caller adds
// COEFF_BASE_RANGE + NUM_BASE_LEVELS). More than 32 leading zeros is refused,
// the same robustness bound as the reference. The value is truncated to 32 bits.
func (d *Decoder) Golomb() (int, error) {
	length := 0
	for {
		length++
		if d.Bool() == 1 {
			break
		}
		if length > 32 {
			return 0, ErrGolomb
		}
	}
	x := uint64(1)
	for i := length - 2; i >= 0; i-- {
		x = x<<1 | uint64(d.Bool())
	}
	// Only the low 20 bits of Quant survive (5.11.39), so truncating to 32
	// bits is exact and keeps 32-bit platforms safe.
	return int(uint32(x)), nil
}

// Exit finishes the tile (exit_symbol, 8.2.4). It always enforces
// SymbolMaxBits >= -14; with strict it also checks the trailing bit and the
// zero padding.
func (d *Decoder) Exit(strict bool) error {
	if d.maxBits < -14 {
		return ErrOverread
	}
	if !strict {
		return nil
	}
	t := d.BitsConsumed()
	end := 8 * len(d.buf)
	bit := func(i int) uint { return uint(d.buf[i>>3]>>(7-uint(i&7))) & 1 }
	if t >= end || bit(t) != 1 {
		return ErrPadding
	}
	for i := t + 1; i < end; i++ {
		if bit(i) != 0 {
			return ErrPadding
		}
	}
	return nil
}
