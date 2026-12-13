package postfilter

import (
	"errors"
	"fmt"

	"github.com/go-avkit/av1/header"
)

// Stage names a point of the post-filter pipeline at which a Pipeline can
// show its planes to an observer.
type Stage int

// The stages, in pipeline order. The planes seen at StageDeblock and
// StageCDEF are the decoded area; at StageSuperres and StageRestored they have
// the upscaled width.
const (
	StageDeblock  Stage = iota // CurrFrame after 7.14
	StageCDEF                  // CdefFrame, 7.15
	StageSuperres              // UpscaledCdefFrame, 7.16
	StageRestored              // LrFrame, 7.17
)

// Observer is called by Run after each stage with the planes of that stage.
// The planes belong to the pipeline and are valid only during the call.
type Observer func(Stage, *[3]Plane)

// ErrFrameSize is returned for a frame whose dimensions are inconsistent
// with its mode info.
var ErrFrameSize = errors.New("postfilter: frame size does not match the mode info")

// ErrRestorationUnit is returned for a frame whose loop restoration unit size
// is not 32, 64, 128 or 256 (5.9.20), or whose unit table does not cover the
// plane; no frame header can declare either and the looprestoration kernels
// cannot filter them.
var ErrRestorationUnit = errors.New("postfilter: invalid loop restoration units (size must be 32, 64, 128 or 256)")

// RestorationTileSizeMax is RESTORATION_TILESIZE_MAX (3), the largest
// restoration unit size lr_params can declare.
const RestorationTileSizeMax = 256

// Pipeline runs decode_frame_wrapup's post-processing (7.4 steps 1 to 5) and
// film grain synthesis (7.18.3). It keeps its buffers between frames: once it
// has seen the largest frame, Run does not allocate.
type Pipeline struct {
	restorer Restorer
	grain    Grain
	bufs     [5][3][]uint16 // cdef, upscaled cdef, upscaled curr, lr, output
	planes   [5][3]Plane
	// views are the planes handed to the filters; they live here so that
	// pointers to them do not make Run allocate.
	cdefV, upCdefV, upCurrV, lrV, outV [3]Plane
}

const (
	bufCdef = iota
	bufUpCdef
	bufUpCurr
	bufLr
	bufOut
)

// plane sizes the buffer b of plane p for w x h samples (plus a margin) and
// returns it.
func (p *Pipeline) plane(b, pl, w, h int) *Plane {
	stride := w + 8
	n := stride * (h + 8)
	if cap(p.bufs[b][pl]) < n {
		p.bufs[b][pl] = make([]uint16, n)
	}
	p.planes[b][pl] = Plane{Pix: p.bufs[b][pl][:n], Stride: stride, W: w, H: h}
	return &p.planes[b][pl]
}

// Result is what Run returns. Both arrays alias pipeline storage and are
// valid until the next call to Run.
type Result struct {
	// Frame is LrFrame, the picture a reference slot keeps
	// (UpscaledWidth x FrameHeight).
	Frame *[3]Plane
	// Output is the picture to display: Frame with film grain applied, or
	// Frame itself when the frame carries no grain.
	Output *[3]Plane
}

// Run post-processes one decoded frame. curr is CurrFrame (modified in place
// by the deblocking filter), in the mode info the block decoder recorded. obs
// may be nil.
func (p *Pipeline) Run(seq *header.SequenceHeader, fh *header.FrameHeader, in *Info, curr *[3]Plane, obs Observer) (Result, error) {
	f := Format{NumPlanes: seq.Color.NumPlanes, SubX: int(seq.Color.SubsamplingX), SubY: int(seq.Color.SubsamplingY), BitDepth: seq.Color.BitDepth}
	if f.NumPlanes < 1 || f.NumPlanes > 3 || in.MiRows != fh.MiRows || in.MiCols != fh.MiCols {
		return Result{}, ErrFrameSize
	}
	for pl := 0; pl < f.NumPlanes; pl++ {
		w, h := (in.MiCols*4)>>uint(sub(f.SubX, pl)), (in.MiRows*4)>>uint(sub(f.SubY, pl))
		c := &curr[pl]
		if c.Stride < w || len(c.Pix) < (h-1)*c.Stride+w {
			return Result{}, fmt.Errorf("%w: plane %d", ErrFrameSize, pl)
		}
	}
	if err := checkRestorationUnits(fh, f, in); err != nil {
		return Result{}, err
	}
	if fh.LF.Level[0] != 0 || fh.LF.Level[1] != 0 {
		Deblock(fh, f, in, curr)
	}
	if obs != nil {
		obs(StageDeblock, curr)
	}
	var cdef, upCdef, upCurr, lr, out [3]*Plane
	for pl := 0; pl < f.NumPlanes; pl++ {
		sx, sy := sub(f.SubX, pl), sub(f.SubY, pl)
		dw, dh := (in.MiCols*4)>>uint(sx), (in.MiRows*4)>>uint(sy)
		uw, uh := PlaneDims(fh, f, pl)
		cdef[pl] = p.plane(bufCdef, pl, dw, dh)
		upCdef[pl] = cdef[pl]
		upCurr[pl] = &curr[pl]
		if fh.UseSuperres {
			upCdef[pl] = p.plane(bufUpCdef, pl, max(uw, dw), max(uh, dh))
			upCurr[pl] = p.plane(bufUpCurr, pl, max(uw, dw), max(uh, dh))
		}
		lr[pl] = p.plane(bufLr, pl, uw, uh)
		out[pl] = p.plane(bufOut, pl, uw, uh)
	}
	cdefA, upCdefA, upCurrA, lrA, outA := &p.cdefV, &p.upCdefV, &p.upCurrV, &p.lrV, &p.outV
	for pl := 0; pl < f.NumPlanes; pl++ {
		cdefA[pl], upCdefA[pl], upCurrA[pl], lrA[pl], outA[pl] = *cdef[pl], *upCdef[pl], *upCurr[pl], *lr[pl], *out[pl]
	}
	CDEF(fh, f, in, curr, cdefA)
	if obs != nil {
		obs(StageCDEF, cdefA)
	}
	if fh.UseSuperres {
		Upscale(fh, f, cdefA, upCdefA)
		Upscale(fh, f, curr, upCurrA)
	} else {
		*upCdefA, *upCurrA = *cdefA, *curr
	}
	if obs != nil {
		obs(StageSuperres, upCdefA)
	}
	p.restorer.Restore(fh, f, in, upCurrA, upCdefA, lrA)
	for pl := 0; pl < f.NumPlanes; pl++ {
		w, h := PlaneDims(fh, f, pl)
		lrA[pl].W, lrA[pl].H = w, h
	}
	if obs != nil {
		obs(StageRestored, lrA)
	}
	res := Result{Frame: lrA, Output: lrA}
	if fh.FilmGrain.ApplyGrain {
		for pl := 0; pl < f.NumPlanes; pl++ {
			w, h := PlaneDims(fh, f, pl)
			o := &outA[pl]
			for y := 0; y < h; y++ {
				copy(o.Pix[y*o.Stride:y*o.Stride+w], lrA[pl].Pix[y*lrA[pl].Stride:y*lrA[pl].Stride+w])
			}
		}
		w, h := fh.UpscaledWidth, fh.FrameHeight
		if err := p.grain.Apply(&fh.FilmGrain, f, seq.Color.MatrixCoefficients == 0, w, h, outA); err != nil {
			return Result{}, err
		}
		res.Output = outA
	}
	return res, nil
}

// Show produces the output of a show_existing_frame: the stored picture src
// (UpscaledWidth x FrameHeight) with film grain applied when fh carries it.
// The result aliases pipeline storage (or src when there is no grain).
func (p *Pipeline) Show(seq *header.SequenceHeader, fh *header.FrameHeader, src *[3]Plane) (*[3]Plane, error) {
	if !fh.FilmGrain.ApplyGrain {
		return src, nil
	}
	f := Format{NumPlanes: seq.Color.NumPlanes, SubX: int(seq.Color.SubsamplingX), SubY: int(seq.Color.SubsamplingY), BitDepth: seq.Color.BitDepth}
	outA := &p.outV
	for pl := 0; pl < f.NumPlanes; pl++ {
		w, h := PlaneDims(fh, f, pl)
		o := p.plane(bufOut, pl, w, h)
		for y := 0; y < h; y++ {
			copy(o.Pix[y*o.Stride:y*o.Stride+w], src[pl].Pix[y*src[pl].Stride:y*src[pl].Stride+w])
		}
		outA[pl] = *o
	}
	if err := p.grain.Apply(&fh.FilmGrain, f, seq.Color.MatrixCoefficients == 0, fh.UpscaledWidth, fh.FrameHeight, outA); err != nil {
		return nil, err
	}
	return outA, nil
}

// sub returns the subsampling shift of plane pl: 0 for luma.
func sub(s, pl int) int {
	if pl == 0 {
		return 0
	}
	return s
}
