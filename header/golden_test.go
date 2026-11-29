package header_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/go-avkit/av1/header"
	"github.com/go-avkit/av1/obu"
)

// cleanroomDir is the directory holding goldens/s0 (one JSON per libaom
// conformance vector, produced by dav1d 1.5.3) and vectors/. AV1_CLEANROOM
// overrides the default sibling checkout. A missing directory, golden or
// vector FAILS the test: it never skips.
func cleanroomDir() string {
	if d := os.Getenv("AV1_CLEANROOM"); d != "" {
		return d
	}
	return filepath.Join("..", "..", "go-avkit-av1-cleanroom")
}

type golden struct {
	Vector    string `json:"vector"`
	Container string `json:"container"`
	Oracle    struct {
		Input string `json:"input"`
	} `json:"oracle"`
	Counts struct {
		SequenceHeaders int `json:"sequence_headers"`
		FrameHeaders    int `json:"frame_headers"`
		ShownFrames     int `json:"shown_frames"`
		Dropped         int `json:"obus_dropped_by_operating_point"`
		Redundant       int `json:"redundant_frame_headers_skipped"`
	} `json:"counts"`
	Seq    []json.RawMessage `json:"sequence_headers"`
	Frames []json.RawMessage `json:"frame_headers"`
}

// readIVF returns the payload of each IVF frame.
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

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func ints(v []int) []int { return v }

// normalize turns a value into its decoded-JSON form (numbers as
// json.Number) so mine and the golden compare with DeepEqual.
func normalize(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return decode(t, b)
}

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func seqMap(s *header.SequenceHeader) map[string]any {
	idc := make([]int, len(s.OperatingPoints))
	lvl := make([]int, len(s.OperatingPoints))
	for i, op := range s.OperatingPoints {
		idc[i], lvl[i] = int(op.Idc), int(op.SeqLevelIdx)
	}
	return map[string]any{
		"header_bits":                     s.HeaderBits,
		"seq_profile":                     s.SeqProfile,
		"still_picture":                   b2i(s.StillPicture),
		"reduced_still_picture_header":    b2i(s.ReducedStillPictureHdr),
		"timing_info_present_flag":        b2i(s.TimingInfoPresent),
		"decoder_model_info_present_flag": b2i(s.DecoderModelInfoPresent),
		"operating_points_cnt":            len(s.OperatingPoints),
		"operating_point_idc":             idc,
		"seq_level_idx":                   lvl,
		"max_frame_width":                 s.MaxFrameWidth(),
		"max_frame_height":                s.MaxFrameHeight(),
		"frame_id_numbers_present_flag":   b2i(s.FrameIDNumbersPresent),
		"use_128x128_superblock":          b2i(s.Use128x128Superblock),
		"enable_filter_intra":             b2i(s.EnableFilterIntra),
		"enable_intra_edge_filter":        b2i(s.EnableIntraEdgeFilter),
		"enable_order_hint":               b2i(s.EnableOrderHint),
		"OrderHintBits":                   s.OrderHintBits,
		"enable_superres":                 b2i(s.EnableSuperres),
		"enable_cdef":                     b2i(s.EnableCdef),
		"enable_restoration":              b2i(s.EnableRestoration),
		"BitDepth":                        s.Color.BitDepth,
		"mono_chrome":                     b2i(s.Color.MonoChrome),
		"subsampling_x":                   s.Color.SubsamplingX,
		"subsampling_y":                   s.Color.SubsamplingY,
		"separate_uv_delta_q":             b2i(s.Color.SeparateUVDeltaQ),
		"film_grain_params_present":       b2i(s.FilmGrainParamsPresent),
	}
}

func frameMap(h *header.FrameHeader, o obu.OBU, np int) map[string]any {
	m := map[string]any{
		"obu_type":            int(o.Type),
		"header_bits":         h.HeaderBits,
		"temporal_id":         o.TemporalID,
		"spatial_id":          o.SpatialID,
		"show_existing_frame": b2i(h.ShowExistingFrame),
	}
	if h.ShowExistingFrame {
		m["frame_to_show_map_idx"] = h.FrameToShowMapIdx
		m["frame_type"] = int(h.FrameType)
		m["refresh_frame_flags"] = h.RefreshFrameFlags
		m["shown_OrderHint"] = h.OrderHint
		m["shown_UpscaledWidth"] = h.UpscaledWidth
		m["shown_FrameHeight"] = h.FrameHeight
		m["shown_RenderWidth"] = h.RenderWidth
		m["shown_RenderHeight"] = h.RenderHeight
		return m
	}
	m["frame_type"] = int(h.FrameType)
	m["show_frame"] = b2i(h.ShowFrame)
	m["showable_frame"] = b2i(h.ShowableFrame)
	m["error_resilient_mode"] = b2i(h.ErrorResilientMode)
	m["disable_cdf_update"] = b2i(h.DisableCdfUpdate)
	m["allow_screen_content_tools"] = b2i(h.AllowScreenContentTools)
	m["force_integer_mv"] = b2i(h.ForceIntegerMV)
	m["frame_size_override_flag"] = b2i(h.FrameSizeOverrideFlag)
	m["OrderHint"] = h.OrderHint
	m["primary_ref_frame"] = h.PrimaryRefFrame
	m["refresh_frame_flags"] = h.RefreshFrameFlags
	m["FrameWidth"] = h.FrameWidth
	m["FrameHeight"] = h.FrameHeight
	m["UpscaledWidth"] = h.UpscaledWidth
	m["use_superres"] = b2i(h.UseSuperres)
	m["SuperresDenom"] = h.SuperresDenom
	m["render_and_frame_size_different"] = b2i(h.RenderAndFrameSizeDifferent)
	m["RenderWidth"] = h.RenderWidth
	m["RenderHeight"] = h.RenderHeight
	m["allow_intrabc"] = b2i(h.AllowIntrabc)
	m["disable_frame_end_update_cdf"] = b2i(h.DisableFrameEndUpdateCdf)
	m["ref_frame_idx"] = h.RefFrameIdx
	m["allow_high_precision_mv"] = b2i(h.AllowHighPrecisionMV)
	m["interpolation_filter"] = h.InterpolationFilter
	m["is_motion_mode_switchable"] = b2i(h.IsMotionModeSwitchable)
	m["use_ref_frame_mvs"] = b2i(h.UseRefFrameMvs)
	t := &h.Tile
	m["uniform_tile_spacing_flag"] = b2i(t.Uniform)
	m["TileCols"], m["TileRows"] = t.Cols, t.Rows
	m["TileColsLog2"], m["TileRowsLog2"] = t.ColsLog2, t.RowsLog2
	m["MiColStarts"], m["MiRowStarts"] = ints(t.MiColStarts), ints(t.MiRowStarts)
	m["context_update_tile_id"] = t.ContextUpdateTileID
	m["TileSizeBytes"] = nil // golden: null when not coded (single tile)
	if t.Cols*t.Rows > 1 {
		m["TileSizeBytes"] = t.TileSizeBytes
	}
	q := &h.Quant
	m["base_q_idx"] = q.BaseQIdx
	m["DeltaQYDc"], m["DeltaQUDc"], m["DeltaQUAc"] = q.DeltaQYDc, q.DeltaQUDc, q.DeltaQUAc
	m["DeltaQVDc"], m["DeltaQVAc"] = q.DeltaQVDc, q.DeltaQVAc
	m["using_qmatrix"] = b2i(q.UsingQMatrix)
	m["qm_y"], m["qm_u"], m["qm_v"] = nil, nil, nil // null when not using_qmatrix
	if q.UsingQMatrix {
		m["qm_y"], m["qm_u"], m["qm_v"] = q.QMY, q.QMU, q.QMV
	}
	m["segmentation_enabled"] = b2i(h.Seg.Enabled)
	m["delta_q_present"], m["delta_q_res"] = b2i(h.DeltaQ.Present), h.DeltaQ.Res
	m["delta_lf_present"], m["delta_lf_res"] = b2i(h.DeltaLF.Present), h.DeltaLF.Res
	m["delta_lf_multi"] = b2i(h.DeltaLF.Multi)
	m["CodedLossless"] = b2i(h.CodedLossless)
	m["loop_filter_level"] = h.LF.Level
	m["loop_filter_sharpness"] = h.LF.Sharpness
	m["loop_filter_delta_enabled"] = b2i(h.LF.DeltaEnabled)
	m["loop_filter_delta_update"] = b2i(h.LF.DeltaUpdate)
	if h.CodedLossless || h.AllowIntrabc { // golden: null when not coded
		m["loop_filter_sharpness"], m["loop_filter_delta_enabled"], m["loop_filter_delta_update"] = nil, nil, nil
	}
	m["loop_filter_ref_deltas"] = h.LF.RefDeltas
	m["loop_filter_mode_deltas"] = h.LF.ModeDeltas
	c := &h.Cdef
	n := 1 << uint(c.Bits)
	m["CdefDamping"], m["cdef_bits"] = c.Damping, c.Bits
	m["cdef_y_pri_strength"], m["cdef_y_sec_strength"] = c.YPriStrength[:n], c.YSecStrength[:n]
	m["cdef_uv_pri_strength"], m["cdef_uv_sec_strength"] = c.UVPriStrength[:n], c.UVSecStrength[:n]
	// The golden lists NumPlanes entries (1 for monochrome).
	lrType := make([]int, np)
	for i := range lrType {
		lrType[i] = int(h.Lr.Type[i])
	}
	m["FrameRestorationType"] = lrType
	m["UsesLr"] = b2i(h.Lr.UsesLr)
	m["LoopRestorationSize"] = nil
	if h.Lr.UsesLr {
		m["LoopRestorationSize"] = h.Lr.LoopRestorationSize[:np]
	}
	m["TxMode"] = h.TxMode
	m["reference_select"] = b2i(h.ReferenceSelect)
	m["skip_mode_present"] = b2i(h.SkipModePresent)
	m["allow_warped_motion"] = b2i(h.AllowWarpedMotion)
	m["reduced_tx_set"] = b2i(h.ReducedTxSet)
	m["apply_grain"] = b2i(h.FilmGrain.ApplyGrain)
	return m
}

// compareRecord checks every key the golden holds. A golden key missing from
// the mapping is itself a failure, so nothing is skipped by accident.
func compareRecord(t *testing.T, what string, want map[string]any, mine map[string]any) {
	t.Helper()
	got := normalize(t, mine).(map[string]any)
	for k, w := range want {
		switch k {
		case "kind", "tu_offset":
			continue
		}
		g, ok := got[k]
		if !ok {
			t.Errorf("%s: golden field %q is not mapped", what, k)
			continue
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: %s = %v, golden %v", what, k, g, w)
		}
	}
}

// TestHeadersLibaomVectors parses the 242 libaom conformance vectors and
// compares every sequence header and frame header with the dav1d 1.5.3
// goldens (header_bits included). Tile group bits are not logged by the
// oracle and redundant frame headers carry no bit count, so neither is
// compared. av1-1-b8-22-svc-L2T1 and -L2T2 hold two spatial layers: the
// oracle outputs all 16 frames (libaom's md5 lists the 8 of the highest
// layer), so the header lists compared here are the 16-frame ones.
func TestHeadersLibaomVectors(t *testing.T) {
	root := cleanroomDir()
	files, err := filepath.Glob(filepath.Join(root, "goldens", "s0", "*.json"))
	if err != nil || len(files) != 242 {
		t.Fatalf("expected 242 goldens in %s/goldens/s0, found %d (err %v)", root, len(files), err)
	}
	for _, f := range files {
		f := f
		name := filepath.Base(f)
		t.Run(name[:len(name)-5], func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var g golden
			if err := json.Unmarshal(raw, &g); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "vectors", g.Vector)
			if g.Container == "matroska" {
				path = filepath.Join(root, "vectors", "remux", g.Oracle.Input)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("vector missing: %v", err)
			}
			tus, err := readIVF(data)
			if err != nil {
				t.Fatal(err)
			}
			d := &header.Decoder{}
			var seqs, frames []map[string]any
			var shown, dropped int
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
						dropped++
					}
					if res.Seq != nil {
						seqs = append(seqs, seqMap(res.Seq))
					}
					if res.Frame != nil && !res.FrameCopy && o.Type != obu.TypeTileGroup {
						frames = append(frames, frameMap(res.Frame, o, d.Sequence().Color.NumPlanes))
						if res.Frame.ShowFrame || res.Frame.ShowExistingFrame {
							shown++
						}
					}
				}
			}
			if len(seqs) != len(g.Seq) || len(frames) != len(g.Frames) {
				t.Fatalf("seq %d/%d frames %d/%d (mine/golden)", len(seqs), len(g.Seq), len(frames), len(g.Frames))
			}
			if shown != g.Counts.ShownFrames {
				t.Errorf("shown frames %d, golden %d", shown, g.Counts.ShownFrames)
			}
			if dropped != g.Counts.Dropped {
				t.Errorf("dropped OBUs %d, golden %d", dropped, g.Counts.Dropped)
			}
			for i := range seqs {
				compareRecord(t, fmt.Sprintf("seq %d", i), decode(t, g.Seq[i]), seqs[i])
			}
			for i := range frames {
				compareRecord(t, fmt.Sprintf("frame %d", i), decode(t, g.Frames[i]), frames[i])
				if t.Failed() {
					break
				}
			}
		})
	}
}
