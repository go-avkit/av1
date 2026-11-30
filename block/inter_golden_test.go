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

// TestInterReconGoldens decodes every vector of goldens/s5 (intra and inter
// frames) and compares each frame at every stage, and the outputs, with the
// golden hashes. Inter frames predict from the pictures the earlier frames
// left, so one wrong frame shows in the ones after it. A missing golden fails
// the test. CI skips it: the clean-room files are not in this repository.
func TestInterReconGoldens(t *testing.T) {
	root := cleanroomDir()
	files, err := filepath.Glob(filepath.Join(root, "goldens", "s5", "*.json"))
	if err != nil || len(files) != 242 {
		t.Fatalf("expected 242 goldens in %s/goldens/s5, found %d (err %v)", root, len(files), err)
	}
	checked := 0
	defer func() {
		if checked != 633 {
			t.Errorf("%d frames compared, the goldens hold 633", checked)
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
			var g5 s4Golden
			if err := json.Unmarshal(raw, &g5); err != nil {
				t.Fatal(err)
			}
			if g5.Schema != "go-avkit/av1-cleanroom/s5/v1" || len(g5.Frames) == 0 {
				t.Fatalf("bad golden: schema %q, %d frames", g5.Schema, len(g5.Frames))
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
				for i := range g5.Frames {
					if g5.Frames[i].DecodeIndex == idx {
						seen[idx] = true
						return checkPostFilters(pf, seq, fh, fr, &g5.Frames[i], bad)
					}
				}
				return nil
			})
			for _, fg := range g5.Frames {
				if !seen[fg.DecodeIndex] {
					bad("golden frame %d was never reconstructed", fg.DecodeIndex)
				}
			}
			checked += len(seen)
			for _, f := range fails {
				t.Error(f)
			}
		})
	}
}
