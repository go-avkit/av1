// Package av1 decodes AV1 video written from the specification alone.
//
// The decoder handles intra-only streams: key frames and intra-only frames,
// with the whole post-filter chain (deblocking, CDEF, superres, loop
// restoration and film grain). A stream that needs inter prediction is
// refused with an error wrapping block.ErrUnsupported; the pictures decoded
// before it are still returned.
package av1

import (
	"fmt"
	"math/bits"
	"slices"

	"github.com/go-avkit/av1/block"
	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/obu"
	"github.com/go-avkit/av1/postfilter"
)

// Limits bounds what a Decoder accepts, so that a hostile stream is refused
// before it makes the decoder allocate. The zero value means the level 6.3
// maxima: MaxPicSize 35651584 samples, MaxHSize 16384, MaxVSize 8704,
// MaxTiles 128 and MaxTileCols 16, and the default OBU limits. A frame
// beyond a limit is refused with a *header.LimitError.
type Limits struct {
	Header header.Limits
	OBU    obu.Limits
}

// RelaxedLimits returns limits for conformance streams, which deliberately
// exceed the level 6.3 maxima: frame sizes and tile counts up to what the
// format can express (65536 x 65536 before the area bound, 64 x 64 tiles).
// The picture area stays bounded at 2^27 samples, so a hostile stream still
// cannot make the decoder allocate without limit; the OBU limits are the
// defaults. Use it as Decoder.Limits = av1.RelaxedLimits(), or set the fields of
// Limits.Header individually for a different policy.
func RelaxedLimits() Limits { return Limits{Header: header.RelaxedLimits} }

// ErrUnsupported is returned for streams the decoder cannot decode yet: inter
// frames and show_existing_frame.
var ErrUnsupported = block.ErrUnsupported

// Picture is a decoded picture. Its planes belong to the Decoder and stay
// valid until the next call to Decode.
type Picture struct {
	Width, Height int // luma size: UpscaledWidth x FrameHeight
	BitDepth      int
	NumPlanes     int // 1 for monochrome, else 3
	SubX, SubY    int
	// Planes holds the samples, one uint16 per sample at every bit depth;
	// each plane is Round2(Width, SubX) by Round2(Height, SubY) for chroma.
	Planes    [3]postfilter.Plane
	FrameType header.FrameType
	// GrainApplied reports whether film grain synthesis ran on Planes.
	GrainApplied bool
}

// Decoder decodes a stream one temporal unit at a time. Its zero value is
// ready to use. A Decoder is not safe for concurrent use.
type Decoder struct {
	Limits Limits
	// OperatingPoint selects the operating point (default 0): OBUs outside it
	// are dropped (spec 5.3.1).
	OperatingPoint int
	// AllLayers outputs every shown frame of a temporal unit, one picture per
	// spatial layer, instead of only the highest layer of the operating point
	// (7.18.1). The Argon conformance streams are hashed this way.
	AllLayers bool

	hook func(point string, fh *header.FrameHeader) // test seam, see at
	// observe, when set, is shown the planes of a frame before the post-filter
	// ("pre_filter") and after each of its stages (stageNames); test seam.
	observe func(stage string, planes *[3]postfilter.Plane)

	hd      header.Decoder
	started bool
	pf      postfilter.Pipeline
	slots   [header.NumRefFrames]*entropy.CDFs
	states  [header.NumRefFrames]*block.FrameState
	free    []*block.FrameState
	cur     *pending
	pics    []Picture
	keep    [][3][]uint16 // storage of the pictures detached from the pipeline
}

// detach copies the planes of the pictures already output in this temporal
// unit out of the pipeline's and the reference slots' storage, which the next
// frame of the unit overwrites.
//
// The copies are bounded: a temporal unit may show a slot any number of times
// (a show_existing_frame OBU is a few bytes), so the samples held are limited to
// detachBudgetPictures times Limits.Header.MaxPicSize and a *header.LimitError
// is returned beyond that.
func (d *Decoder) detach() error {
	maxPic := d.Limits.Header.MaxPicSize
	if maxPic == 0 {
		maxPic = header.DefaultLimits.MaxPicSize
	}
	var held uint64
	for i := range d.pics {
		for k := 0; k < d.pics[i].NumPlanes; k++ {
			held += uint64(len(d.pics[i].Planes[k].Pix))
		}
	}
	if budget := detachBudgetPictures * maxPic; held > budget {
		return &header.LimitError{What: "samples held by the pictures of a temporal unit", Value: held, Max: budget}
	}
	for len(d.keep) < len(d.pics) {
		d.keep = append(d.keep, [3][]uint16{})
	}
	for i := range d.pics {
		p := &d.pics[i]
		for k := 0; k < p.NumPlanes; k++ {
			q := &p.Planes[k]
			n := q.Stride * q.H
			if n > len(q.Pix) {
				n = len(q.Pix)
			}
			// A picture detached already points into keep.
			if len(d.keep[i][k]) >= n && n > 0 && &d.keep[i][k][0] == &q.Pix[0] {
				continue
			}
			buf := append(d.keep[i][k][:0], q.Pix[:n]...)
			d.keep[i][k] = buf
			q.Pix = buf
		}
	}
	return nil
}

// detachBudgetPictures times MaxPicSize is how many samples (all planes) the
// pictures of one temporal unit may hold once detached.
const detachBudgetPictures = 32

// trimKeep drops the detached storage when it holds more than the budget. The
// pictures of the previous temporal unit are invalid from this call on, so the
// storage kept across units, indexed by the position of a picture in its unit,
// stays within one budget instead of growing with every unit.
func (d *Decoder) trimKeep() {
	maxPic := d.Limits.Header.MaxPicSize
	if maxPic == 0 {
		maxPic = header.DefaultLimits.MaxPicSize
	}
	var held uint64
	for i := range d.keep {
		for k := range d.keep[i] {
			held += uint64(cap(d.keep[i][k]))
		}
	}
	if held > detachBudgetPictures*maxPic {
		d.keep = nil
	}
}

// pending is a frame whose tiles are still arriving.
type pending struct {
	seq   *header.SequenceHeader
	fh    *header.FrameHeader
	frame *block.Frame
	base  entropy.CDFs
	saved *entropy.CDFs
	done  map[int]bool
}

// Decode decodes one temporal unit in the low-overhead format of spec section
// 5 (the payload of an IVF frame) and returns the pictures it shows. On an
// error the pictures completed before it are returned too. The slice and the
// pictures' planes are valid until the next call.
func (d *Decoder) Decode(tu []byte) ([]Picture, error) {
	if !d.started {
		d.hd.Limits = d.Limits.Header
		d.hd.OperatingPoint = d.OperatingPoint
		d.started = true
	}
	// Elements past len would keep the previous unit's storage reachable.
	// Only [0:len) can be non-zero: pictures are appended at len, a fresh
	// backing array is zero past len, and the layer truncation below clears what
	// it drops. So clearing len elements is O(pictures shown), not O(cap).
	clear(d.pics)
	d.pics = d.pics[:0]
	d.trimKeep()
	objs, err := obu.ParseSection5(tu, d.Limits.OBU)
	if err != nil {
		return d.shown(), fmt.Errorf("av1: %w", err)
	}
	for _, o := range objs {
		if err := d.obu(o); err != nil {
			d.cur = nil
			return d.shown(), err
		}
	}
	// Spec 7.18.1: with several spatial layers in the operating point, only
	// the highest layer of the temporal unit (its last shown frame) is output.
	if n := len(d.pics); n > 1 && !d.AllLayers && d.spatialLayers() > 1 {
		d.pics[0] = d.pics[n-1]
		clear(d.pics[1:])
		d.pics = d.pics[:1]
	}
	return d.shown(), nil
}

// shown is the slice handed to the caller, with its capacity cut to its length:
// an append by the caller then reallocates and cannot write into the decoder's
// array past len, where the next Decode's clear(d.pics) would not reach it.
func (d *Decoder) shown() []Picture { return d.pics[:len(d.pics):len(d.pics)] }

// spatialLayers is the number of spatial layers of the operating point.
func (d *Decoder) spatialLayers() int {
	seq := d.hd.Sequence()
	if seq == nil || d.OperatingPoint < 0 || d.OperatingPoint >= len(seq.OperatingPoints) {
		return 1
	}
	return max(1, bits.OnesCount16(seq.OperatingPoints[d.OperatingPoint].Idc>>8))
}

// at calls the test hook, if any, at a point of the frame's life.
func (d *Decoder) at(point string, fh *header.FrameHeader) {
	if d.hook != nil {
		d.hook(point, fh)
	}
}

func (d *Decoder) obu(o obu.OBU) error {
	res, err := d.hd.Decode(o)
	if err != nil {
		return fmt.Errorf("av1: OBU type %d: %w", o.Type, err)
	}
	// A dropped OBU (res.Dropped) carries neither a frame nor tiles.
	if res.Frame != nil && !res.FrameCopy && o.Type != obu.TypeTileGroup {
		if res.Frame.ShowExistingFrame {
			return d.showExisting(res.Frame)
		}
		if err := d.start(res.Frame); err != nil {
			return err
		}
	}
	if res.Tiles == nil || d.cur == nil {
		return nil
	}
	c := d.cur
	for _, td := range res.Tiles.Tiles {
		// header.Decoder has checked td against the payload.
		cdf := c.base
		cdf.ResetTile()
		if _, err := block.DecodeTileFrame(c.frame, td.TileNum, o.Payload[td.Offset:td.Offset+td.Size], &cdf); err != nil {
			return fmt.Errorf("av1: tile %d: %w", td.TileNum, err)
		}
		if td.TileNum == c.fh.Tile.ContextUpdateTileID {
			saved := cdf
			c.saved = &saved
		}
		c.done[td.TileNum] = true
	}
	if len(c.done) == c.fh.Tile.Cols*c.fh.Tile.Rows {
		d.cur = nil
		return d.finish(c)
	}
	return nil
}

// showExisting outputs the frame held by slot FrameToShowMapIdx (7.21). A shown
// key frame also reloads every slot from it.
func (d *Decoder) showExisting(fh *header.FrameHeader) error {
	if err := d.detach(); err != nil {
		return err
	}
	idx := fh.FrameToShowMapIdx
	st := d.states[idx]
	if st == nil {
		return block.ErrNoReference
	}
	seq := d.hd.Sequence()
	col := &seq.Color
	if !st.HoldsPlanesFor(seq, fh) {
		return block.ErrBadReference
	}
	var planes [3]postfilter.Plane
	f := postfilter.Format{NumPlanes: col.NumPlanes, SubX: int(col.SubsamplingX), SubY: int(col.SubsamplingY), BitDepth: col.BitDepth}
	for p := 0; p < col.NumPlanes; p++ {
		w, h := postfilter.PlaneDims(fh, f, p)
		planes[p] = postfilter.Plane{Pix: st.Pix[p], Stride: st.Stride[p], W: w, H: h}
	}
	out, err := d.pf.Show(seq, fh, &planes)
	if err != nil {
		return fmt.Errorf("av1: film grain: %w", err)
	}
	d.pics = append(d.pics, Picture{
		Width: fh.UpscaledWidth, Height: fh.FrameHeight,
		BitDepth: col.BitDepth, NumPlanes: col.NumPlanes,
		SubX: int(col.SubsamplingX), SubY: int(col.SubsamplingY),
		Planes: *out, FrameType: fh.FrameType, GrainApplied: fh.FilmGrain.ApplyGrain,
	})
	if fh.FrameType == header.KeyFrame {
		old := d.states
		cdf := d.slots[idx]
		for i := range d.slots {
			d.slots[i], d.states[i] = cdf, st
		}
		d.release(old[:])
	}
	return nil
}

var stageNames = [...]string{postfilter.StageDeblock: "deblock", postfilter.StageCDEF: "cdef", postfilter.StageSuperres: "superres", postfilter.StageRestored: "loop_restoration"}

// takeFree returns a frame state no reference slot holds, or nil.
func (d *Decoder) takeFree() *block.FrameState {
	n := len(d.free)
	if n == 0 {
		return nil
	}
	st := d.free[n-1]
	d.free = d.free[:n-1]
	return st
}

// release puts the states in old that no slot references any more on the free
// list.
func (d *Decoder) release(old []*block.FrameState) {
	for i, st := range old {
		if st == nil || slices.Contains(d.states[:], st) || slices.Contains(old[:i], st) {
			continue
		}
		d.free = append(d.free, st)
	}
}

// start prepares the decoding of the frame fh.
func (d *Decoder) start(fh *header.FrameHeader) error {
	seq := d.hd.Sequence()
	d.at("start", fh)
	f, err := block.NewFrame(seq, fh, d.states)
	if err != nil {
		return fmt.Errorf("av1: %w", err)
	}
	d.at("framed", fh)
	c := &pending{seq: seq, fh: fh, frame: f, done: map[int]bool{}}
	if fh.PrimaryRefFrame == header.PrimaryRefNone {
		c.base.InitDefaults(fh.Quant.BaseQIdx)
	} else {
		src := d.slots[fh.RefFrameIdx[fh.PrimaryRefFrame]]
		if src == nil {
			return block.ErrNoReference
		}
		c.base = *src
	}
	d.cur = c
	return nil
}

// finish runs the frame end: the reference update (7.20), the post-filters
// and the output.
func (d *Decoder) finish(c *pending) error {
	final := c.base
	if !c.fh.DisableFrameEndUpdateCdf && c.saved != nil {
		final = *c.saved
	}
	final.ClearCounters()
	var curr [3]postfilter.Plane
	for p := 0; p < c.seq.Color.NumPlanes; p++ {
		pix, stride, w, h := c.frame.Plane(p)
		curr[p] = postfilter.Plane{Pix: pix, Stride: stride, W: w, H: h}
	}
	d.at("finish", c.fh)
	if err := d.detach(); err != nil {
		return err
	}
	var obs postfilter.Observer
	if d.observe != nil {
		d.observe("pre_filter", &curr)
		obs = func(s postfilter.Stage, pl *[3]postfilter.Plane) { d.observe(stageNames[s], pl) }
	}
	res, err := d.pf.Run(c.seq, c.fh, c.frame.Info(), &curr, obs)
	if err != nil {
		return fmt.Errorf("av1: post-filter: %w", err)
	}
	if c.fh.RefreshFrameFlags != 0 {
		st := c.frame.StateInto(d.takeFree())
		st.StorePixels(res.Frame, c.seq.Color.NumPlanes)
		old := d.states
		for i := range d.slots {
			if c.fh.RefreshFrameFlags&(1<<uint(i)) != 0 {
				cc := final
				d.slots[i], d.states[i] = &cc, st
			}
		}
		d.release(old[:])
	}
	if !c.fh.ShowFrame {
		return nil
	}
	col := &c.seq.Color
	d.pics = append(d.pics, Picture{
		Width: c.fh.UpscaledWidth, Height: c.fh.FrameHeight,
		BitDepth: col.BitDepth, NumPlanes: col.NumPlanes,
		SubX: int(col.SubsamplingX), SubY: int(col.SubsamplingY),
		Planes: *res.Output, FrameType: c.fh.FrameType, GrainApplied: c.fh.FilmGrain.ApplyGrain,
	})
	return nil
}
