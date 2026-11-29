# av1

Clean-room AV1 decoder in pure Go. No cgo, no assembly, no third-party runtime dependency.

**Status: stage S0 of S0-S8 (OBU and headers).** The module parses the OBU stream
and the sequence and frame headers; it does not decode pixels yet.

```go
import (
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/obu"
)

units, err := obu.ParseSection5(data, obu.Limits{}) // zero Limits means DefaultLimits; or obu.ParseAnnexB
var dec header.Decoder // zero value is ready; set Limits to tighten bounds
for _, u := range units {
	res, err := dec.Decode(u)
	// res.Seq, res.Frame and res.Tiles carry what the OBU held
}
```

## Packages

| Package | Role |
| --- | --- |
| `obu` | OBU headers, LEB128, Section 5 low-overhead streams, Annex B length-delimited units |
| `header` | Sequence header, frame header, decoder state (reference slots, order hints, film grain loading) |
| `internal/bits` | Bit reader for the spec descriptors (`f(n)`, `su(n)`, `ns(n)`, `uvlc()`, `le(n)`) |

Every size and count taken from the stream is checked against a `Limits` value
and refused with a `LimitError`; a truncated payload returns `ErrTruncated`.
Nothing in the parsers panics on hostile input (see the fuzz targets).

## How it is checked

Written from the AV1 specification only. The oracle is a set of golden dumps of
242 conformance vectors (header fields and header bit counts) produced by a
reference decoder used as a black box; all 242 match. Beyond the goldens:

- guard tests for truncation, limits and decoder state;
- fuzz targets for the OBU and header parsers, plus a differential fuzz against `mp4ff`;
- `mutsweep` over every refusal in the parsers: each deletion is caught by a test.

Known limits of the oracle:

- Quantizer matrices (`using_qmatrix`) are **not oracle-checked**: no available
  vector sets the flag. They are covered by hand-built bitstreams only.
- SVC streams L2T1 and L2T2 are compared against the 16-frame list.
- Matroska vectors use the remuxed IVF files.
- Annex B is covered by `TestAnnexBEqualsSection5`, which converts a Section 5
  stream to Annex B and back.
- Header bit counts exclude trailing and alignment bits; tile-group bits and
  redundant headers are not logged by the oracle.

## Stages

S0 OBU and headers is released as v0.1.0. Stages S1-S8 add the pixel pipeline.

S1 (entropy and block syntax) is in progress. Done: `entropy` has the symbol
decoder (checked against a literal port of specification 8.2 and fuzzed), the
default CDF tables and the `CDFs` frame context, all generated from the
specification text by `internal/gen/gentables`. `block` has the constants,
the lookup and scan tables and the tile syntax of **intra frames** (key and
intra-only: partition, intra mode info, palette, loop restoration units,
transform size and type, coefficients). `block.DecodeTile` returns the symbol
count, the bits consumed and the adapted CDFs of a tile.

**Limit: inter frames and intra block copy are not parsed yet** (they need the
motion vector stack, 7.10.2); `DecodeTile` returns `block.ErrUnsupported` for
them, and S1 stays open until they are. `TestTileSyntaxGoldens` checks, for
every intra frame of the 242 vectors, the tile size, symbol count, bits consumed
and the end-of-frame CDF hash against the reference decoder; the vectors that
also hold inter frames are listed in `block/testdata/pending_inter.txt`, and the
test fails if one of them starts decoding without being removed from the list.
`FuzzDecodeTile` (corpus committed) checks that no input makes the tile parser
panic.

## License

See `LICENSE` and `PATENTS`.
