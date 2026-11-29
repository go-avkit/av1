package entropy

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// CoeffQIdx returns the index of the default coefficient CDF set for a
// base_q_idx (init_coeff_cdfs, L8977).
func CoeffQIdx(baseQIdx int) int {
	switch {
	case baseQIdx <= 20:
		return 0
	case baseQIdx <= 60:
		return 1
	case baseQIdx <= 120:
		return 2
	}
	return 3
}

// InitDefaults sets every CDF to its default for a frame with
// primary_ref_frame = PRIMARY_REF_NONE: init_non_coeff_cdfs followed by
// init_coeff_cdfs(base_q_idx).
func (c *CDFs) InitDefaults(baseQIdx int) {
	c.InitNonCoeff()
	c.initCoeff(CoeffQIdx(baseQIdx))
}

// ClearCounters zeroes the adaptation counter of every CDF (the last step of
// load_cdfs, L9024).
func (c *CDFs) ClearCounters() {
	c.Each(func(_ string, cdf []uint16) { cdf[len(cdf)-1] = 0 })
}

// ResetTile is the per-tile part of init_symbol that is not a copy of the
// frame CDFs: TileIntraFrameYModeCdf is reset from its default (L19448).
func (c *CDFs) ResetTile() {
	c.IntraFrameYMode = DefaultIntraFrameYModeCdf
}

// Hash returns a SHA-256 digest of every CDF value, in declaration order,
// with the adaptation counters included when withCounters is true. The
// intra-frame y-mode table, which the specification never saves, is excluded.
func (c *CDFs) Hash(withCounters bool) string {
	h := sha256.New()
	var b [2]byte
	c.Each(func(name string, cdf []uint16) {
		if name == "IntraFrameYMode" {
			return
		}
		n := len(cdf)
		if !withCounters {
			n--
		}
		for _, v := range cdf[:n] {
			binary.LittleEndian.PutUint16(b[:], v)
			h.Write(b[:])
		}
	})
	return hex.EncodeToString(h.Sum(nil))
}
