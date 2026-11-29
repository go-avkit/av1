package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/go-avkit/av1/internal/gen/tabgen"
)

const specFragment = `
  Obmc_Mask_2[2] = { 45, 64 }
  Div_Lut[DIV_LUT_NUM] = {
     16384, 16320,
  }
`

func TestRender(t *testing.T) {
	src, err := render(tabgen.Lines(specFragment), []group{{"uint8", "Obmc_Mask_2"}, {"int32", "Div_Lut"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"var ObmcMask2 = [2]uint8{45, 64}", "var DivLut = [2]int32{16384, 16320}"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
	if _, err := render(tabgen.Lines(specFragment), []group{{"uint8", "Missing_Table"}}); err == nil {
		t.Error("a missing table must be an error")
	}
}

func TestRealMain(t *testing.T) {
	var e bytes.Buffer
	if realMain(nil, &e) != 2 || !strings.Contains(e.String(), "usage") {
		t.Errorf("no arguments: %q", e.String())
	}
	e.Reset()
	if realMain([]string{"/nonexistent/spec.txt", t.TempDir()}, &e) != 1 {
		t.Error("an unreadable spec must fail")
	}
}
