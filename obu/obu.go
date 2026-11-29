// Package obu parses AV1 Open Bitstream Units: the OBU header (spec 5.3),
// LEB128 sizes (4.10.5), the low-overhead Section 5 framing (5.2) and the
// length-delimited Annex B framing.
//
// Every size read from the input is bounded by the input length and by Limits;
// no input makes the parser panic or allocate more than a small multiple of
// the input length.
package obu

import (
	"errors"
	"fmt"

	"github.com/go-avkit/av1/internal/bits"
)

// Type is an obu_type value.
type Type uint8

// OBU types (spec 6.2.2).
const (
	TypeSequenceHeader       Type = 1
	TypeTemporalDelimiter    Type = 2
	TypeFrameHeader          Type = 3
	TypeTileGroup            Type = 4
	TypeMetadata             Type = 5
	TypeFrame                Type = 6
	TypeRedundantFrameHeader Type = 7
	TypeTileList             Type = 8
	TypePadding              Type = 15
)

func (t Type) String() string {
	switch t {
	case TypeSequenceHeader:
		return "SEQUENCE_HEADER"
	case TypeTemporalDelimiter:
		return "TEMPORAL_DELIMITER"
	case TypeFrameHeader:
		return "FRAME_HEADER"
	case TypeTileGroup:
		return "TILE_GROUP"
	case TypeMetadata:
		return "METADATA"
	case TypeFrame:
		return "FRAME"
	case TypeRedundantFrameHeader:
		return "REDUNDANT_FRAME_HEADER"
	case TypeTileList:
		return "TILE_LIST"
	case TypePadding:
		return "PADDING"
	}
	return fmt.Sprintf("RESERVED(%d)", uint8(t))
}

// Typed errors. Match with errors.Is.
var (
	ErrTruncated    = bits.ErrTruncated
	ErrLEB128       = errors.New("av1: malformed LEB128")
	ErrForbiddenBit = errors.New("av1: obu_forbidden_bit is set")
	ErrSyntax       = bits.ErrSyntax
	ErrLimit        = errors.New("av1: limit exceeded")
)

// LimitError reports a value above a configured or structural bound. It
// satisfies errors.Is(err, ErrLimit).
type LimitError struct {
	What  string
	Value uint64
	Max   uint64
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("av1: %s %d exceeds limit %d", e.What, e.Value, e.Max)
}

// Is makes errors.Is(err, ErrLimit) true.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// Limits bounds what the parsers accept. The zero value means DefaultLimits.
type Limits struct {
	// MaxOBUSize bounds obu_size, obu_length and the Annex B unit sizes.
	MaxOBUSize uint64
	// MaxOBUs bounds the number of OBUs returned by one call.
	MaxOBUs int
}

// DefaultLimits are the limits used when a Limits is the zero value.
var DefaultLimits = Limits{MaxOBUSize: 1 << 30, MaxOBUs: 1 << 16}

func (l Limits) norm() Limits {
	if l.MaxOBUSize == 0 {
		l.MaxOBUSize = DefaultLimits.MaxOBUSize
	}
	if l.MaxOBUs == 0 {
		l.MaxOBUs = DefaultLimits.MaxOBUs
	}
	return l
}

// Header is a decoded obu_header with its optional extension.
type Header struct {
	Type          Type
	ExtensionFlag bool
	HasSize       bool
	TemporalID    uint8
	SpatialID     uint8
	Reserved1Bit  bool
}

// OBU is one parsed OBU. Payload aliases the input buffer.
type OBU struct {
	Header
	Payload []byte
}

// ReadLEB128 decodes a LEB128 value from the start of data and returns the
// value and the number of bytes used. It refuses encodings longer than 8
// bytes, an unterminated encoding, and values above 2^32-1 (spec 4.10.5).
func ReadLEB128(data []byte) (value uint64, n int, err error) {
	for i := 0; i < 8; i++ {
		if i >= len(data) {
			return 0, 0, ErrTruncated
		}
		b := data[i]
		value |= uint64(b&0x7f) << (uint(i) * 7)
		if b&0x80 == 0 {
			if value > 1<<32-1 {
				return 0, 0, fmt.Errorf("%w: value %d above 2^32-1", ErrLEB128, value)
			}
			return value, i + 1, nil
		}
	}
	return 0, 0, fmt.Errorf("%w: longer than 8 bytes", ErrLEB128)
}

// AppendLEB128 appends the shortest LEB128 encoding of v.
func AppendLEB128(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// ParseHeader decodes the OBU header at the start of data and returns it with
// its length in bytes (1 or 2).
func ParseHeader(data []byte) (Header, int, error) {
	if len(data) < 1 {
		return Header{}, 0, ErrTruncated
	}
	b := data[0]
	if b&0x80 != 0 {
		return Header{}, 0, ErrForbiddenBit
	}
	h := Header{
		Type:          Type(b >> 3 & 0xf),
		ExtensionFlag: b&4 != 0,
		HasSize:       b&2 != 0,
		Reserved1Bit:  b&1 != 0,
	}
	if !h.ExtensionFlag {
		return h, 1, nil
	}
	if len(data) < 2 {
		return Header{}, 0, ErrTruncated
	}
	e := data[1]
	h.TemporalID = e >> 5
	h.SpatialID = e >> 3 & 3
	return h, 2, nil
}

// Encode serialises o. With withSize the OBU carries obu_has_size_field = 1
// and a LEB128 obu_size; otherwise the size field is omitted (Annex B form).
func Encode(o OBU, withSize bool) []byte {
	b := byte(o.Type&0xf) << 3
	if o.ExtensionFlag {
		b |= 4
	}
	if withSize {
		b |= 2
	}
	out := []byte{b}
	if o.ExtensionFlag {
		out = append(out, o.TemporalID<<5|o.SpatialID<<3)
	}
	if withSize {
		out = AppendLEB128(out, uint64(len(o.Payload)))
	}
	return append(out, o.Payload...)
}

// parseOne parses one OBU from data. If sz >= 0 it is the externally known
// total OBU length (Annex B obu_length) and data[:sz] is the OBU; otherwise the
// OBU extends as far as its own size field says, or to the end of data when it
// has none. It returns the OBU and the number of bytes consumed.
func parseOne(data []byte, sz int64, lim Limits) (OBU, int, error) {
	if sz >= 0 {
		if uint64(sz) > uint64(len(data)) {
			return OBU{}, 0, ErrTruncated
		}
		data = data[:sz]
	}
	h, hn, err := ParseHeader(data)
	if err != nil {
		return OBU{}, 0, err
	}
	rest := data[hn:]
	var size uint64
	if h.HasSize {
		v, n, err := ReadLEB128(rest)
		if err != nil {
			return OBU{}, 0, err
		}
		size = v
		rest = rest[n:]
		hn += n
		if size > lim.MaxOBUSize {
			return OBU{}, 0, &LimitError{"obu_size", size, lim.MaxOBUSize}
		}
		if size > uint64(len(rest)) {
			return OBU{}, 0, fmt.Errorf("%w: obu_size %d exceeds the %d bytes left", ErrTruncated, size, len(rest))
		}
		if sz >= 0 && size != uint64(len(rest)) {
			return OBU{}, 0, fmt.Errorf("%w: obu_size %d inconsistent with obu_length (%d payload bytes)", ErrSyntax, size, len(rest))
		}
	} else {
		size = uint64(len(rest))
		if size > lim.MaxOBUSize {
			return OBU{}, 0, &LimitError{"obu payload", size, lim.MaxOBUSize}
		}
	}
	return OBU{Header: h, Payload: rest[:size]}, hn + int(size), nil
}

// ParseSection5 splits a low-overhead (Section 5.2) bitstream into OBUs. An
// OBU without a size field is only accepted as the last one; it extends to the
// end of data.
func ParseSection5(data []byte, lim Limits) ([]OBU, error) {
	lim = lim.norm()
	var out []OBU
	for len(data) > 0 {
		if len(out) >= lim.MaxOBUs {
			return out, &LimitError{"OBU count", uint64(len(out)) + 1, uint64(lim.MaxOBUs)}
		}
		o, n, err := parseOne(data, -1, lim)
		if err != nil {
			return out, err
		}
		out = append(out, o)
		data = data[n:]
	}
	return out, nil
}

// TemporalUnit is one Annex B temporal unit: a list of frame units, each a
// list of OBUs.
type TemporalUnit struct {
	FrameUnits [][]OBU
}

// OBUs returns every OBU of the temporal unit in order.
func (t TemporalUnit) OBUs() []OBU {
	var out []OBU
	for _, f := range t.FrameUnits {
		out = append(out, f...)
	}
	return out
}

// ParseAnnexB parses a length-delimited (Annex B) bitstream: a sequence of
// temporal units. The total number of OBUs is bounded by Limits.MaxOBUs.
func ParseAnnexB(data []byte, lim Limits) ([]TemporalUnit, error) {
	lim = lim.norm()
	var tus []TemporalUnit
	count := 0
	for len(data) > 0 {
		tuSize, n, err := ReadLEB128(data)
		if err != nil {
			return tus, err
		}
		data = data[n:]
		if count++; count > lim.MaxOBUs {
			return tus, &LimitError{"unit count", uint64(count), uint64(lim.MaxOBUs)}
		}
		if tuSize > uint64(len(data)) {
			return tus, fmt.Errorf("%w: temporal_unit_size %d exceeds the %d bytes left", ErrTruncated, tuSize, len(data))
		}
		tu := data[:tuSize]
		data = data[tuSize:]
		var t TemporalUnit
		for len(tu) > 0 {
			fuSize, n, err := ReadLEB128(tu)
			if err != nil {
				return tus, err
			}
			tu = tu[n:]
			if fuSize > uint64(len(tu)) {
				return tus, fmt.Errorf("%w: frame_unit_size %d exceeds the %d bytes left", ErrTruncated, fuSize, len(tu))
			}
			fu := tu[:fuSize]
			tu = tu[fuSize:]
			if count++; count > lim.MaxOBUs {
				return tus, &LimitError{"unit count", uint64(count), uint64(lim.MaxOBUs)}
			}
			var obus []OBU
			for len(fu) > 0 {
				length, n, err := ReadLEB128(fu)
				if err != nil {
					return tus, err
				}
				fu = fu[n:]
				// parseOne refuses an obu_length above len(fu) (ErrTruncated).
				if length > lim.MaxOBUSize {
					return tus, &LimitError{"obu_length", length, lim.MaxOBUSize}
				}
				if length == 0 {
					return tus, fmt.Errorf("%w: obu_length is zero", ErrSyntax)
				}
				if count >= lim.MaxOBUs {
					return tus, &LimitError{"OBU count", uint64(count) + 1, uint64(lim.MaxOBUs)}
				}
				o, _, err := parseOne(fu, int64(length), lim)
				if err != nil {
					return tus, err
				}
				count++
				obus = append(obus, o)
				fu = fu[length:]
			}
			t.FrameUnits = append(t.FrameUnits, obus)
		}
		tus = append(tus, t)
	}
	return tus, nil
}
