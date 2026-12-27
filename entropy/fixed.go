package entropy

// Fixed-size symbol readers for the small CDFs of the coefficient syntax:
// read_symbol (8.2.6) with the alphabet size known at compile time.
//
// The search computes every candidate cur of the specification's loop and
// selects with conditional moves. That is the loop's result when cdf[0..N-1]
// is non-decreasing: cur = ((R>>8)*(f>>6)>>1) + 4*(N-symbol-1) then strictly
// decreases with symbol. Every CDF of the specification's tables is, and the
// adaptation keeps it so.
//
// The adaptation updates the N-1 adapted entries as 16-bit lanes of one
// uint64. A lane holds at most 32768, so 32768-lane never borrows from its
// neighbour, and lane+delta and lane-delta stay inside the lane. The counter
// is at most 32, so (count > 15) + (count > 31) is count>>4.

const (
	lane1    = 0x0001000100010001
	lane32k  = 0x8000800080008000
	laneBits = 16
)

// adaptLanes moves the lanes of x below sym towards 0 and the others towards
// 32768, by 1/2^rate of the distance.
func adaptLanes(x uint64, sym int, rate uint) uint64 {
	below := uint64(1)<<(uint(sym)*laneBits&63) - 1
	v := lane32k - x
	v ^= (v ^ x) & below // distance to the target of each lane
	delta := (v >> (rate & 63)) & ((0xFFFF >> (rate & 15)) * lane1)
	return x + delta&^below - delta&below
}

func adapt2(cdf *[3]uint16, sym int) {
	cnt := cdf[2]
	rate := 4 + uint(cnt>>4)
	c := cdf[0]
	neg := -uint16(sym) // all ones for symbol 1
	v := 32768 - c
	v ^= (v ^ c) & neg
	delta := v >> (rate & 15)
	cdf[0] = c + (delta ^ neg) - neg
	cdf[2] = cnt + 1 - cnt>>5 // saturates at 32
}

func adapt3(cdf *[4]uint16, sym int) {
	cnt := cdf[3]
	x := adaptLanes(uint64(cdf[0])|uint64(cdf[1])<<16, sym, 4+uint(cnt>>4))
	cdf[0] = uint16(x)
	cdf[1] = uint16(x >> 16)
	cdf[3] = cnt + 1 - cnt>>5
}

func adapt4(cdf *[5]uint16, sym int) {
	cnt := cdf[4]
	// Lane 3 is the constant 32768: its distance is 0, so it does not move.
	x := uint64(cdf[0]) | uint64(cdf[1])<<16 | uint64(cdf[2])<<32 | uint64(cdf[3])<<48
	x = adaptLanes(x, sym, 5+uint(cnt>>4))
	cdf[0] = uint16(x)
	cdf[1] = uint16(x >> 16)
	cdf[2] = uint16(x >> 32)
	cdf[3] = uint16(x >> 48)
	cdf[4] = cnt + 1 - cnt>>5
}

// candidate is the specification's cur for a cumulative value c, with min
// being EC_MIN_PROB * (N - symbol - 1).
func candidate(r8 uint32, c uint16, min uint32) uint32 {
	return ((r8 * ((32768 - uint32(c)) >> probShift)) >> (7 - probShift)) + min
}

// Symbol2 is Symbol for N = 2.
//
// Unlike Symbol, the fixed-size readers require cdf[0..N-1] to be
// non-decreasing: on any other input their result may differ from Symbol's.
func (d *Decoder) Symbol2(cdf *[3]uint16) int {
	sv := uint32(d.dif >> 48)
	prev := d.rng
	cur := candidate(prev>>8, cdf[0], minProb)
	sym := 0
	if sv < cur {
		prev, cur, sym = cur, 0, 1
	}
	d.dif -= uint64(cur) << 48
	if d.shift(prev - cur) {
		d.refill()
	}
	d.nsym++
	if !d.noAdapt {
		adapt2(cdf, sym)
	}
	return sym
}

// Symbol3 is Symbol for N = 3. cdf[0..2] must be non-decreasing.
func (d *Decoder) Symbol3(cdf *[4]uint16) int {
	sv := uint32(d.dif >> 48)
	prev := d.rng
	r8 := prev >> 8
	c0 := candidate(r8, cdf[0], 2*minProb)
	c1 := candidate(r8, cdf[1], minProb)
	cur := c0
	sym := 0
	if sv < c0 {
		prev, cur, sym = c0, c1, 1
	}
	if sv < c1 {
		prev, cur, sym = c1, 0, 2
	}
	d.dif -= uint64(cur) << 48
	if d.shift(prev - cur) {
		d.refill()
	}
	d.nsym++
	if !d.noAdapt {
		adapt3(cdf, sym)
	}
	return sym
}

// Symbol4 is Symbol for N = 4. cdf[0..3] must be non-decreasing.
func (d *Decoder) Symbol4(cdf *[5]uint16) int {
	sv := uint32(d.dif >> 48)
	prev := d.rng
	r8 := prev >> 8
	c0 := candidate(r8, cdf[0], 3*minProb)
	c1 := candidate(r8, cdf[1], 2*minProb)
	c2 := candidate(r8, cdf[2], minProb)
	cur := c0
	sym := 0
	if sv < c0 {
		prev, cur, sym = c0, c1, 1
	}
	if sv < c1 {
		prev, cur, sym = c1, c2, 2
	}
	if sv < c2 {
		prev, cur, sym = c2, 0, 3
	}
	d.dif -= uint64(cur) << 48
	if d.shift(prev - cur) {
		d.refill()
	}
	d.nsym++
	if !d.noAdapt {
		adapt4(cdf, sym)
	}
	return sym
}
