package main

import (
	"fmt"
	"strings"

	"github.com/go-avkit/av1/internal/gen/tabgen"
)

// field describes one member of the entropy.CDFs struct.
type field struct {
	def    string // default table, e.g. Default_Skip_Cdf
	prefix []int  // replicated leading dimensions (MV contexts, components)
	coeff  bool   // the default table has a leading COEFF_CDF_Q_CTXS dimension
}

// goField is Default_Y_Mode_Cdf -> YMode.
func goField(def string) string {
	s := strings.TrimSuffix(strings.TrimPrefix(def, "Default_"), "_Cdf")
	return tabgen.GoName(s)
}

var (
	// nonCoeff lists the arrays of init_non_coeff_cdfs, in the order of the
	// specification (L8790 onward), plus the intra-frame y mode table which
	// the specification resets per tile and never saves.
	nonCoeff = []field{
		{def: "Default_Intra_Frame_Y_Mode_Cdf"},
		{def: "Default_Y_Mode_Cdf"},
		{def: "Default_Uv_Mode_Cfl_Not_Allowed_Cdf"},
		{def: "Default_Uv_Mode_Cfl_Allowed_Cdf"},
		{def: "Default_Angle_Delta_Cdf"},
		{def: "Default_Intrabc_Cdf"},
		{def: "Default_Partition_W8_Cdf"},
		{def: "Default_Partition_W16_Cdf"},
		{def: "Default_Partition_W32_Cdf"},
		{def: "Default_Partition_W64_Cdf"},
		{def: "Default_Partition_W128_Cdf"},
		{def: "Default_Segment_Id_Cdf"},
		{def: "Default_Segment_Id_Predicted_Cdf"},
		{def: "Default_Tx_8x8_Cdf"},
		{def: "Default_Tx_16x16_Cdf"},
		{def: "Default_Tx_32x32_Cdf"},
		{def: "Default_Tx_64x64_Cdf"},
		{def: "Default_Txfm_Split_Cdf"},
		{def: "Default_Filter_Intra_Mode_Cdf"},
		{def: "Default_Filter_Intra_Cdf"},
		{def: "Default_Interp_Filter_Cdf"},
		{def: "Default_Motion_Mode_Cdf"},
		{def: "Default_New_Mv_Cdf"},
		{def: "Default_Zero_Mv_Cdf"},
		{def: "Default_Ref_Mv_Cdf"},
		{def: "Default_Compound_Mode_Cdf"},
		{def: "Default_Drl_Mode_Cdf"},
		{def: "Default_Is_Inter_Cdf"},
		{def: "Default_Comp_Mode_Cdf"},
		{def: "Default_Skip_Mode_Cdf"},
		{def: "Default_Skip_Cdf"},
		{def: "Default_Comp_Ref_Cdf"},
		{def: "Default_Comp_Bwd_Ref_Cdf"},
		{def: "Default_Single_Ref_Cdf"},
		{def: "Default_Mv_Joint_Cdf", prefix: []int{2}},
		{def: "Default_Mv_Class_Cdf", prefix: []int{2}},
		{def: "Default_Mv_Class0_Bit_Cdf", prefix: []int{2, 2}},
		{def: "Default_Mv_Fr_Cdf", prefix: []int{2}},
		{def: "Default_Mv_Class0_Fr_Cdf", prefix: []int{2}},
		{def: "Default_Mv_Class0_Hp_Cdf", prefix: []int{2, 2}},
		{def: "Default_Mv_Sign_Cdf", prefix: []int{2, 2}},
		{def: "Default_Mv_Bit_Cdf", prefix: []int{2, 2}},
		{def: "Default_Mv_Hp_Cdf", prefix: []int{2, 2}},
		{def: "Default_Palette_Y_Mode_Cdf"},
		{def: "Default_Palette_Uv_Mode_Cdf"},
		{def: "Default_Palette_Y_Size_Cdf"},
		{def: "Default_Palette_Uv_Size_Cdf"},
		{def: "Default_Palette_Size_2_Y_Color_Cdf"},
		{def: "Default_Palette_Size_2_Uv_Color_Cdf"},
		{def: "Default_Palette_Size_3_Y_Color_Cdf"},
		{def: "Default_Palette_Size_3_Uv_Color_Cdf"},
		{def: "Default_Palette_Size_4_Y_Color_Cdf"},
		{def: "Default_Palette_Size_4_Uv_Color_Cdf"},
		{def: "Default_Palette_Size_5_Y_Color_Cdf"},
		{def: "Default_Palette_Size_5_Uv_Color_Cdf"},
		{def: "Default_Palette_Size_6_Y_Color_Cdf"},
		{def: "Default_Palette_Size_6_Uv_Color_Cdf"},
		{def: "Default_Palette_Size_7_Y_Color_Cdf"},
		{def: "Default_Palette_Size_7_Uv_Color_Cdf"},
		{def: "Default_Palette_Size_8_Y_Color_Cdf"},
		{def: "Default_Palette_Size_8_Uv_Color_Cdf"},
		{def: "Default_Delta_Q_Cdf"},
		{def: "Default_Delta_Lf_Cdf"},
		{def: "Default_Intra_Tx_Type_Set1_Cdf"},
		{def: "Default_Intra_Tx_Type_Set2_Cdf"},
		{def: "Default_Inter_Tx_Type_Set1_Cdf"},
		{def: "Default_Inter_Tx_Type_Set2_Cdf"},
		{def: "Default_Inter_Tx_Type_Set3_Cdf"},
		{def: "Default_Use_Obmc_Cdf"},
		{def: "Default_Inter_Intra_Cdf"},
		{def: "Default_Comp_Ref_Type_Cdf"},
		{def: "Default_Cfl_Sign_Cdf"},
		{def: "Default_Uni_Comp_Ref_Cdf"},
		{def: "Default_Wedge_Inter_Intra_Cdf"},
		{def: "Default_Comp_Group_Idx_Cdf"},
		{def: "Default_Compound_Idx_Cdf"},
		{def: "Default_Compound_Type_Cdf"},
		{def: "Default_Inter_Intra_Mode_Cdf"},
		{def: "Default_Wedge_Index_Cdf"},
		{def: "Default_Cfl_Alpha_Cdf"},
		{def: "Default_Use_Wiener_Cdf"},
		{def: "Default_Use_Sgrproj_Cdf"},
		{def: "Default_Restoration_Type_Cdf"},
	}
	// deltaLFMulti is DeltaLFMultiCdf[i], a copy of Default_Delta_Lf_Cdf for
	// i = 0..FRAME_LF_COUNT-1.
	deltaLFMulti = field{def: "Default_Delta_Lf_Cdf", prefix: []int{4}}
	coeffFields  = []field{
		{def: "Default_Txb_Skip_Cdf", coeff: true},
		{def: "Default_Eob_Pt_16_Cdf", coeff: true},
		{def: "Default_Eob_Pt_32_Cdf", coeff: true},
		{def: "Default_Eob_Pt_64_Cdf", coeff: true},
		{def: "Default_Eob_Pt_128_Cdf", coeff: true},
		{def: "Default_Eob_Pt_256_Cdf", coeff: true},
		{def: "Default_Eob_Pt_512_Cdf", coeff: true},
		{def: "Default_Eob_Pt_1024_Cdf", coeff: true},
		{def: "Default_Eob_Extra_Cdf", coeff: true},
		{def: "Default_Dc_Sign_Cdf", coeff: true},
		{def: "Default_Coeff_Base_Eob_Cdf", coeff: true},
		{def: "Default_Coeff_Base_Cdf", coeff: true},
		{def: "Default_Coeff_Br_Cdf", coeff: true},
	}
)

func dimsType(dims []int) string {
	var s string
	for _, d := range dims {
		s += fmt.Sprintf("[%d]", d)
	}
	return s + "uint16"
}

// emitCDFs writes the CDFs struct, its initialisers and its visitor.
func emitCDFs(tabs map[string]*tabgen.Table) (string, error) {
	var typ, initNC, initC, visit strings.Builder
	typ.WriteString("// CDFs holds every adaptive CDF of a frame context, in the orientation of\n" +
		"// the specification: cumulative values, 32768 terminal, adaptation counter last.\n" +
		"type CDFs struct {\n")
	add := func(name string, f field, dims []int) {
		full := append(append([]int{}, f.prefix...), dims...)
		fmt.Fprintf(&typ, "\t%s %s\n", name, dimsType(full))
		// visitor: nested loops over every dimension but the last
		idx := "c." + name
		var closers int
		for i := 0; i < len(full)-1; i++ {
			v := fmt.Sprintf("i%d", i)
			fmt.Fprintf(&visit, "for %s := range %s {\n", v, idx)
			idx += "[" + v + "]"
			closers++
		}
		fmt.Fprintf(&visit, "f(%q, %s[:])\n", name, idx)
		visit.WriteString(strings.Repeat("}\n", closers))
	}
	assign := func(b *strings.Builder, name string, f field, src string) {
		idx := "c." + name
		for i := range f.prefix {
			v := fmt.Sprintf("p%d", i)
			fmt.Fprintf(b, "for %s := range %s {\n", v, idx)
			idx += "[" + v + "]"
		}
		fmt.Fprintf(b, "%s = %s\n", idx, src)
		b.WriteString(strings.Repeat("}\n", len(f.prefix)))
	}
	all := append(append([]field{}, nonCoeff...), deltaLFMulti)
	for i, f := range all {
		t, ok := tabs[f.def]
		if !ok {
			return "", fmt.Errorf("table %s was not extracted", f.def)
		}
		name := goField(f.def)
		if i == len(all)-1 {
			name = "DeltaLFMulti"
		}
		add(name, f, t.Dims)
		assign(&initNC, name, f, tabgen.GoName(f.def))
	}
	for _, f := range coeffFields {
		t, ok := tabs[f.def]
		if !ok {
			return "", fmt.Errorf("table %s was not extracted", f.def)
		}
		name := goField(f.def)
		add(name, f, t.Dims[1:])
		assign(&initC, name, f, tabgen.GoName(f.def)+"[idx]")
	}
	typ.WriteString("}\n\n")
	var out strings.Builder
	out.WriteString(typ.String())
	out.WriteString("// InitNonCoeff is init_non_coeff_cdfs.\nfunc (c *CDFs) InitNonCoeff() {\n" + initNC.String() + "}\n\n")
	out.WriteString("// initCoeff is init_coeff_cdfs for the table set idx (0..3).\nfunc (c *CDFs) initCoeff(idx int) {\n" + initC.String() + "}\n\n")
	out.WriteString("// Each calls f on every CDF array, name first. The slice includes the\n// terminal 32768 and the counter.\nfunc (c *CDFs) Each(f func(name string, cdf []uint16)) {\n" + visit.String() + "}\n")
	return out.String(), nil
}
