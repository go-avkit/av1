package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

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

func scratch(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "recon"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRunReproducesCommittedTables(t *testing.T) {
	root := scratch(t)
	if err := run(specPath(t), root, io.Discard); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "recon", "tables_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../../recon/tables_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Error("recon/tables_gen.go differs from the generator output")
	}
}

func TestRealMain(t *testing.T) {
	var e bytes.Buffer
	if got := realMain(nil, &e); got != 2 || e.Len() == 0 {
		t.Errorf("no args: %d %q", got, e.String())
	}
	e.Reset()
	if got := realMain([]string{filepath.Join(t.TempDir(), "absent"), t.TempDir()}, &e); got != 1 || e.Len() == 0 {
		t.Errorf("absent spec: %d %q", got, e.String())
	}
	if got := realMain([]string{specPath(t), scratch(t)}, &e); got != 0 {
		t.Errorf("good run: %d", got)
	}
}

func TestRunRefusals(t *testing.T) {
	if err := run(filepath.Join(t.TempDir(), "absent.txt"), scratch(t), io.Discard); err == nil {
		t.Error("missing specification accepted")
	}
	spec := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(spec, []byte("nothing here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(spec, scratch(t), io.Discard); err == nil {
		t.Error("specification without tables accepted")
	}
	if err := run(filepath.Join(t.TempDir(), "absent.txt"), scratch(t), io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing spec: %v", err)
	}
	// a table that does not format is refused, a missing one too
	lines := []string{"  Cos128_Lookup[ 2 ] = { 1, 2 }"}
	if _, err := render(lines, []group{{"int32 {", "Cos128_Lookup"}}); err == nil {
		t.Error("malformed element type accepted")
	}
	if _, err := render(lines, []group{{"int32", "Cos128_Lookup Nope"}}); err == nil {
		t.Error("absent table accepted")
	}
	if _, err := render(lines, []group{{"int32", "Cos128_Lookup"}}); err != nil {
		t.Errorf("good table refused: %v", err)
	}
	// a root without recon/ cannot be written
	if err := run(specPath(t), t.TempDir(), io.Discard); err == nil {
		t.Error("unwritable root accepted")
	}
}
