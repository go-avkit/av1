package obu

import (
	"bytes"
	"errors"
	"testing"
)

func TestLEB128(t *testing.T) {
	for _, v := range []uint64{0, 1, 127, 128, 300, 624485, 1<<32 - 1} {
		enc := AppendLEB128(nil, v)
		got, n, err := ReadLEB128(append(enc, 0xAA))
		if err != nil || got != v || n != len(enc) {
			t.Errorf("%d: got %d n=%d err=%v", v, got, n, err)
		}
	}
	// A padded (non-minimal) encoding is legal.
	if v, n, err := ReadLEB128([]byte{0x81, 0x80, 0x00}); err != nil || v != 1 || n != 3 {
		t.Errorf("padded: %d %d %v", v, n, err)
	}
	if _, _, err := ReadLEB128(nil); !errors.Is(err, ErrTruncated) {
		t.Errorf("empty: %v", err)
	}
	if _, _, err := ReadLEB128([]byte{0x80}); !errors.Is(err, ErrTruncated) {
		t.Errorf("unterminated: %v", err)
	}
	if _, _, err := ReadLEB128([]byte{0x80, 0x80, 0x80, 0x80, 0x10}); !errors.Is(err, ErrLEB128) {
		t.Errorf("2^32: %v", err)
	}
	long := []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00}
	if _, _, err := ReadLEB128(long); !errors.Is(err, ErrLEB128) {
		t.Errorf("9 bytes: %v", err)
	}
	// 8 bytes is allowed when the value fits.
	if v, n, err := ReadLEB128([]byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00}); err != nil || v != 0 || n != 8 {
		t.Errorf("8 bytes: %d %d %v", v, n, err)
	}
}

func TestParseHeader(t *testing.T) {
	h, n, err := ParseHeader([]byte{0x0A}) // type 1, has_size
	if err != nil || n != 1 || h.Type != TypeSequenceHeader || !h.HasSize || h.ExtensionFlag {
		t.Fatalf("%+v %d %v", h, n, err)
	}
	h, n, err = ParseHeader([]byte{0x35, 0xA8}) // type 6, ext, reserved bit; tid 5 sid 1
	if err != nil || n != 2 || h.Type != TypeFrame || !h.ExtensionFlag || h.TemporalID != 5 || h.SpatialID != 1 || !h.Reserved1Bit || h.HasSize {
		t.Fatalf("%+v %d %v", h, n, err)
	}
	if _, _, err := ParseHeader(nil); !errors.Is(err, ErrTruncated) {
		t.Errorf("empty: %v", err)
	}
	if _, _, err := ParseHeader([]byte{0x04}); !errors.Is(err, ErrTruncated) {
		t.Errorf("missing extension: %v", err)
	}
	if _, _, err := ParseHeader([]byte{0x80}); !errors.Is(err, ErrForbiddenBit) {
		t.Errorf("forbidden bit: %v", err)
	}
}

func TestTypeString(t *testing.T) {
	for ty, want := range map[Type]string{
		TypeSequenceHeader: "SEQUENCE_HEADER", TypeTemporalDelimiter: "TEMPORAL_DELIMITER",
		TypeFrameHeader: "FRAME_HEADER", TypeTileGroup: "TILE_GROUP", TypeMetadata: "METADATA",
		TypeFrame: "FRAME", TypeRedundantFrameHeader: "REDUNDANT_FRAME_HEADER",
		TypeTileList: "TILE_LIST", TypePadding: "PADDING", 9: "RESERVED(9)",
	} {
		if ty.String() != want {
			t.Errorf("%d: %q", ty, ty.String())
		}
	}
}

func sample() []OBU {
	return []OBU{
		{Header{Type: TypeTemporalDelimiter}, nil},
		{Header{Type: TypeSequenceHeader}, []byte{1, 2, 3}},
		{Header{Type: TypeFrame, ExtensionFlag: true, TemporalID: 2, SpatialID: 1}, bytes.Repeat([]byte{7}, 200)},
		{Header{Type: TypePadding}, nil},
	}
}

func TestSection5RoundTrip(t *testing.T) {
	var stream []byte
	for _, o := range sample() {
		stream = append(stream, Encode(o, true)...)
	}
	got, err := ParseSection5(stream, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	want := sample()
	if len(got) != len(want) {
		t.Fatalf("%d OBUs", len(got))
	}
	for i := range want {
		if got[i].Type != want[i].Type || got[i].TemporalID != want[i].TemporalID ||
			got[i].SpatialID != want[i].SpatialID || !bytes.Equal(got[i].Payload, want[i].Payload) {
			t.Errorf("OBU %d: %+v", i, got[i])
		}
		if !got[i].HasSize {
			t.Errorf("OBU %d lost has_size", i)
		}
	}
}

func TestSection5SizelessLast(t *testing.T) {
	stream := Encode(OBU{Header{Type: TypeTemporalDelimiter}, nil}, true)
	stream = append(stream, Encode(OBU{Header{Type: TypePadding}, []byte{9, 9, 9}}, false)...)
	got, err := ParseSection5(stream, Limits{})
	if err != nil || len(got) != 2 || !bytes.Equal(got[1].Payload, []byte{9, 9, 9}) || got[1].HasSize {
		t.Fatalf("%+v %v", got, err)
	}
	// An OBU without size field that is not the last cannot be told apart:
	// it swallows the rest, which is the spec's behaviour.
	stream = Encode(OBU{Header{Type: TypePadding}, []byte{1}}, false)
	stream = append(stream, Encode(OBU{Header{Type: TypePadding}, []byte{2}}, true)...)
	got, err = ParseSection5(stream, Limits{})
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSection5Errors(t *testing.T) {
	ok := Encode(OBU{Header{Type: TypePadding}, []byte{1, 2, 3}}, true)
	if _, err := ParseSection5(ok[:len(ok)-1], Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("short payload: %v", err)
	}
	if _, err := ParseSection5([]byte{0x80}, Limits{}); !errors.Is(err, ErrForbiddenBit) {
		t.Errorf("forbidden: %v", err)
	}
	if _, err := ParseSection5([]byte{0x0A}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("missing size: %v", err)
	}
	// obu_size = 2^32-1 with nothing behind it: refused by the limit before
	// anything is allocated.
	huge := []byte{0x7A, 0xFF, 0xFF, 0xFF, 0xFF, 0x0F}
	_, err := ParseSection5(huge, Limits{MaxOBUSize: 1 << 20})
	var le *LimitError
	if !errors.As(err, &le) || !errors.Is(err, ErrLimit) || le.What != "obu_size" {
		t.Errorf("huge size: %v", err)
	}
	// Within the limit but past the data: truncated.
	if _, err := ParseSection5(huge, Limits{}); !errors.Is(err, ErrLimit) {
		t.Errorf("huge size default limits: %v", err)
	}
	if _, err := ParseSection5([]byte{0x7A, 0x64, 1, 2}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("size past data: %v", err)
	}
	// A sizeless OBU above MaxOBUSize.
	big := append([]byte{0x78}, make([]byte, 100)...)
	if _, err := ParseSection5(big, Limits{MaxOBUSize: 50}); !errors.Is(err, ErrLimit) {
		t.Errorf("sizeless big: %v", err)
	}
	if _, err := ParseSection5(big, Limits{MaxOBUSize: 100}); err != nil {
		t.Errorf("sizeless at limit: %v", err)
	}
	// Bad LEB128 in the size field.
	if _, err := ParseSection5([]byte{0x7A, 0x80}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("bad leb: %v", err)
	}
}

// TestOBUSizeBomb: an obu_size of 2^32 and of 2^56 bytes in a 7-byte stream
// is refused with a typed error, without allocating.
func TestOBUSizeBomb(t *testing.T) {
	for _, size := range []uint64{1 << 32, 1 << 56, 1<<63 - 1} {
		stream := AppendLEB128([]byte{0x0A}, size) // sequence header, has_size_field
		_, err := ParseSection5(stream, Limits{})
		if !errors.Is(err, ErrLimit) && !errors.Is(err, ErrTruncated) && !errors.Is(err, ErrLEB128) {
			t.Errorf("size %d: err = %v", size, err)
		}
	}
}

func TestSection5CountBomb(t *testing.T) {
	// 10^6 empty OBUs (2 bytes each) must be refused by count, not parsed.
	stream := bytes.Repeat([]byte{0x7A, 0x00}, 1_000_000)
	out, err := ParseSection5(stream, Limits{})
	var le *LimitError
	if !errors.As(err, &le) || le.What != "OBU count" || !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v", err)
	}
	if len(out) != DefaultLimits.MaxOBUs {
		t.Errorf("%d OBUs kept", len(out))
	}
	out, err = ParseSection5(bytes.Repeat([]byte{0x7A, 0x00}, 10), Limits{MaxOBUs: 10})
	if err != nil || len(out) != 10 {
		t.Errorf("exactly at the limit: %d %v", len(out), err)
	}
}

// annexB serialises the sample as one temporal unit with two frame units.
func annexB(obus [][]OBU) []byte {
	var tu []byte
	for _, fu := range obus {
		var f []byte
		for _, o := range fu {
			b := Encode(o, false)
			f = AppendLEB128(f, uint64(len(b)))
			f = append(f, b...)
		}
		tu = AppendLEB128(tu, uint64(len(f)))
		tu = append(tu, f...)
	}
	out := AppendLEB128(nil, uint64(len(tu)))
	return append(out, tu...)
}

func TestAnnexBEqualsSection5(t *testing.T) {
	s := sample()
	units := [][]OBU{s[:2], s[2:]}
	annex, err := ParseAnnexB(annexB(units), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(annex) != 1 || len(annex[0].FrameUnits) != 2 {
		t.Fatalf("structure: %+v", annex)
	}
	var stream []byte
	for _, o := range s {
		stream = append(stream, Encode(o, true)...)
	}
	sec5, err := ParseSection5(stream, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	flat := annex[0].OBUs()
	if len(flat) != len(sec5) {
		t.Fatalf("%d vs %d OBUs", len(flat), len(sec5))
	}
	for i := range flat {
		a, b := flat[i], sec5[i]
		if a.Type != b.Type || a.ExtensionFlag != b.ExtensionFlag || a.TemporalID != b.TemporalID ||
			a.SpatialID != b.SpatialID || !bytes.Equal(a.Payload, b.Payload) {
			t.Errorf("OBU %d differs: %+v vs %+v", i, a, b)
		}
	}
}

func TestAnnexBWithSizeField(t *testing.T) {
	// An OBU may carry obu_has_size_field inside Annex B when consistent.
	o := Encode(OBU{Header{Type: TypePadding}, []byte{1, 2}}, true)
	fu := append(AppendLEB128(nil, uint64(len(o))), o...)
	tu := append(AppendLEB128(nil, uint64(len(fu))), fu...)
	data := append(AppendLEB128(nil, uint64(len(tu))), tu...)
	got, err := ParseAnnexB(data, Limits{})
	if err != nil || len(got[0].OBUs()) != 1 || !bytes.Equal(got[0].OBUs()[0].Payload, []byte{1, 2}) {
		t.Fatalf("%+v %v", got, err)
	}
	// Inconsistent: obu_size smaller than what obu_length leaves.
	bad := Encode(OBU{Header{Type: TypePadding}, []byte{1, 2}}, true)
	bad = append(bad, 0xEE)
	fu = append(AppendLEB128(nil, uint64(len(bad))), bad...)
	tu = append(AppendLEB128(nil, uint64(len(fu))), fu...)
	data = append(AppendLEB128(nil, uint64(len(tu))), tu...)
	if _, err := ParseAnnexB(data, Limits{}); !errors.Is(err, ErrSyntax) {
		t.Errorf("inconsistent size: %v", err)
	}
	// obu_size larger than obu_length.
	bad = []byte{0x7A, 0x05, 1}
	fu = append(AppendLEB128(nil, uint64(len(bad))), bad...)
	tu = append(AppendLEB128(nil, uint64(len(fu))), fu...)
	data = append(AppendLEB128(nil, uint64(len(tu))), tu...)
	if _, err := ParseAnnexB(data, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("oversized obu_size: %v", err)
	}
}

func TestAnnexBErrors(t *testing.T) {
	good := annexB([][]OBU{sample()[:2]})
	for cut := 1; cut < len(good); cut++ {
		if _, err := ParseAnnexB(good[:cut], Limits{}); err == nil {
			t.Errorf("truncation at %d accepted", cut)
		}
	}
	// temporal_unit_size past the data
	if _, err := ParseAnnexB([]byte{10, 1}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("tu size: %v", err)
	}
	// frame_unit_size past the temporal unit
	if _, err := ParseAnnexB([]byte{2, 10, 1}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("fu size: %v", err)
	}
	// obu_length past the frame unit
	if _, err := ParseAnnexB([]byte{3, 2, 10, 1}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("obu length: %v", err)
	}
	// obu_length zero
	if _, err := ParseAnnexB([]byte{3, 2, 1, 0}[:0], Limits{}); err != nil {
		t.Errorf("empty stream: %v", err)
	}
	if _, err := ParseAnnexB([]byte{2, 1, 0}, Limits{}); !errors.Is(err, ErrSyntax) {
		t.Errorf("zero obu_length: %v", err)
	}
	// bad LEB128 at each level
	if _, err := ParseAnnexB([]byte{0x80}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("tu leb: %v", err)
	}
	if _, err := ParseAnnexB([]byte{1, 0x80}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("fu leb: %v", err)
	}
	if _, err := ParseAnnexB([]byte{2, 1, 0x80}, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("obu leb: %v", err)
	}
	// obu_length 2^32-1: the LEB128 is valid, the size exceeds the data.
	huge := []byte{7, 6, 0xFF, 0xFF, 0xFF, 0xFF, 0x0F}
	if _, err := ParseAnnexB(huge, Limits{}); !errors.Is(err, ErrTruncated) {
		t.Errorf("huge obu_length: %v", err)
	}
	// forbidden bit inside
	if _, err := ParseAnnexB([]byte{3, 2, 1, 0x80}, Limits{}); !errors.Is(err, ErrForbiddenBit) {
		t.Errorf("forbidden: %v", err)
	}
}

func TestAnnexBLimits(t *testing.T) {
	// obu_length above MaxOBUSize.
	obuB := append([]byte{0x78}, make([]byte, 100)...)
	fu := append(AppendLEB128(nil, uint64(len(obuB))), obuB...)
	fu = append(AppendLEB128(nil, uint64(len(fu))), fu...)
	data := append(AppendLEB128(nil, uint64(len(fu))), fu...)
	_, err := ParseAnnexB(data, Limits{MaxOBUSize: 50})
	var le *LimitError
	if !errors.As(err, &le) || le.What != "obu_length" {
		t.Errorf("obu_length limit: %v", err)
	}
	// Count bomb: many temporal units of one empty-frame-unit each.
	many := bytes.Repeat([]byte{0}, 100000) // 100000 empty temporal units
	_, err = ParseAnnexB(many, Limits{MaxOBUs: 1000})
	if !errors.As(err, &le) || le.What != "unit count" {
		t.Errorf("unit bomb: %v", err)
	}
	// Many frame units in one temporal unit.
	tu := bytes.Repeat([]byte{0}, 5000)
	data = append(AppendLEB128(nil, uint64(len(tu))), tu...)
	_, err = ParseAnnexB(data, Limits{MaxOBUs: 1000})
	if !errors.As(err, &le) || le.What != "unit count" {
		t.Errorf("frame unit bomb: %v", err)
	}
	// 10^6 OBUs in one frame unit.
	var f []byte
	for i := 0; i < 1_000_000; i++ {
		f = append(f, 1, 0x78)
	}
	tu = append(AppendLEB128(nil, uint64(len(f))), f...)
	data = append(AppendLEB128(nil, uint64(len(tu))), tu...)
	_, err = ParseAnnexB(data, Limits{})
	if !errors.As(err, &le) || le.What != "OBU count" {
		t.Errorf("OBU bomb: %v", err)
	}
	// exactly at the limit still passes (one temporal unit, one frame unit,
	// MaxOBUs-2 OBUs)
	f = f[:0]
	for i := 0; i < 8; i++ {
		f = append(f, 1, 0x78)
	}
	tu = append(AppendLEB128(nil, uint64(len(f))), f...)
	data = append(AppendLEB128(nil, uint64(len(tu))), tu...)
	if _, err = ParseAnnexB(data, Limits{MaxOBUs: 10}); err != nil {
		t.Errorf("at limit: %v", err)
	}
	if _, err = ParseAnnexB(data, Limits{MaxOBUs: 9}); !errors.Is(err, ErrLimit) {
		t.Errorf("one over: %v", err)
	}
}

func TestLimitErrorMessage(t *testing.T) {
	e := &LimitError{"thing", 5, 3}
	if e.Error() != "av1: thing 5 exceeds limit 3" || !errors.Is(e, ErrLimit) || errors.Is(e, ErrSyntax) {
		t.Errorf("%q", e.Error())
	}
}
