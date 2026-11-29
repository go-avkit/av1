package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-avkit/av1/internal/gen/tabgen"
)

// specPath is the specification text, which is not part of the repository.
func specPath(t *testing.T) string {
	t.Helper()
	p := os.Getenv("AV1_SPEC")
	if p == "" {
		p = "../../../../go-avkit-av1-design/ref/av1-spec.txt"
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("specification text not available: %v", err)
	}
	return p
}

func scratchRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"entropy", "block"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRunReproducesCommittedTables(t *testing.T) {
	root := scratchRoot(t)
	if err := run(specPath(t), root, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"entropy/cdf_tables_gen.go", "block/tables_gen.go"} {
		got, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("../../..", f))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s differs from the committed generated file", f)
		}
	}
}

func TestRunRefusals(t *testing.T) {
	if err := run(filepath.Join(t.TempDir(), "absent.txt"), scratchRoot(t), io.Discard); err == nil {
		t.Error("missing specification accepted")
	}
	spec := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(spec, []byte("nothing here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(spec, scratchRoot(t), io.Discard); err == nil {
		t.Error("specification without tables accepted")
	}

	text, err := os.ReadFile(specPath(t))
	if err != nil {
		t.Fatal(err)
	}
	// A specification missing one table of each kind is refused.
	for _, name := range []string{scanNames[0], intNames[0]} {
		broken := filepath.Join(t.TempDir(), "broken.txt")
		if err := os.WriteFile(broken, []byte(strings.ReplaceAll(string(text), name+"[", "Zz"+name+"[")), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := run(broken, scratchRoot(t), io.Discard); err == nil {
			t.Errorf("specification without %s accepted", name)
		}
	}
	// An unwritable destination is refused.
	if err := run(specPath(t), t.TempDir(), io.Discard); err == nil {
		t.Error("missing output directory accepted")
	}
}

func TestRunErrorsAreTheirOwn(t *testing.T) {
	// A missing specification is reported as such, not as a table that is
	// absent from empty text.
	err := run(filepath.Join(t.TempDir(), "absent.txt"), scratchRoot(t), io.Discard)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing spec: %v", err)
	}
	// An unwritable entropy file is reported although the block file could be
	// written.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := run(specPath(t), root, io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no entropy directory: %v", err)
	}
	// A CDF name list that lacks a coefficient table is reported by run.
	saved := cdfNames
	defer func() { cdfNames = saved }()
	cdfNames = cdfNames[:len(cdfNames)-1]
	if err := run(specPath(t), scratchRoot(t), io.Discard); err == nil {
		t.Error("incomplete CDF name list accepted")
	}
}

func TestWriteRefusesInvalidGo(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.go")
	if err := write(p, "this is not go"); err == nil {
		t.Fatal("invalid source written")
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("a file was left behind")
	}
}

func TestEmitCDFsNeedsEveryTable(t *testing.T) {
	if _, err := emitCDFs(map[string]*tabgen.Table{}); err == nil {
		t.Error("missing non-coefficient table accepted")
	}
	tabs := map[string]*tabgen.Table{}
	for _, f := range append(append([]field{}, nonCoeff...), deltaLFMulti) {
		tabs[f.def] = &tabgen.Table{Name: f.def, Dims: []int{2, 3}}
	}
	if _, err := emitCDFs(tabs); err == nil {
		t.Error("missing coefficient table accepted")
	}
}
