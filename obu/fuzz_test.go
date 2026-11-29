package obu

import (
	"bytes"
	"errors"
	"testing"
)

func typed(err error) bool {
	return errors.Is(err, ErrTruncated) || errors.Is(err, ErrSyntax) || errors.Is(err, ErrLimit) ||
		errors.Is(err, ErrLEB128) || errors.Is(err, ErrForbiddenBit)
}

// FuzzOBU feeds arbitrary bytes to both container parsers. They must never
// panic, must refuse with a typed error, and what Section 5 accepts must
// survive a re-encode.
func FuzzOBU(f *testing.F) {
	f.Add([]byte{0x12, 0x00})                         // temporal delimiter
	f.Add([]byte{0x0A, 0x01, 0x00})                   // sequence header OBU, one byte
	f.Add([]byte{0x32, 0x03, 0xAA, 0xBB, 0xCC})       // frame OBU
	f.Add([]byte{0x16, 0x01, 0x05, 0x12, 0x00})       // extension header then delimiter
	f.Add([]byte{0x0E, 0x80, 0x80, 0x80, 0x80, 0x10}) // oversized leb128 size
	f.Add([]byte{0x01, 0x01, 0x10, 0x00})             // Annex B shape
	f.Add([]byte{0x00})
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := DefaultLimits
		objs, err := ParseSection5(data, lim)
		if err != nil {
			if !typed(err) {
				t.Fatalf("untyped Section 5 error: %v", err)
			}
		} else {
			var buf []byte
			for _, o := range objs {
				buf = append(buf, Encode(o, true)...)
			}
			again, err := ParseSection5(buf, lim)
			if err != nil || len(again) != len(objs) {
				t.Fatalf("re-encode: %v (%d vs %d)", err, len(again), len(objs))
			}
			for i := range objs {
				if again[i].Type != objs[i].Type || !bytes.Equal(again[i].Payload, objs[i].Payload) {
					t.Fatalf("OBU %d changed by the round trip", i)
				}
			}
		}
		if _, err := ParseAnnexB(data, lim); err != nil && !typed(err) {
			t.Fatalf("untyped Annex B error: %v", err)
		}
		if _, n, err := ReadLEB128(data); err == nil && (n < 1 || n > 8) {
			t.Fatalf("leb128 length %d", n)
		}
		if _, _, err := ParseHeader(data); err != nil && !typed(err) {
			t.Fatalf("untyped header error: %v", err)
		}
	})
}
