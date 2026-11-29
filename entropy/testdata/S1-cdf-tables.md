# S1 — transcribing and checking the default CDF tables

Goal: let an implementer transcribe the default CDF tables of the AV1
specification (§9.4 "Default CDF tables") and prove the transcription
right **without any other decoder**, then serialise the adaptive CDF state
in the one layout the S1 goldens hash.

All numbers below come from the specification text. The per-table values
are in [`S1-cdf-tables.generated.md`](S1-cdf-tables.generated.md), which a
test regenerates from the spec and compares byte for byte.

## 1. What to transcribe

§9.4 contains **96** arrays named `Default_*_Cdf`, listed in document
order in the generated file (column "Declared" is the declaration exactly
as printed). Together they hold **4,011** innermost CDF arrays and
**19,677** numbers.

Each innermost array of a table with `N` symbols has `N + 1` entries:

    f(0), f(1), …, f(N-2), 32768, 0

- `f(i)` are the cumulative values printed in the spec (non-decreasing);
- `32768` closes every CDF;
- the final `0` is the adaptation counter (§8.2.6), which `load_cdfs` and
  `init_symbol` reset.

Transcribe every number, **counter included**, in the order printed
(row-major, last index fastest). A few entries are printed as products
(`128 * 128`); transcribe their value (16384).

## 2. Checks that need nothing but the spec

For every table, in this order:

1. **Shape.** The array's dimensions must equal the "Declared" column
   once the constants of §3 / §9 are substituted. The generated file gives
   the resulting `N` (= innermost length − 1) and the number of innermost
   CDFs; their product with `N + 1` is the "Numbers" column.
2. **Well-formed CDFs.** Every innermost array is non-decreasing up to
   `32768`, ends with `32768, 0`, and has no value above 32768.
3. **Checksum.** SHA-256 over every number of the table, row-major,
   each as an **unsigned 16-bit little-endian** integer (so 32768 is
   `00 80`, the counter `00 00`), must equal the "SHA-256" column.

A checksum mismatch localises to one table; bisect it by hashing halves
of the table's number list. Two pairs of tables are byte-identical in the
spec (`Default_Mv_Hp_Cdf` = `Default_Mv_Sign_Cdf`,
`Default_Delta_Q_Cdf` = `Default_Delta_Lf_Cdf`), so their checksums are
equal by design: a transcription that swaps them still passes.

## 3. The saved state hashed by the S1 goldens

`goldens/s1/*.json` hash, per frame with `disable_frame_end_update_cdf`
equal to 0, the **Saved\*** arrays made in §8.2.4 (exit process for the
symbol decoder, tile `context_update_tile_id`) — the values §7.7
(frame end update CDF process) copies back.

Serialisation `s1-cdf-layout-v1`:

- **Tables** in the order of the generated file's "Saved-state layout":
  the arrays initialised by `init_non_coeff_cdfs` in the order that
  process lists them, then those of `init_coeff_cdfs`. 96 tables.
- **CDFs** of each table in row-major order of its outer indices
  ("Outer dims"), skipping the excluded ones.
- **Values** of each CDF: its `N` values `cdf[0] … cdf[N-1]` (the last is
  always 32768). The counter `cdf[N]` is **not** serialised.
- Each value as uint16 little-endian.
- **Per table**: `saved_cdfs.tables[<name>]` = the first 16 hex digits of
  SHA-256 of that table's bytes.
- **Per frame**: `saved_cdfs.sha256` = SHA-256 of all tables' bytes
  concatenated in layout order.

Naming: the Saved table name is the spec array name without its
`Tile`/`Saved` prefix (`YModeCdf`). The motion-vector arrays carry a
leading `MvCtx` index; only `MvCtx = 0` is hashed, named `MvJointCdf[0]`
etc. `DeltaLFMultiCdf[i]` is initialised from `Default_Delta_Lf_Cdf`.
The coefficient tables take the `idx` slice selected by `init_coeff_cdfs`
from `base_q_idx` (≤ 20, ≤ 60, ≤ 120, else).

### Exclusions

Some CDFs are left out of the hash; each exclusion only makes the check
weaker, never wrong. All are listed in the "Excluded" column:

| Saved array | Not hashed | Reason |
|---|---|---|
| `IntrabcCdf` | all | read only by intra frames with `allow_intrabc`, which start from the defaults |
| `MotionModeCdf`, `UseObmcCdf` | block sizes 4x4, 4x8, 8x4, 4x16, 16x4 | `read_motion_mode` returns before reading when Min(width, height) < 8 |
| `WedgeInterIntraCdf` | all but 8x8 … 32x32 (7 sizes) | inter-intra not allowed for the others |
| `CompoundTypeCdf`, `WedgeIndexCdf` | sizes without wedge masks (13 of 22) | never read for them |
| `CoeffBaseCdf` | context 41 | not kept by the reference decoder |
| `CoeffBrCdf` | `txSzCtx` 4 | §8.3.2 indexes it with Min(txSzCtx, TX_32X32), so never read |
| `MvCtx = 1` arrays, `IntraFrameYModeCdf` | all | `MvCtx 1` is intra block copy only; `IntraFrameYModeCdf` is reset per tile and not in the saved set |

## 4. Self-check of the serialisation

Starting from the defaults alone (`init_non_coeff_cdfs` then
`init_coeff_cdfs`), the state must hash to the values in the generated
file's last table, one per `idx` class:

| idx class | base_q_idx | sha256 |
|---|---|---|
| 0 | 0..20 | `468feaf5a7c45b283be9df1ba75bb41e8df68e5b97fa86adfaf7a6872388d655` |
| 1 | 21..60 | `dfe7d43c3a4b930d2ff7a3278f1257014fa67ef988db49b6178cc3c04604777b` |
| 2 | 61..120 | `7e649023572c724b239efeefb7546c7b40c96884152e515aedb28b3f28473406` |
| 3 | 121..255 | `ff095772c78fd1ae41bdbf7e26893cef6394e02fb0d31d560ffdfa061238d187` |

These four hashes were also obtained independently from the reference
decoder's own built-in defaults, mapped through the same layout: all 4
states equal, CDF by CDF. This is what validates the layout (field order,
block-size order, transposed reference indices) used for the goldens. Where
two default rows are identical, a swap of those rows could not have been
detected by that comparison.

A transcription that passes §2 and reproduces these four hashes is
correct for S1.
