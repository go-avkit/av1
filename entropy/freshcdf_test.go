package entropy

import "math/rand"

// freshCDF returns a valid random CDF with n symbols: strictly increasing
// jittered steps of 32768/n, terminal 32768, counter 0.
func freshCDF(r *rand.Rand, n int) []uint16 {
	cdf := make([]uint16, n+1)
	step := 32768 / n
	for i := 0; i < n-1; i++ {
		cdf[i] = uint16((i+1)*step + r.Intn(step/2+1) - step/4)
	}
	cdf[n-1] = 32768
	return cdf
}
