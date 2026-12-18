//go:build amd64 && !purego

package recon

import "github.com/go-videodsp/kernels/cpu"

// kernelWidthOK reports whether mc.AV1Inter runs a SIMD routine for a block w
// samples wide: the AVX2 widths are 4, 8 and the multiples of 16. For any other
// width the kernels fall back to a scalar loop that allocates, so the caller
// keeps the allocation-free portable loops instead.
func kernelWidthOK(w int) bool {
	return cpu.HasAVX2 && (w == 4 || w == 8 || w%16 == 0)
}
