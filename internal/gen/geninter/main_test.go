package main

import (
	"bytes"
	"os"
	"path/filepath"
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

func TestRun(t *testing.T) {
	old := tables
	defer func() { tables = old }()
	tables = []group{{"uint8", "Obmc_Mask_2"}}
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.txt")
	if err := os.WriteFile(spec, []byte(specFragment), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "root")
	if err := os.MkdirAll(filepath.Join(root, "recon"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := run(spec, root); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "recon", "inter_tables_gen.go"))
	if err != nil || !strings.Contains(string(got), "ObmcMask2") {
		t.Errorf("generated file: %v %q", err, got)
	}
	if err := run(spec, filepath.Join(dir, "absent")); err == nil {
		t.Error("an unwritable destination must fail")
	}
	tables = nil
	if err := run(filepath.Join(dir, "absent.txt"), root); err == nil {
		t.Error("an unreadable spec must fail even with nothing to extract")
	}
	tables = []group{{"uint8", "Missing_Table"}}
	if err := run(spec, root); err == nil {
		t.Error("a missing table must fail")
	}
	var e bytes.Buffer
	if realMain([]string{"a", "b", "c"}, &e) != 2 {
		t.Error("three arguments must be a usage error")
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
