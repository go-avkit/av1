package tabgen

import (
	"reflect"
	"strings"
	"testing"
)

const sample = `
Section: Additional tables                      Page 415 of 669
                                AV1 Bitstream & Decoding Process Specification

  Default_Demo_Cdf[ A ][ B +
     1 ] = {
    { 1, 2, // comment
      3 },
Section: Additional tables                      Page 416 of 669
                                AV1 Bitstream & Decoding Process Specification
    { 4, 5, 6 }
  }
  Other[2] = { TX_4X4, X + 5 }
`

func TestExtractShapeAndFurniture(t *testing.T) {
	lines := Lines(sample)
	tb, err := Extract(lines, "Default_Demo_Cdf")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tb.Dims, []int{2, 3}) {
		t.Fatalf("dims %v", tb.Dims)
	}
	if got := strings.Join(tb.Elems, ","); got != "1,2,3,4,5,6" {
		t.Fatalf("elems %s", got)
	}
	o, err := Extract(lines, "Other")
	if err != nil {
		t.Fatal(err)
	}
	if o.Elems[0] != "TX_4X4" || o.Elems[1] != "X + 5" {
		t.Fatalf("elems %v", o.Elems)
	}
}

func TestExtractRefusals(t *testing.T) {
	if _, err := Extract(Lines("  A[2] = { 1, 2"), "A"); err == nil {
		t.Fatal("unterminated table accepted")
	}
	if _, err := Extract(Lines("  A[2] = { {1}, {1,2} }"), "A"); err == nil {
		t.Fatal("ragged table accepted")
	}
	if _, err := Extract(Lines("  A[2] = { {1}, 2 }"), "A"); err == nil {
		t.Fatal("mixed table accepted")
	}
	if _, err := Extract(Lines("nothing"), "A"); err == nil {
		t.Fatal("missing table accepted")
	}
}

func TestEmit(t *testing.T) {
	tb := &Table{Name: "Default_X_Cdf", Dims: []int{2, 2}, Elems: []string{"1", "2", "3", "4"}}
	got := Emit(tb, "uint16")
	if !strings.Contains(got, "var DefaultXCdf = [2][2]uint16{\n{1, 2},\n{3, 4},\n}") {
		t.Fatalf("emit:\n%s", got)
	}
}
