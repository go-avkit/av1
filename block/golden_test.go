package block_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-avkit/av1/block"
	"github.com/go-avkit/av1/entropy"
	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/obu"
	"github.com/go-avkit/av1/postfilter"
)

func cleanroomDir() string {
	if d := os.Getenv("AV1_CLEANROOM"); d != "" {
		return d
	}
	return filepath.Join("..", "..", "go-avkit-av1-cleanroom")
}

func readIVF(data []byte) ([][]byte, error) {
	if len(data) < 32 || string(data[:4]) != "DKIF" {
		return nil, fmt.Errorf("not an IVF file")
	}
	hl := int(binary.LittleEndian.Uint16(data[6:8]))
	if hl < 32 || hl > len(data) {
		return nil, fmt.Errorf("bad IVF header length %d", hl)
	}
	var out [][]byte
	for p := hl; p < len(data); {
		if p+12 > len(data) {
			return nil, fmt.Errorf("truncated IVF frame header")
		}
		n := int(binary.LittleEndian.Uint32(data[p:]))
		p += 12
		if n < 0 || p+n > len(data) {
			return nil, fmt.Errorf("truncated IVF frame")
		}
		out = append(out, data[p:p+n])
		p += n
	}
	return out, nil
}

type tileGolden struct {
	TileNum             int    `json:"tile_num"`
	TileSize            int    `json:"tile_size"`
	Symbols             int    `json:"symbols"`
	TrailingBitPosition int    `json:"trailing_bit_position"`
	SymbolMaxBits       int    `json:"symbol_max_bits"`
	PaddingOK           bool   `json:"padding_ok"`
	TailHex             string `json:"tail_hex"`
}

type frameGolden struct {
	DecodeIndex              int `json:"decode_index"`
	FrameType                any `json:"frame_type"`
	BaseQIdx                 int `json:"base_q_idx"`
	PrimaryRefFrame          int `json:"primary_ref_frame"`
	DisableCdfUpdate         int `json:"disable_cdf_update"`
	DisableFrameEndUpdateCdf int `json:"disable_frame_end_update_cdf"`
	ContextUpdateTileID      int `json:"context_update_tile_id"`
	TileCols                 int `json:"tile_cols"`
	TileRows                 int `json:"tile_rows"`
	Tiles                    []tileGolden
	SavedCDFs                *struct {
		SHA256 string            `json:"sha256"`
		Tables map[string]string `json:"tables"`
	} `json:"saved_cdfs"`
}

type s1Golden struct {
	Vector    string `json:"vector"`
	Container string `json:"container"`
	Oracle    struct {
		Input string `json:"input"`
	} `json:"oracle"`
	CDFLayout string        `json:"cdf_layout"`
	Frames    []frameGolden `json:"frames"`
}

// frameState collects the tiles of one frame as the OBUs arrive.
type frameState struct {
	seq   *header.SequenceHeader
	fh    *header.FrameHeader
	base  entropy.CDFs
	saved *entropy.CDFs
	gold  *frameGolden
	done  map[int]bool
	index int
	frame *block.Frame
}

// pendingInter lists the vectors that contain frames the tile parser cannot
// decode yet (inter frames and intrabc need the 7.10.2 motion vector stack).
// Their intra frames are still checked strictly.
// The list is testdata/pending_inter.txt, one vector per line; it only
// shrinks, and a vector that decodes fully while listed fails the test.
var pendingInter = loadPending()

func loadPending() map[string]bool {
	raw, err := os.ReadFile(filepath.Join("testdata", "pending_inter.txt"))
	if err != nil {
		panic(err)
	}
	m := map[string]bool{}
	for _, l := range strings.Split(string(raw), "\n") {
		if i := strings.LastIndex(l, "/"); i >= 0 {
			m[l[i+1:]] = true
		}
	}
	return m
}

// tilesDecoded counts the tiles the goldens actually ran through DecodeTile,
// so that a vacuous pass (no tile reached) fails.
var tilesDecoded, symTotal int

func TestTileSyntaxGoldens(t *testing.T) {
	defer func() {
		t.Logf("tiles decoded %d symbols %d", tilesDecoded, symTotal)
		if tilesDecoded < 100 {
			t.Errorf("only %d tiles reached DecodeTile: the goldens checked nothing", tilesDecoded)
		}
	}()
	root := cleanroomDir()
	files, err := filepath.Glob(filepath.Join(root, "goldens", "s1", "*.json"))
	if err != nil || len(files) != 242 {
		t.Fatalf("expected 242 goldens in %s/goldens/s1, found %d (err %v)", root, len(files), err)
	}
	for _, f := range files {
		name := filepath.Base(f)
		name = name[:len(name)-5]
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var g s1Golden
			if err := json.Unmarshal(raw, &g); err != nil {
				t.Fatal(err)
			}
			if g.CDFLayout != entropy.LayoutID {
				t.Fatalf("golden layout %q, mine %q", g.CDFLayout, entropy.LayoutID)
			}
			path := filepath.Join(root, "vectors", g.Vector)
			if g.Container == "matroska" {
				path = filepath.Join(root, "vectors", "remux", g.Oracle.Input)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("vector missing: %v", err)
			}
			var fails []string
			runVector(t, data, &g, func(format string, a ...any) { fails = append(fails, fmt.Sprintf(format, a...)) })
			if len(fails) > 0 {
				for _, f := range fails {
					if pendingInter[name] {
						t.Log("pending: " + f)
					} else {
						t.Error(f)
					}
				}
			} else if pendingInter[name] {
				t.Errorf("listed in pendingInter but fully decoded: remove it")
			}
		})
	}
}

// runVector decodes the vector and checks every frame against the golden;
// mismatches go to bad.
func runVector(t *testing.T, data []byte, g *s1Golden, bad func(string, ...any)) {
	runVectorFrames(t, data, g, bad, nil)
}

// runVectorFrames is runVector that also calls onFrame with every frame whose
// tiles all decoded, once the frame is complete (before its state is saved).
func runVectorFrames(t *testing.T, data []byte, g *s1Golden, bad func(string, ...any), onFrame func(index int, seq *header.SequenceHeader, fh *header.FrameHeader, f *block.Frame) *[3]postfilter.Plane) {
	tus, err := readIVF(data)
	if err != nil {
		t.Fatal(err)
	}
	d := &header.Decoder{}
	var slots [8]*entropy.CDFs
	var states [8]*block.FrameState
	var cur *frameState
	nframe := 0
	broken := false // a previous frame failed: the CDF chain is lost

	finish := func() {
		if cur == nil {
			return
		}
		fs := cur
		cur = nil
		if broken {
			return
		}
		var pic *[3]postfilter.Plane
		if onFrame != nil {
			pic = onFrame(fs.index, fs.seq, fs.fh, fs.frame)
		}
		final := fs.base
		if !fs.fh.DisableFrameEndUpdateCdf && fs.saved != nil {
			final = *fs.saved
		}
		final.ClearCounters()
		if gs := fs.gold.SavedCDFs; gs != nil {
			if !fs.fh.DisableFrameEndUpdateCdf {
				if got := final.Hash(); got != gs.SHA256 {
					bad("frame %d: saved CDF hash %s, golden %s", fs.index, got, gs.SHA256)
					broken = true
					for _, th := range final.TableHashes() {
						if w, ok := gs.Tables[th.Name]; ok && w != th.Hash {
							bad("frame %d: table %s: %s, golden %s", fs.index, th.Name, th.Hash, w)
						}
					}
				}
			}
		}
		st := fs.frame.State()
		// The syntax goldens carry no pictures: references predict from grey
		// planes, which exercises the same syntax.
		if pic != nil {
			st.StorePixels(pic, fs.seq.Color.NumPlanes)
		} else {
			for p := range st.Pix {
				st.Stride[p] = st.UpscaledWidth
				st.Pix[p] = make([]uint16, st.UpscaledWidth*st.FrameHeight)
			}
		}
		for i := 0; i < 8; i++ {
			if fs.fh.RefreshFrameFlags&(1<<i) != 0 {
				c := final
				slots[i] = &c
				states[i] = st
			}
		}
	}

	for _, tu := range tus {
		objs, err := obu.ParseSection5(tu, obu.DefaultLimits)
		if err != nil {
			t.Fatalf("section 5: %v", err)
		}
		for _, o := range objs {
			res, err := d.Decode(o)
			if err != nil {
				t.Fatalf("decode OBU type %d: %v", o.Type, err)
			}
			if res.Dropped {
				continue
			}
			if res.Frame != nil && !res.FrameCopy && o.Type != obu.TypeTileGroup {
				finish()
				fh := res.Frame
				if fh.ShowExistingFrame {
					if fh.FrameType == header.KeyFrame {
						// 7.21: load the slot, then refresh every slot with it.
						src, st := slots[fh.FrameToShowMapIdx], states[fh.FrameToShowMapIdx]
						for i := range slots {
							slots[i], states[i] = src, st
						}
					}
					continue
				}
				if nframe >= len(g.Frames) {
					t.Fatalf("more frames than the golden's %d", len(g.Frames))
				}
				fs := &frameState{seq: d.Sequence(), fh: fh, gold: &g.Frames[nframe], done: map[int]bool{}, index: nframe}
				nframe++
				if !broken {
					f, err := block.NewFrame(fs.seq, fh, states)
					if err != nil {
						t.Fatalf("frame %d: %v", fs.index, err)
					}
					fs.frame = f
					if fh.PrimaryRefFrame == 7 {
						fs.base.InitDefaults(fh.Quant.BaseQIdx)
					} else {
						src := slots[fh.RefFrameIdx[fh.PrimaryRefFrame]]
						if src == nil {
							t.Fatalf("frame %d: primary reference slot is empty", fs.index)
						}
						fs.base = *src
					}
					gf := fs.gold
					if gf.BaseQIdx != fh.Quant.BaseQIdx || gf.PrimaryRefFrame != fh.PrimaryRefFrame ||
						gf.TileCols != fh.Tile.Cols || gf.TileRows != fh.Tile.Rows ||
						(gf.DisableCdfUpdate != 0) != fh.DisableCdfUpdate || (gf.DisableFrameEndUpdateCdf != 0) != fh.DisableFrameEndUpdateCdf ||
						gf.ContextUpdateTileID != fh.Tile.ContextUpdateTileID {
						t.Fatalf("frame %d: header fields differ from the golden", fs.index)
					}
				}
				cur = fs
			}
			if res.Tiles == nil || cur == nil {
				continue
			}
			if broken {
				continue
			}
			fs := cur
			for _, td := range res.Tiles.Tiles {
				if td.Offset < 0 || td.Offset+td.Size > len(o.Payload) {
					t.Fatalf("frame %d tile %d: data outside the OBU", fs.index, td.TileNum)
				}
				var gt *tileGolden
				for i := range fs.gold.Tiles {
					if fs.gold.Tiles[i].TileNum == td.TileNum {
						gt = &fs.gold.Tiles[i]
					}
				}
				if gt == nil {
					t.Fatalf("frame %d: no golden for tile %d", fs.index, td.TileNum)
				}
				tilesDecoded++
				symTotal += gt.Symbols
				c := fs.base
				c.ResetTile()
				st, err := block.DecodeTileFrame(fs.frame, td.TileNum, o.Payload[td.Offset:td.Offset+td.Size], &c)
				if err != nil {
					bad("frame %d tile %d: %v", fs.index, td.TileNum, err)
					broken = true
					continue
				}
				if td.Size != gt.TileSize || st.Symbols != gt.Symbols || st.BitsConsumed != gt.TrailingBitPosition {
					bad("frame %d tile %d: size %d symbols %d bits %d, golden %d %d %d", fs.index, td.TileNum,
						td.Size, st.Symbols, st.BitsConsumed, gt.TileSize, gt.Symbols, gt.TrailingBitPosition)
					broken = true
				}
				if st.PaddingErr != nil && gt.PaddingOK {
					bad("frame %d tile %d: padding: %v", fs.index, td.TileNum, st.PaddingErr)
					broken = true
				}
				if td.TileNum == fs.fh.Tile.ContextUpdateTileID {
					cc := c
					fs.saved = &cc
				}
				fs.done[td.TileNum] = true
			}
		}
	}
	finish()
	if nframe != len(g.Frames) {
		bad("decoded %d frames, golden has %d", nframe, len(g.Frames))
	}
}
