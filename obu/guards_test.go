package obu

import (
	"errors"
	"testing"
)

// TestTruncationNeverPanics asserts, for each bounds guard, the typed refusal
// itself: a guard that is removed would panic on the slice or index, and the
// recover turns that into a plain failure naming the input.
func TestTruncationNeverPanics(t *testing.T) {
	cases := []struct {
		name string
		f    func() error
	}{
		{"leb128 empty", func() error { _, _, err := ReadLEB128(nil); return err }},
		{"leb128 unterminated", func() error { _, _, err := ReadLEB128([]byte{0x80}); return err }},
		{"header empty", func() error { _, _, err := ParseHeader(nil); return err }},
		{"header extension byte missing", func() error { _, _, err := ParseHeader([]byte{0x04}); return err }},
		// type 1, has_size, obu_size 5 but two payload bytes
		{"obu_size over payload", func() error { _, err := ParseSection5([]byte{0x0A, 5, 1, 2}, Limits{}); return err }},
		{"temporal_unit_size over data", func() error { _, err := ParseAnnexB([]byte{5, 1}, Limits{}); return err }},
		{"frame_unit_size over unit", func() error { _, err := ParseAnnexB([]byte{2, 5, 0}, Limits{}); return err }},
		{"obu_length over frame unit", func() error { _, err := ParseAnnexB([]byte{3, 2, 5, 0}, Limits{}); return err }},
	}
	for _, c := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: the code crashed instead of refusing: %v", c.name, r)
				}
			}()
			if err := c.f(); !errors.Is(err, ErrTruncated) {
				t.Errorf("%s: err = %v, want ErrTruncated", c.name, err)
			}
		}()
	}
}
