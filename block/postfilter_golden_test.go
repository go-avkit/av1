package block_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-avkit/av1/block"
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/postfilter"
)

type s4Stage struct {
	Stage  string   `json:"stage"`
	Width  int      `json:"width"`
	Planes s2Planes `json:"planes"`
}

type s4Output struct {
	FilmGrain        s2Planes `json:"film_grain"`
	NoFilmGrain      s2Planes `json:"no_film_grain"`
	FilmGrainApplied bool     `json:"film_grain_applied"`
}

type s4Frame struct {
	DecodeIndex int        `json:"decode_index"`
	BitDepth    int        `json:"bit_depth"`
	Stages      []s4Stage  `json:"stages"`
	Outputs     []s4Output `json:"outputs"`
}

type s4Golden struct {
	Schema string    `json:"schema"`
	Frames []s4Frame `json:"frames"`
}

// stageDims returns the luma size a stage is hashed at.
func stageDims(stage string, fh *header.FrameHeader) (w, h int) {
	if stage == "superres" || stage == "loop_restoration" {
		return fh.UpscaledWidth, fh.FrameHeight
	}
	return fh.FrameWidth, fh.FrameHeight
}

// hashPlanes compares the planes of one stage with the golden's hashes and
// returns a description of the first difference, or "".
func hashPlanes(seq *header.SequenceHeader, pl *[3]postfilter.Plane, w, h int, want s2Planes) string {
	bd := seq.Color.BitDepth
	for p := 0; p < seq.Color.NumPlanes; p++ {
		pw, ph := w, h
		if p > 0 {
			sx, sy := int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
			pw, ph = (w+sx)>>sx, (h+sy)>>sy
		}
		got := planeHash(pl[p].Pix, pl[p].Stride, 0, 0, pw, ph, bd)
		if wnt, ok := want[planeNames[p]]; !ok {
			return "golden has no plane " + planeNames[p]
		} else if got != wnt {
			return fmt.Sprintf("plane %s: hash %s, golden %s", planeNames[p], got[:16], wnt[:16])
		}
	}
	return ""
}

// framePlanes returns CurrFrame of f as postfilter planes.
func framePlanes(seq *header.SequenceHeader, f *block.Frame) *[3]postfilter.Plane {
	var out [3]postfilter.Plane
	for p := 0; p < seq.Color.NumPlanes; p++ {
		pix, stride, w, h := f.Plane(p)
		out[p] = postfilter.Plane{Pix: pix, Stride: stride, W: w, H: h}
	}
	return &out
}

// checkPostFilters runs the post-filters over one reconstructed frame and
// compares every stage and the output with the golden. The first diverging
// stage is named.
func checkPostFilters(pf *postfilter.Pipeline, seq *header.SequenceHeader, fh *header.FrameHeader, f *block.Frame, g *s4Frame, bad func(string, ...any)) *[3]postfilter.Plane {
	if seq.Color.BitDepth != g.BitDepth {
		bad("frame %d: bit depth %d, golden %d", g.DecodeIndex, seq.Color.BitDepth, g.BitDepth)
		return nil
	}
	stages := map[string]s4Stage{}
	for _, s := range g.Stages {
		stages[s.Stage] = s
	}
	first := ""
	note := func(stage, msg string) {
		if msg != "" && first == "" {
			first = stage
			bad("frame %d: first diverging stage %s: %s", g.DecodeIndex, stage, msg)
		}
	}
	curr := framePlanes(seq, f)
	check := func(stage string, pl *[3]postfilter.Plane) {
		s, ok := stages[stage]
		if !ok {
			note(stage, "no golden for this stage")
			return
		}
		w, h := stageDims(stage, fh)
		note(stage, hashPlanes(seq, pl, w, h, s.Planes))
	}
	check("pre_filter", curr)
	obs := func(st postfilter.Stage, pl *[3]postfilter.Plane) {
		switch st {
		case postfilter.StageDeblock:
			check("deblock", pl)
		case postfilter.StageCDEF:
			check("cdef", pl)
		case postfilter.StageSuperres:
			check("superres", pl)
		case postfilter.StageRestored:
			check("loop_restoration", pl)
		}
	}
	res, err := pf.Run(seq, fh, f.Info(), curr, obs)
	if err != nil {
		bad("frame %d: post-filters: %v", g.DecodeIndex, err)
		return nil
	}
	if len(g.Outputs) == 0 && fh.ShowFrame {
		bad("frame %d: golden has no output", g.DecodeIndex)
	}
	w, h := fh.UpscaledWidth, fh.FrameHeight
	for i, o := range g.Outputs {
		if m := hashPlanes(seq, res.Frame, w, h, o.NoFilmGrain); m != "" {
			note("output.no_film_grain", fmt.Sprintf("output %d: %s", i, m))
		}
		if m := hashPlanes(seq, res.Output, w, h, o.FilmGrain); m != "" {
			note("output.film_grain", fmt.Sprintf("output %d: %s", i, m))
		}
		if o.FilmGrainApplied != fh.FilmGrain.ApplyGrain {
			note("output.film_grain", fmt.Sprintf("output %d: film_grain_applied %v, header apply_grain %v", i, o.FilmGrainApplied, fh.FilmGrain.ApplyGrain))
		}
	}
	return res.Frame
}

// TestPostFilterGoldens decodes every vector of goldens/s4 and compares each
// key and intra-only frame after every post-filter stage, and the output
// picture with and without film grain, with the golden hashes. A missing
// golden fails the test. CI skips it: the clean-room files are not in this
// repository.
func TestPostFilterGoldens(t *testing.T) {
	root := cleanroomDir()
	files, err := filepath.Glob(filepath.Join(root, "goldens", "s4", "*.json"))
	if err != nil || len(files) != 242 {
		t.Fatalf("expected 242 goldens in %s/goldens/s4, found %d (err %v)", root, len(files), err)
	}
	pending := pendingRecon()
	checked, deferred := 0, 0
	defer func() {
		t.Logf("%d intra frames compared, %d pending", checked, deferred)
		if checked+deferred != 283 || checked < 281 {
			t.Errorf("%d frames compared and %d pending, the goldens hold 283", checked, deferred)
		}
	}()
	pf := &postfilter.Pipeline{}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var g4 s4Golden
			if err := json.Unmarshal(raw, &g4); err != nil {
				t.Fatal(err)
			}
			if g4.Schema != "go-avkit/av1-cleanroom/s4/v1" || len(g4.Frames) == 0 {
				t.Fatalf("bad golden: schema %q, %d frames", g4.Schema, len(g4.Frames))
			}
			raw1, err := os.ReadFile(filepath.Join(root, "goldens", "s1", name+".json"))
			if err != nil {
				t.Fatalf("no S1 golden: %v", err)
			}
			var g1 s1Golden
			if err := json.Unmarshal(raw1, &g1); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "vectors", g1.Vector)
			if g1.Container == "matroska" {
				path = filepath.Join(root, "vectors", "remux", g1.Oracle.Input)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("vector missing: %v", err)
			}
			var fails []string
			bad := func(format string, a ...any) { fails = append(fails, fmt.Sprintf(format, a...)) }
			seen := map[int]bool{}
			runVectorFrames(t, data, &g1, bad, func(idx int, seq *header.SequenceHeader, fh *header.FrameHeader, fr *block.Frame) *[3]postfilter.Plane {
				for i := range g4.Frames {
					if g4.Frames[i].DecodeIndex == idx {
						seen[idx] = true
						return checkPostFilters(pf, seq, fh, fr, &g4.Frames[i], bad)
					}
				}
				return nil
			})
			for _, fg := range g4.Frames {
				if !seen[fg.DecodeIndex] {
					bad("golden frame %d was never reconstructed", fg.DecodeIndex)
				}
			}
			if pending[name] {
				deferred += len(seen)
			} else {
				checked += len(seen)
			}
			switch {
			case len(fails) > 0 && pending[name]:
				for _, f := range fails {
					t.Log("pending: " + f)
				}
			case len(fails) > 0:
				for _, f := range fails {
					t.Error(f)
				}
			case pending[name]:
				t.Errorf("listed in pending_recon.txt but it matches: remove it")
			}
		})
	}
}
