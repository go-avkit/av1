package postfilter

import (
	"errors"

	"github.com/go-avkit/av1/header"
)

// ErrFilmGrain is returned, wrapped by nothing, when film grain parameters or
// the picture they are applied to are outside what 5.9.30 and 7.18.3 allow.
var ErrFilmGrain = errors.New("postfilter: invalid film grain parameters")

const (
	grainW  = 82
	grainH  = 73
	stripeH = 34
)

// Grain holds the scratch state of film grain synthesis (7.18.3). Reusing one
// Grain across frames makes synthesis allocation free once it has seen the
// largest frame.
type Grain struct {
	rnd                  uint16
	grainMin, grainMax   int
	luma, cb, cr         [grainH * grainW]int32
	lut                  [3][256]int32
	stripe               [2][3][]int32 // current and previous noise stripe
	noise                []int32
	bitDepth             int
	subX, subY           int
	numPlanes, w, h      int
	stripeStride         int
	fg                   *header.FilmGrain
	minValue, maxL, maxC int
}

// ValidateFilmGrain checks the parameters the synthesis indexes arrays with:
// point counts, strictly increasing point positions (the scaling function
// divides by their difference), the auto-regression lag and the shifts.
func ValidateFilmGrain(fg *header.FilmGrain, f Format) error {
	if f.BitDepth != 8 && f.BitDepth != 10 && f.BitDepth != 12 {
		return ErrFilmGrain
	}
	if f.NumPlanes != 1 && f.NumPlanes != 3 {
		return ErrFilmGrain
	}
	if fg.NumYPoints > 14 || fg.NumCbPoints > 10 || fg.NumCrPoints > 10 {
		return ErrFilmGrain
	}
	for i := 1; i < int(fg.NumYPoints); i++ {
		if fg.PointYValue[i] <= fg.PointYValue[i-1] {
			return ErrFilmGrain
		}
	}
	for i := 1; i < int(fg.NumCbPoints); i++ {
		if fg.PointCbValue[i] <= fg.PointCbValue[i-1] {
			return ErrFilmGrain
		}
	}
	for i := 1; i < int(fg.NumCrPoints); i++ {
		if fg.PointCrValue[i] <= fg.PointCrValue[i-1] {
			return ErrFilmGrain
		}
	}
	if fg.ArCoeffLag > 3 || fg.ArCoeffShiftMinus6 > 3 || fg.GrainScaleShift > 3 || fg.GrainScalingMinus8 > 3 {
		return ErrFilmGrain
	}
	if fg.CbOffset > 511 || fg.CrOffset > 511 {
		return ErrFilmGrain
	}
	return nil
}

func (g *Grain) random(bits uint) int {
	r := g.rnd
	bit := (r ^ r>>1 ^ r>>3 ^ r>>12) & 1
	r = r>>1 | bit<<15
	g.rnd = r
	return int(r>>(16-bits)) & (1<<bits - 1)
}

func (g *Grain) clipGrain(v int) int { return clip3(g.grainMin, g.grainMax, v) }

// Apply is the film grain synthesis process (7.18.3.1): it adds grain to the
// w x h output picture in out (OutY, OutU, OutV). mcIdentity is
// matrix_coefficients == MC_IDENTITY.
func (g *Grain) Apply(fg *header.FilmGrain, f Format, mcIdentity bool, w, h int, out *[3]Plane) error {
	if err := ValidateFilmGrain(fg, f); err != nil {
		return err
	}
	if w <= 0 || h <= 0 {
		return ErrFilmGrain
	}
	for p := 0; p < f.NumPlanes; p++ {
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = f.SubX, f.SubY
		}
		if out[p].W < (w+subX)>>uint(subX) || out[p].H < (h+subY)>>uint(subY) {
			return ErrFilmGrain
		}
	}
	g.fg, g.bitDepth, g.subX, g.subY, g.numPlanes, g.w, g.h = fg, f.BitDepth, f.SubX, f.SubY, f.NumPlanes, w, h
	g.rnd = fg.GrainSeed
	center := 128 << uint(f.BitDepth-8)
	g.grainMin = -center
	g.grainMax = (256 << uint(f.BitDepth-8)) - 1 - center
	g.generateGrain()
	g.initScaling()
	g.addNoise(out, mcIdentity)
	return nil
}

// generateGrain is the generate grain process (7.18.3.3).
func (g *Grain) generateGrain() {
	fg := g.fg
	shift := uint(12 - g.bitDepth + int(fg.GrainScaleShift))
	for y := 0; y < grainH; y++ {
		for x := 0; x < grainW; x++ {
			v := 0
			if fg.NumYPoints > 0 {
				v = int(GaussianSequence[g.random(11)])
			}
			g.luma[y*grainW+x] = int32(round2(v, shift))
		}
	}
	lag := int(fg.ArCoeffLag)
	arShift := uint(fg.ArCoeffShiftMinus6) + 6
	for y := 3; y < grainH; y++ {
		for x := 3; x < grainW-3; x++ {
			s, pos := 0, 0
		luma:
			for dr := -lag; dr <= 0; dr++ {
				for dc := -lag; dc <= lag; dc++ {
					if dr == 0 && dc == 0 {
						break luma
					}
					c := int(fg.ArCoeffsYPlus128[pos]) - 128
					s += int(g.luma[(y+dr)*grainW+x+dc]) * c
					pos++
				}
			}
			g.luma[y*grainW+x] = int32(g.clipGrain(int(g.luma[y*grainW+x]) + round2(s, arShift)))
		}
	}
	if g.numPlanes == 1 {
		return
	}
	chromaW, chromaH := 82, 73
	if g.subX != 0 {
		chromaW = 44
	}
	if g.subY != 0 {
		chromaH = 38
	}
	fill := func(dst []int32, seed uint16, on bool) {
		g.rnd = fg.GrainSeed ^ seed
		for y := 0; y < chromaH; y++ {
			for x := 0; x < chromaW; x++ {
				v := 0
				if on {
					v = int(GaussianSequence[g.random(11)])
				}
				dst[y*grainW+x] = int32(round2(v, shift))
			}
		}
	}
	fill(g.cb[:], 0xb524, fg.NumCbPoints > 0 || fg.ChromaScalingFromLuma)
	fill(g.cr[:], 0x49d8, fg.NumCrPoints > 0 || fg.ChromaScalingFromLuma)
	for y := 3; y < chromaH; y++ {
		for x := 3; x < chromaW-3; x++ {
			s0, s1, pos := 0, 0, 0
		chroma:
			for dr := -lag; dr <= 0; dr++ {
				for dc := -lag; dc <= lag; dc++ {
					c0 := int(fg.ArCoeffsCbPlus128[pos]) - 128
					c1 := int(fg.ArCoeffsCrPlus128[pos]) - 128
					if dr == 0 && dc == 0 {
						if fg.NumYPoints > 0 {
							luma := 0
							lumaX := ((x - 3) << uint(g.subX)) + 3
							lumaY := ((y - 3) << uint(g.subY)) + 3
							for i := 0; i <= g.subY; i++ {
								for j := 0; j <= g.subX; j++ {
									luma += int(g.luma[(lumaY+i)*grainW+lumaX+j])
								}
							}
							luma = round2(luma, uint(g.subX+g.subY))
							s0 += luma * c0
							s1 += luma * c1
						}
						break chroma
					}
					s0 += int(g.cb[(y+dr)*grainW+x+dc]) * c0
					s1 += int(g.cr[(y+dr)*grainW+x+dc]) * c1
					pos++
				}
			}
			g.cb[y*grainW+x] = int32(g.clipGrain(int(g.cb[y*grainW+x]) + round2(s0, arShift)))
			g.cr[y*grainW+x] = int32(g.clipGrain(int(g.cr[y*grainW+x]) + round2(s1, arShift)))
		}
	}
}

// point returns get_x and get_y of 7.18.3.4 for point i of plane.
func (g *Grain) point(plane, i int) (x, y int) {
	fg := g.fg
	switch {
	case plane == 0 || fg.ChromaScalingFromLuma:
		return int(fg.PointYValue[i]), int(fg.PointYScaling[i])
	case plane == 1:
		return int(fg.PointCbValue[i]), int(fg.PointCbScaling[i])
	}
	return int(fg.PointCrValue[i]), int(fg.PointCrScaling[i])
}

// initScaling is the scaling lookup initialization process (7.18.3.4).
func (g *Grain) initScaling() {
	fg := g.fg
	for plane := 0; plane < g.numPlanes; plane++ {
		numPoints := int(fg.NumYPoints)
		if plane == 1 && !fg.ChromaScalingFromLuma {
			numPoints = int(fg.NumCbPoints)
		} else if plane == 2 && !fg.ChromaScalingFromLuma {
			numPoints = int(fg.NumCrPoints)
		}
		lut := &g.lut[plane]
		if numPoints == 0 {
			*lut = [256]int32{}
			continue
		}
		x0, y0 := g.point(plane, 0)
		for x := 0; x < x0; x++ {
			lut[x] = int32(y0)
		}
		for i := 0; i < numPoints-1; i++ {
			xi, yi := g.point(plane, i)
			xn, yn := g.point(plane, i+1)
			deltaY, deltaX := yn-yi, xn-xi
			delta := deltaY * ((65536 + deltaX>>1) / deltaX)
			for x := 0; x < deltaX; x++ {
				lut[xi+x] = int32(yi + (x*delta+32768)>>16)
			}
		}
		xl, yl := g.point(plane, numPoints-1)
		for x := xl; x < 256; x++ {
			lut[x] = int32(yl)
		}
	}
}

// scaleLut is scale_lut of 7.18.3.5.
func (g *Grain) scaleLut(plane, index int) int {
	shift := uint(g.bitDepth - 8)
	x := index >> shift
	rem := index - x<<shift
	if g.bitDepth == 8 || x == 255 {
		return int(g.lut[plane][x])
	}
	start, end := int(g.lut[plane][x]), int(g.lut[plane][x+1])
	return start + round2((end-start)*rem, shift)
}

func growI32s(s []int32, n int) []int32 {
	if cap(s) < n {
		return make([]int32, n)
	}
	return s[:n]
}

// addNoise is the add noise synthesis process (7.18.3.5). The spec builds all
// noise stripes and a full noise image, then blends; stripe k only reads
// stripe k-1, and the chroma blend reads the luma before it is noised, so the
// stripes are processed one at a time with the same result.
func (g *Grain) addNoise(out *[3]Plane, mcIdentity bool) {
	fg := g.fg
	w, h := g.w, g.h
	g.stripeStride = w + 48
	for k := 0; k < 2; k++ {
		for p := 0; p < g.numPlanes; p++ {
			g.stripe[k][p] = growI32s(g.stripe[k][p], stripeH*g.stripeStride)
		}
	}
	g.noise = growI32s(g.noise, g.stripeStride)
	bd := uint(g.bitDepth - 8)
	if fg.ClipToRestrictedRange {
		g.minValue = 16 << bd
		g.maxL = 235 << bd
		g.maxC = 240 << bd
		if mcIdentity {
			g.maxC = g.maxL
		}
	} else {
		g.minValue = 0
		g.maxL = (256 << bd) - 1
		g.maxC = g.maxL
	}
	lumaNum := 0
	for y := 0; y < (h+1)/2; y += 16 {
		cur, prev := lumaNum&1, (lumaNum+1)&1
		g.buildStripe(lumaNum, cur)
		g.blendStripe(out, lumaNum, cur, prev)
		lumaNum++
	}
}

// buildStripe fills noiseStripe[lumaNum] (the first loop of 7.18.3.5) into
// buffer slot cur.
func (g *Grain) buildStripe(lumaNum, cur int) {
	fg := g.fg
	g.rnd = fg.GrainSeed
	g.rnd ^= uint16((lumaNum*37+178)&255) << 8
	g.rnd ^= uint16((lumaNum*173 + 105) & 255)
	sw := g.stripeStride
	for x := 0; x < (g.w+1)/2; x += 16 {
		rnd := g.random(8)
		offsetX, offsetY := rnd>>4, rnd&15
		for plane := 0; plane < g.numPlanes; plane++ {
			psx, psy := 0, 0
			grain := g.luma[:]
			if plane > 0 {
				psx, psy = g.subX, g.subY
				grain = g.cb[:]
				if plane == 2 {
					grain = g.cr[:]
				}
			}
			offX, offY := 9+offsetX*2, 9+offsetY*2
			if psx != 0 {
				offX = 6 + offsetX
			}
			if psy != 0 {
				offY = 6 + offsetY
			}
			buf := g.stripe[cur][plane]
			for i := 0; i < stripeH>>uint(psy); i++ {
				for j := 0; j < stripeH>>uint(psx); j++ {
					v := int(grain[(offY+i)*grainW+offX+j])
					if psx == 0 {
						at := i*sw + x*2 + j
						if j < 2 && fg.OverlapFlag && x > 0 {
							old := int(buf[at])
							if j == 0 {
								v = old*27 + v*17
							} else {
								v = old*17 + v*27
							}
							v = g.clipGrain(round2(v, 5))
						}
						buf[at] = int32(v)
					} else {
						at := i*sw + x + j
						if j == 0 && fg.OverlapFlag && x > 0 {
							old := int(buf[at])
							v = old*23 + v*22
							v = g.clipGrain(round2(v, 5))
						}
						buf[at] = int32(v)
					}
				}
			}
		}
	}
}

// blendStripe forms the noise image rows of stripe lumaNum (second loop of
// 7.18.3.5) and blends them into out (third part), chroma before luma.
func (g *Grain) blendStripe(out *[3]Plane, lumaNum, cur, prev int) {
	fg := g.fg
	w, h := g.w, g.h
	sw := g.stripeStride
	scalingShift := uint(fg.GrainScalingMinus8) + 8
	maxPix := 1<<uint(g.bitDepth) - 1
	bd := uint(g.bitDepth - 8)
	order := []int{1, 2, 0}
	if g.numPlanes == 1 {
		order = order[2:]
	}
	for _, plane := range order {
		psx, psy := 0, 0
		if plane > 0 {
			psx, psy = g.subX, g.subY
		}
		pw, ph := (w+psx)>>uint(psx), (h+psy)>>uint(psy)
		rows := 32 >> uint(psy)
		on := fg.NumYPoints > 0
		if plane == 1 {
			on = fg.NumCbPoints > 0 || fg.ChromaScalingFromLuma
		} else if plane == 2 {
			on = fg.NumCrPoints > 0 || fg.ChromaScalingFromLuma
		}
		for i := 0; i < rows; i++ {
			y := lumaNum<<uint(5-psy) + i
			if y >= ph {
				break
			}
			if !on {
				continue
			}
			noise := g.noise[:pw]
			for x := 0; x < pw; x++ {
				v := int(g.stripe[cur][plane][i*sw+x])
				if psy == 0 {
					if i < 2 && lumaNum > 0 && fg.OverlapFlag {
						old := int(g.stripe[prev][plane][(i+32)*sw+x])
						if i == 0 {
							v = old*27 + v*17
						} else {
							v = old*17 + v*27
						}
						v = g.clipGrain(round2(v, 5))
					}
				} else if i < 1 && lumaNum > 0 && fg.OverlapFlag {
					old := int(g.stripe[prev][plane][(i+16)*sw+x])
					v = old*23 + v*22
					v = g.clipGrain(round2(v, 5))
				}
				noise[x] = int32(v)
			}
			dst := out[plane].Pix[y*out[plane].Stride:]
			if plane == 0 {
				for x := 0; x < pw; x++ {
					orig := int(dst[x])
					n := round2(g.scaleLut(0, orig)*int(noise[x]), scalingShift)
					dst[x] = uint16(clip3(g.minValue, g.maxL, orig+n))
				}
				continue
			}
			lumaRow := out[0].Pix[(y<<uint(psy))*out[0].Stride:]
			mult, lumaMult, offset := int(fg.CbMult), int(fg.CbLumaMult), int(fg.CbOffset)
			if plane == 2 {
				mult, lumaMult, offset = int(fg.CrMult), int(fg.CrLumaMult), int(fg.CrOffset)
			}
			for x := 0; x < pw; x++ {
				lumaX := x << uint(psx)
				lumaNextX := min(lumaX+1, w-1)
				averageLuma := int(lumaRow[lumaX])
				if psx != 0 {
					averageLuma = round2(int(lumaRow[lumaX])+int(lumaRow[lumaNextX]), 1)
				}
				orig := int(dst[x])
				merged := averageLuma
				if !fg.ChromaScalingFromLuma {
					combined := averageLuma*(lumaMult-128) + orig*(mult-128)
					merged = clip3(0, maxPix, (combined>>6)+(offset-256)<<bd)
				}
				n := round2(g.scaleLut(plane, merged)*int(noise[x]), scalingShift)
				dst[x] = uint16(clip3(g.minValue, g.maxC, orig+n))
			}
		}
	}
}
