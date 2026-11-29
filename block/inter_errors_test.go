package block

import (
	"errors"
	"testing"

	"github.com/go-avkit/av1/entropy"
)

// TestInterErrorsReachTheCaller pins inter frames whose luma transform tree
// ends in a Golomb error: the error must come out of the residual walk.
func TestInterErrorsReachTheCaller(t *testing.T) {
	for _, v := range []byte{65, 208, 216} {
		data := make([]byte, 100)
		for i := range data {
			data[i] = 0xaa
		}
		seq, fh, slots := synthInter(v, 24, 18, data)
		fr, err := NewFrame(seq, fh, slots)
		if err != nil {
			t.Fatal(err)
		}
		var cdf entropy.CDFs
		cdf.InitDefaults(fh.Quant.BaseQIdx)
		cdf.ResetTile()
		if _, err := DecodeTileFrame(fr, 0, data, &cdf); !errors.Is(err, entropy.ErrGolomb) {
			t.Errorf("variant %d: %v, want a Golomb error", v, err)
		}
	}
}
