//go:build !(amd64 || arm64) || purego

package recon

// kernelWidthOK is false without an assembly kernel: mc.AV1Inter would run its
// allocating scalar loop, so the caller keeps the portable loops.
func kernelWidthOK(w int) bool { return false }
