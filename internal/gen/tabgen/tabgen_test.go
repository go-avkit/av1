package tabgen

import (
	"reflect"
	"strings"
	"testing"
	"time"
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

// within fails the test, instead of hanging it, when f does not return.
func within(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("did not return")
	}
}

func TestExtractNestedRefusals(t *testing.T) {
	within(t, func() {
		if _, err := Extract(Lines("  A[2][2] = { {1 2, 3}, {4, 5} }"), "A"); err == nil {
			t.Error("two elements without a comma accepted in a nested row")
		}
	})
	within(t, func() {
		if _, err := Extract(Lines("  A[2][2] = { {1, 2}, {3, 4} }"), "A"); err != nil {
			t.Error(err)
		}
	})
}

func TestExtractBoundsUnterminated(t *testing.T) {
	// A declaration whose braces never close is refused after the line bound,
	// with the bound's own message.
	src := "  A[2] = { 1,\n" + strings.Repeat("2,\n", 3100)
	_, err := Extract(Lines(src), "A")
	if err == nil || !strings.Contains(err.Error(), "unterminated") {
		t.Fatalf("got %v", err)
	}
}

func TestFixMustMatchExactlyOnce(t *testing.T) {
	src := "  A[3] = { 1 2, 3 }"
	if _, err := Extract(Lines(src), "A", Fix{Old: `1 2`, New: `1, 2`}); err != nil {
		t.Fatalf("a fix matching once: %v", err)
	}
	if _, err := Extract(Lines(src), "A", Fix{Old: `9 9`, New: `9, 9`}); err == nil || !strings.Contains(err.Error(), "matches 0 times") {
		t.Fatalf("a fix matching never: %v", err)
	}
	if _, err := Extract(Lines("  A[4] = { 1 2, 1 2 }"), "A", Fix{Old: `1 2`, New: `1, 2`}); err == nil || !strings.Contains(err.Error(), "matches 2 times") {
		t.Fatalf("a fix matching twice: %v", err)
	}
}

func TestEmit(t *testing.T) {
	tb := &Table{Name: "Default_X_Cdf", Dims: []int{2, 2}, Elems: []string{"1", "2", "3", "4"}}
	got := Emit(tb, "uint16")
	if !strings.Contains(got, "var DefaultXCdf = [2][2]uint16{\n{1, 2},\n{3, 4},\n}") {
		t.Fatalf("emit:\n%s", got)
	}
}
