package postfilter

import "github.com/go-avkit/av1/header"

// Constants of 3 (superres).
const (
	superresScaleBits    = 14
	superresScaleMask    = 1<<superresScaleBits - 1
	superresExtraBits    = 8
	superresFilterTaps   = 8
	superresFilterOffset = 3
	filterBits           = 7
)

// PlaneDims returns the sample dimensions of a plane of the upscaled frame:
// Round2(UpscaledWidth, subX) by Round2(FrameHeight, subY).
func PlaneDims(fh *header.FrameHeader, f Format, plane int) (w, h int) {
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = f.SubX, f.SubY
	}
	return round2(fh.UpscaledWidth, uint(subX)), round2(fh.FrameHeight, uint(subY))
}

// Upscale is the upscaling process (7.16). src holds a frame of FrameWidth
// samples; dst receives the UpscaledWidth wide result. src and dst must not
// share storage.
func Upscale(fh *header.FrameHeader, f Format, src, dst *[3]Plane) {
	for plane := 0; plane < f.NumPlanes; plane++ {
		subX := 0
		if plane > 0 {
			subX = f.SubX
		}
		upscaledW, planeH := PlaneDims(fh, f, plane)
		downscaledW := round2(fh.FrameWidth, uint(subX))
		stepX := ((downscaledW << superresScaleBits) + upscaledW/2) / upscaledW
		err := upscaledW*stepX - downscaledW<<superresScaleBits
		initialSubpelX := (-((upscaledW-downscaledW)<<(superresScaleBits-1))+upscaledW/2)/upscaledW +
			(1 << (superresExtraBits - 1)) - err/2
		initialSubpelX &= superresScaleMask
		maxX := (fh.MiCols>>uint(subX))*4 - 1
		maxV := 1<<uint(f.BitDepth) - 1
		s, d := &src[plane], &dst[plane]
		for y := 0; y < planeH; y++ {
			row := s.Pix[y*s.Stride:]
			out := d.Pix[y*d.Stride:]
			for x := 0; x < upscaledW; x++ {
				srcX := -(1 << superresScaleBits) + initialSubpelX + x*stepX
				srcXPx := srcX >> superresScaleBits
				srcXSubpel := (srcX & superresScaleMask) >> superresExtraBits
				sum := 0
				for k := 0; k < superresFilterTaps; k++ {
					sampleX := clip3(0, maxX, srcXPx+k-superresFilterOffset)
					sum += int(row[sampleX]) * int(UpscaleFilter[srcXSubpel][k])
				}
				out[x] = uint16(clip3(0, maxV, round2(sum, filterBits)))
			}
		}
	}
}
