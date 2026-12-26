package block

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
)

// TestReconPixelDigest holds the reconstructed samples of random tiles. The
// recon goldens need the clean-room vectors, so without them this is what sees
// a coefficient left over from an earlier transform block reaching Dequant.
func TestReconPixelDigest(t *testing.T) {
	h := sha256.New()
	for v := range 256 {
		r := lcg(uint32(v) + 1)
		data := make([]byte, 600)
		for i := range data {
			data[i] = r.byte()
		}
		seq, fh := synth(byte(v), 40, 24)
		f, err := NewFrame(seq, fh, [header.NumRefFrames]*FrameState{})
		if err != nil {
			t.Fatal(err)
		}
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		cdf.ResetTile()
		_, _ = DecodeTileFrame(f, 0, data, &cdf) // errors are TestDecodeDigest's
		for _, p := range f.planes {
			if err := binary.Write(h, binary.LittleEndian, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	got := hex.EncodeToString(h.Sum(nil))
	const want = "31a7a565b75c48b6431ebe1c7e53b548d6c906f635a9fcd46892effb23e2fc6c"
	if got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
}
