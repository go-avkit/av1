package block_test

import (
	"crypto/sha256"
	"encoding/hex"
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

type s2Planes map[string]string

type s2Frame struct {
	DecodeIndex int      `json:"decode_index"`
	BitDepth    int      `json:"bit_depth"`
	Planes      s2Planes `json:"planes"`
	Superblocks []struct {
		SbRow  int      `json:"sb_row"`
		SbCol  int      `json:"sb_col"`
		Planes s2Planes `json:"planes"`
	} `json:"superblocks"`
}

type s2Golden struct {
	Schema string    `json:"schema"`
	Vector string    `json:"vector"`
	Frames []s2Frame `json:"frames"`
	Oracle struct {
		Input string `json:"input"`
	} `json:"oracle"`
	Container string `json:"container"`
}

// planeHash hashes the w x h rectangle at (x0, y0) of a plane the way the
// goldens do: rows top to bottom, one byte per sample at 8 bits and a
// little-endian 16-bit word above.
func planeHash(pix []uint16, stride, x0, y0, w, h, bitDepth int) string {
	hs := sha256.New()
	var row []byte
	for y := y0; y < y0+h; y++ {
		row = row[:0]
		for x := x0; x < x0+w; x++ {
			v := pix[y*stride+x]
			if bitDepth == 8 {
				row = append(row, byte(v))
			} else {
				row = append(row, byte(v), byte(v>>8))
			}
		}
		hs.Write(row)
	}
	return hex.EncodeToString(hs.Sum(nil))
}

var planeNames = [3]string{"y", "u", "v"}

// checkIntraFrame compares the plane and superblock hashes of one frame with
// its golden.
func checkIntraFrame(seq *header.SequenceHeader, fh *header.FrameHeader, f *block.Frame, g *s2Frame, bad func(string, ...any)) {
	nplanes := seq.Color.NumPlanes
	if nplanes != len(g.Planes) {
		bad("frame %d: %d planes, golden has %d", g.DecodeIndex, nplanes, len(g.Planes))
		return
	}
	bd := seq.Color.BitDepth
	if bd != g.BitDepth {
		bad("frame %d: bit depth %d, golden %d", g.DecodeIndex, bd, g.BitDepth)
		return
	}
	for p := 0; p < nplanes; p++ {
		pix, stride, _, _ := f.Plane(p)
		w, h := fh.FrameWidth, fh.FrameHeight
		if p > 0 {
			sx, sy := int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
			w, h = (w+sx)>>sx, (h+sy)>>sy
		}
		want, ok := g.Planes[planeNames[p]]
		if !ok {
			bad("frame %d: golden has no plane %s", g.DecodeIndex, planeNames[p])
			continue
		}
		if got := planeHash(pix, stride, 0, 0, w, h, bd); got != want {
			msg := fmt.Sprintf("frame %d plane %s: hash %s, golden %s", g.DecodeIndex, planeNames[p], got[:16], want[:16])
			sbSize := 64
			if seq.Use128x128Superblock {
				sbSize = 128
			}
			for _, sb := range g.Superblocks {
				sw, sh, sx, sy := sbSize, sbSize, 0, 0
				if p > 0 {
					sx, sy = int(seq.Color.SubsamplingX), int(seq.Color.SubsamplingY)
					sw, sh = sbSize>>sx, sbSize>>sy
				}
				x0, y0 := sb.SbCol*sw, sb.SbRow*sh
				cw, ch := min(sw, w-x0), min(sh, h-y0)
				if cw <= 0 || ch <= 0 {
					continue
				}
				if gs := planeHash(pix, stride, x0, y0, cw, ch, bd)[:16]; gs != sb.Planes[planeNames[p]] {
					msg += fmt.Sprintf("; first bad superblock row %d col %d", sb.SbRow, sb.SbCol)
					break
				}
			}
			bad("%s", msg)
		}
	}
}

// pendingRecon lists the vectors whose reconstruction needs a process this
// package does not have yet. It only shrinks: a listed vector that matches
// fails the test.
func pendingRecon() map[string]bool {
	raw, err := os.ReadFile(filepath.Join("testdata", "pending_recon.txt"))
	if err != nil {
		return map[string]bool{}
	}
	m := map[string]bool{}
	for _, l := range strings.Split(string(raw), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			m[l] = true
		}
	}
	return m
}

// TestIntraReconGoldens decodes every vector of goldens/s2 and compares each
// key and intra-only frame, after reconstruction and before the loop filters,
// with the golden hashes.
func TestIntraReconGoldens(t *testing.T) {
	root := cleanroomDir()
	files, err := filepath.Glob(filepath.Join(root, "goldens", "s2", "*.json"))
	if err != nil || len(files) != 242 {
		t.Fatalf("expected 242 goldens in %s/goldens/s2, found %d (err %v)", root, len(files), err)
	}
	pending := pendingRecon()
	checked, deferred := 0, 0
	defer func() {
		t.Logf("%d intra frames compared, %d pending", checked, deferred)
		if checked+deferred != 283 || checked < 281 {
			t.Errorf("%d frames compared and %d pending, the goldens hold 283", checked, deferred)
		}
	}()
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var g2 s2Golden
			if err := json.Unmarshal(raw, &g2); err != nil {
				t.Fatal(err)
			}
			if g2.Schema != "go-avkit/av1-cleanroom/s2/v1" || len(g2.Frames) == 0 {
				t.Fatalf("bad golden: schema %q, %d frames", g2.Schema, len(g2.Frames))
			}
			// The frame list and the CDF chain come from the S1 golden of the
			// same vector.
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
				for i := range g2.Frames {
					if g2.Frames[i].DecodeIndex == idx {
						seen[idx] = true
						checkIntraFrame(seq, fh, fr, &g2.Frames[i], bad)
					}
				}
				return nil
			})
			for _, fg := range g2.Frames {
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
