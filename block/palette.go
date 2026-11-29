package block

import (
	"errors"
	"slices"
)

var errPaletteContext = errors.New("block: invalid palette colour context")

func ceilLog2(x int) int {
	if x < 2 {
		return 0
	}
	i, p := 1, 2
	for p < x {
		i++
		p <<= 1
	}
	return i
}

// paletteCache is get_palette_cache (5.11.46): the sorted union of the above
// and left palettes of the plane (0 = Y, 1 = U).
func (t *tile) paletteCache(plane int, cache *[2 * paletteNumColors]uint16) int {
	b := &t.b
	var aboveN, leftN int
	var above, left []uint16
	if (b.r*4)%64 != 0 {
		m := t.cell(b.r-1, b.c)
		pc := t.palCell(b.r-1, b.c)
		aboveN = int(m.palY)
		above = pc.y[:]
		if plane == 1 {
			aboveN = int(m.palUV)
			above = pc.u[:]
		}
	}
	if b.availL {
		m := t.cell(b.r, b.c-1)
		pc := t.palCell(b.r, b.c-1)
		leftN = int(m.palY)
		left = pc.y[:]
		if plane == 1 {
			leftN = int(m.palUV)
			left = pc.u[:]
		}
	}
	ai, li, n := 0, 0, 0
	add := func(v uint16) {
		if n == 0 || v != cache[n-1] {
			cache[n] = v
			n++
		}
	}
	for ai < aboveN && li < leftN {
		aboveC, leftC := above[ai], left[li]
		if leftC < aboveC {
			add(leftC)
			li++
		} else {
			add(aboveC)
			ai++
			if leftC == aboveC {
				li++
			}
		}
	}
	for ; ai < aboveN; ai++ {
		add(above[ai])
	}
	for ; li < leftN; li++ {
		add(left[li])
	}
	return n
}

func (t *tile) clip1(v int) uint16 {
	return uint16(min(max(v, 0), (1<<t.bitDepth)-1))
}

// readPaletteColors reads the Y or U colours (palette_colors_y/u).
func (t *tile) readPaletteColors(plane, size int, colors *[paletteNumColors]uint16) {
	var cache [2 * paletteNumColors]uint16
	cacheN := t.paletteCache(plane, &cache)
	idx := 0
	for i := 0; i < cacheN && idx < size; i++ {
		if t.d.Literal(1) != 0 {
			colors[idx] = cache[i]
			idx++
		}
	}
	if idx < size {
		colors[idx] = uint16(t.d.Literal(t.bitDepth))
		idx++
	}
	paletteBits := 0
	if idx < size {
		paletteBits = t.bitDepth - 3 + t.d.Literal(2)
	}
	for ; idx < size; idx++ {
		delta := t.d.Literal(paletteBits)
		rng := (1 << t.bitDepth) - 1
		if plane == 0 {
			delta++
			colors[idx] = t.clip1(int(colors[idx-1]) + delta)
			rng -= int(colors[idx])
		} else {
			colors[idx] = t.clip1(int(colors[idx-1]) + delta)
			rng = (1 << t.bitDepth) - int(colors[idx])
		}
		paletteBits = min(paletteBits, ceilLog2(rng))
	}
	slices.Sort(colors[:size])
}

// paletteModeInfo is palette_mode_info (5.11.46).
func (t *tile) paletteModeInfo() {
	b := &t.b
	bsizeCtx := MiWidthLog2[b.size] + MiHeightLog2[b.size] - 2
	if b.yMode == DC_PRED {
		ctx := 0
		if b.availU && t.cell(b.r-1, b.c).palY > 0 {
			ctx++
		}
		if b.availL && t.cell(b.r, b.c-1).palY > 0 {
			ctx++
		}
		if t.d.Symbol(t.cdf.PaletteYMode[bsizeCtx][ctx][:]) != 0 {
			b.palSizeY = t.d.Symbol(t.cdf.PaletteYSize[bsizeCtx][:]) + 2
			t.readPaletteColors(0, b.palSizeY, &b.palY)
		}
	}
	if b.hasChroma && b.uvMode == DC_PRED {
		ctx := 0
		if b.palSizeY > 0 {
			ctx = 1
		}
		if t.d.Symbol(t.cdf.PaletteUvMode[ctx][:]) != 0 {
			b.palSizeUV = t.d.Symbol(t.cdf.PaletteUvSize[bsizeCtx][:]) + 2
			t.readPaletteColors(1, b.palSizeUV, &b.palU)
			if t.d.Literal(1) != 0 {
				minBits := t.bitDepth - 4
				maxVal := 1 << t.bitDepth
				paletteBits := minBits + t.d.Literal(2)
				b.palV[0] = uint16(t.d.Literal(t.bitDepth))
				for idx := 1; idx < b.palSizeUV; idx++ {
					delta := t.d.Literal(paletteBits)
					if delta != 0 && t.d.Literal(1) != 0 {
						delta = -delta
					}
					val := int(b.palV[idx-1]) + delta
					if val < 0 {
						val += maxVal
					}
					if val >= maxVal {
						val -= maxVal
					}
					b.palV[idx] = t.clip1(val)
				}
			} else {
				for idx := 0; idx < b.palSizeUV; idx++ {
					b.palV[idx] = uint16(t.d.Literal(t.bitDepth))
				}
			}
		}
	}
}

func (t *tile) paletteColorCdf(uv bool, n, ctx int) []uint16 {
	c := t.cdf
	if !uv {
		switch n {
		case 2:
			return c.PaletteSize2YColor[ctx][:]
		case 3:
			return c.PaletteSize3YColor[ctx][:]
		case 4:
			return c.PaletteSize4YColor[ctx][:]
		case 5:
			return c.PaletteSize5YColor[ctx][:]
		case 6:
			return c.PaletteSize6YColor[ctx][:]
		case 7:
			return c.PaletteSize7YColor[ctx][:]
		}
		return c.PaletteSize8YColor[ctx][:]
	}
	switch n {
	case 2:
		return c.PaletteSize2UvColor[ctx][:]
	case 3:
		return c.PaletteSize3UvColor[ctx][:]
	case 4:
		return c.PaletteSize4UvColor[ctx][:]
	case 5:
		return c.PaletteSize5UvColor[ctx][:]
	case 6:
		return c.PaletteSize6UvColor[ctx][:]
	case 7:
		return c.PaletteSize7UvColor[ctx][:]
	}
	return c.PaletteSize8UvColor[ctx][:]
}

// paletteTokens is palette_tokens (5.11.49). The colour maps are only needed
// for the contexts, so they stay in the tile's scratch.
func (t *tile) paletteTokens() error {
	b := &t.b
	bh, bw := blockHeight(b.size), blockWidth(b.size)
	onH := min(bh, (t.miRows-b.r)*4)
	onW := min(bw, (t.miCols-b.c)*4)
	if b.palSizeY > 0 {
		if err := t.readColorMap(0, false, b.palSizeY, bw, bh, onW, onH); err != nil {
			return err
		}
	}
	if b.palSizeUV > 0 {
		bh >>= t.subY
		bw >>= t.subX
		onH >>= t.subY
		onW >>= t.subX
		if bw < 4 {
			bw += 2
			onW += 2
		}
		if bh < 4 {
			bh += 2
			onH += 2
		}
		return t.readColorMap(1, true, b.palSizeUV, bw, bh, onW, onH)
	}
	return nil
}

const mapStride = 64

func (t *tile) readColorMap(which int, uv bool, n, bw, bh, onW, onH int) error {
	m := &t.colorMap[which]
	m[0] = uint8(t.ns(n))
	for i := 1; i < onH+onW-1; i++ {
		for j := min(i, onW-1); j >= max(0, i-onH+1); j-- {
			order, ctx := paletteColorContext(m, i-j, j, n)
			if ctx < 0 {
				return errPaletteContext
			}
			idx := t.d.Symbol(t.paletteColorCdf(uv, n, ctx))
			m[(i-j)*mapStride+j] = order[idx]
		}
	}
	for i := 0; i < onH; i++ {
		for j := onW; j < bw; j++ {
			m[i*mapStride+j] = m[i*mapStride+onW-1]
		}
	}
	for i := onH; i < bh; i++ {
		for j := 0; j < bw; j++ {
			m[i*mapStride+j] = m[(onH-1)*mapStride+j]
		}
	}
	return nil
}

// paletteColorContext is get_palette_color_context (5.11.50): the colour order
// and the context of the index at (r, c).
func paletteColorContext(m *[64 * 64]uint8, r, c, n int) (order [paletteNumColors]uint8, ctx int) {
	var scores [paletteNumColors]int
	for i := range order {
		order[i] = uint8(i)
	}
	if c > 0 {
		scores[m[r*mapStride+c-1]&7] += 2
	}
	if r > 0 && c > 0 {
		scores[m[(r-1)*mapStride+c-1]&7]++
	}
	if r > 0 {
		scores[m[(r-1)*mapStride+c]&7] += 2
	}
	for i := 0; i < 3; i++ {
		maxScore, maxIdx := scores[i], i
		for j := i + 1; j < n; j++ {
			if scores[j] > maxScore {
				maxScore, maxIdx = scores[j], j
			}
		}
		if maxIdx != i {
			maxScore = scores[maxIdx]
			maxOrder := order[maxIdx]
			for k := maxIdx; k > i; k-- {
				scores[k] = scores[k-1]
				order[k] = order[k-1]
			}
			scores[i] = maxScore
			order[i] = maxOrder
		}
	}
	hash := 0
	for i := 0; i < 3; i++ {
		hash += scores[i] * PaletteColorHashMultipliers[i]
	}
	if hash < 0 || hash >= len(PaletteColorContext) {
		return order, -1
	}
	return order, PaletteColorContext[hash]
}
