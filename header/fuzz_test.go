package header

import (
	"errors"
	"sort"
	"testing"

	"github.com/go-avkit/av1/obu"
)

func typedErr(err error) bool {
	for _, t := range []error{ErrTruncated, ErrSyntax, ErrLimit, ErrUnsupported, ErrNoSequenceHeader, ErrMissingReference} {
		if errors.Is(err, t) {
			return true
		}
	}
	return false
}

// sortedVariants returns the sequence header variants in a stable order so a
// fuzz input byte selects the same one on every run.
func sortedVariants() []*SequenceHeader {
	m := seqVariants()
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]*SequenceHeader, len(names))
	for i, k := range names {
		out[i] = m[k]
	}
	return out
}

// FuzzSequenceHeader feeds arbitrary bytes to ParseSequenceHeader: no panic,
// a typed error or a header whose derived values respect the limits.
func FuzzSequenceHeader(f *testing.F) {
	for _, s := range sortedVariants() {
		f.Add(encodeSeq(s))
	}
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := ParseSequenceHeader(data, Limits{})
		if err != nil {
			if !typedErr(err) {
				t.Fatalf("untyped error: %v", err)
			}
			return
		}
		if n := len(s.OperatingPoints); n < 1 || n > 32 {
			t.Fatalf("%d operating points", n)
		}
		if bd := s.Color.BitDepth; bd != 8 && bd != 10 && bd != 12 {
			t.Fatalf("bit depth %d", bd)
		}
		if s.HeaderBits > uint64(8*len(data)) {
			t.Fatalf("header bits %d exceed the %d bytes given", s.HeaderBits, len(data))
		}
		if s.MaxFrameWidth() == 0 || s.MaxFrameHeight() == 0 {
			t.Fatal("empty maximum frame size")
		}
	})
}

// FuzzFrameHeader decodes a valid key frame under one of the sequence header
// variants (selected by data[0]) and then feeds the rest of the input as a
// FrameHeader, Frame and TileGroup OBU payload.
func FuzzFrameHeader(f *testing.F) {
	vs := sortedVariants()
	for i := range vs {
		f.Add(append([]byte{byte(i)}, intraHeader(vs[i], intraOpts{}).align().bytes()...))
	}
	f.Add([]byte{0, 0x00})
	f.Add([]byte{0, 0x20, 0x00, 0xFF, 0xFF})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		s := vs[int(data[0])%len(vs)]
		payload := data[1:]
		for _, typ := range []obu.Type{obu.TypeFrameHeader, obu.TypeFrame, obu.TypeRedundantFrameHeader, obu.TypeTileGroup} {
			d := &Decoder{}
			if _, err := d.Decode(obu.OBU{Header: obu.Header{Type: obu.TypeSequenceHeader, HasSize: true}, Payload: encodeSeq(s)}); err != nil {
				return
			}
			if _, err := decodeHdr(d, intraHeader(s, intraOpts{})); err != nil {
				return // this variant needs fields the prelude does not write
			}
			res, err := d.Decode(obu.OBU{Header: obu.Header{Type: typ, HasSize: true}, Payload: payload})
			if err != nil {
				if !typedErr(err) {
					t.Fatalf("type %d: untyped error: %v", typ, err)
				}
				continue
			}
			if h := res.Frame; h != nil && !h.ShowExistingFrame {
				if h.Tile.Cols*h.Tile.Rows > DefaultLimits.MaxTiles || h.Tile.Cols < 1 || h.Tile.Rows < 1 {
					t.Fatalf("tiles %dx%d", h.Tile.Cols, h.Tile.Rows)
				}
				if h.FrameWidth < 1 || h.FrameHeight < 1 || h.UpscaledWidth < h.FrameWidth {
					t.Fatalf("frame size %dx%d upscaled %d", h.FrameWidth, h.FrameHeight, h.UpscaledWidth)
				}
				if uint64(h.UpscaledWidth)*uint64(h.FrameHeight) > DefaultLimits.MaxPicSize {
					t.Fatal("picture exceeds MaxPicSize")
				}
				if h.HeaderBits > uint64(8*len(payload)) {
					t.Fatalf("header bits %d exceed %d bytes", h.HeaderBits, len(payload))
				}
				if h.Cdef.Bits > 3 || h.Quant.BaseQIdx > 255 {
					t.Fatal("derived value out of range")
				}
			}
			if res.Tiles != nil {
				for _, td := range res.Tiles.Tiles {
					if td.Offset < 0 || td.Size < 0 || td.Offset+td.Size > len(payload) {
						t.Fatalf("tile %+v outside the %d byte payload", td, len(payload))
					}
				}
			}
		}
	})
}
