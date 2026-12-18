//go:build arm64 && !purego

package recon

// kernelWidthOK reports whether mc.AV1Inter runs a SIMD routine for a block w
// samples wide: the NEON widths are 4 and the multiples of 8. For any other
// width the kernels fall back to a scalar loop that allocates, so the caller
// keeps the allocation-free portable loops instead.
func kernelWidthOK(w int) bool { return w == 4 || w%8 == 0 }
