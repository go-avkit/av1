package entropy

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

const genMD = "testdata/S1-cdf-tables.generated.md"

// mdRows returns the cells of the table rows of the generated spec file whose
// section heading starts with section.
func mdRows(t *testing.T, section string) [][]string {
	t.Helper()
	f, err := os.Open(genMD)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows [][]string
	in := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "## ") {
			in = strings.HasPrefix(l, "## "+section)
			continue
		}
		if !in || !strings.HasPrefix(l, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(l, "| "), " | ")
		if _, err := strconv.Atoi(cells[0]); err != nil {
			continue // header
		}
		rows = append(rows, cells)
	}
	return rows
}

// TestDefaultTableChecksums checks every Default_*_Cdf table against section 2
// of S1-cdf-tables.md: count of numbers, well-formed CDFs, and the SHA-256
// of the numbers as little-endian uint16.
func TestDefaultTableChecksums(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "cdf_tables_gen.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	nums := map[string][]uint16{}
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, s := range gd.Specs {
			vs := s.(*ast.ValueSpec)
			name := vs.Names[0].Name
			if !strings.HasPrefix(name, "Default") {
				continue
			}
			var flat []uint16
			// only the elements, not the array lengths in the type
			var rec func(e ast.Expr)
			rec = func(e ast.Expr) {
				switch e := e.(type) {
				case *ast.CompositeLit:
					for _, x := range e.Elts {
						rec(x)
					}
				case *ast.BinaryExpr: // transcribed products such as 128 * 128
					if e.Op != token.MUL {
						t.Fatalf("%s: operator %v", name, e.Op)
					}
					x, _ := strconv.Atoi(e.X.(*ast.BasicLit).Value)
					y, _ := strconv.Atoi(e.Y.(*ast.BasicLit).Value)
					flat = append(flat, uint16(x*y))
				case *ast.BasicLit:
					v, err := strconv.ParseUint(e.Value, 0, 16)
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					flat = append(flat, uint16(v))
				default:
					t.Fatalf("%s: unexpected %T", name, e)
				}
			}
			rec(vs.Values[0])
			nums[strings.ToLower(name)] = flat
		}
	}
	rows := mdRows(t, "Default tables")
	if len(rows) != 96 {
		t.Fatalf("%d rows in the spec file, want 96", len(rows))
	}
	totalNumbers, totalCDFs := 0, 0
	for _, r := range rows {
		name := r[1]
		flat, ok := nums[strings.ToLower(strings.ReplaceAll(name, "_", ""))]
		if !ok {
			t.Errorf("%s: no Go table", name)
			continue
		}
		n, _ := strconv.Atoi(r[3])
		cdfs, _ := strconv.Atoi(r[4])
		want, _ := strconv.Atoi(r[5])
		if len(flat) != want || cdfs*(n+1) != want {
			t.Errorf("%s: %d numbers, want %d", name, len(flat), want)
			continue
		}
		totalNumbers += len(flat)
		totalCDFs += cdfs
		for i := 0; i < len(flat); i += n + 1 {
			cdf := flat[i : i+n+1]
			if cdf[n-1] != 32768 || cdf[n] != 0 {
				t.Errorf("%s: CDF %d has a bad terminal", name, i/(n+1))
			}
			for j := 1; j < n; j++ {
				if cdf[j] < cdf[j-1] {
					t.Errorf("%s: CDF %d not monotone", name, i/(n+1))
				}
			}
		}
		b := make([]byte, 0, 2*len(flat))
		for _, v := range flat {
			b = binary.LittleEndian.AppendUint16(b, v)
		}
		s := sha256.Sum256(b)
		if got, want := hex.EncodeToString(s[:]), strings.Trim(r[6], "`"); got != want {
			t.Errorf("%s: sha256 %s, want %s", name, got, want)
		}
	}
	if totalNumbers != 19677 || totalCDFs != 4011 {
		t.Errorf("totals %d numbers %d CDFs, want 19677 and 4011", totalNumbers, totalCDFs)
	}
}

// TestLayoutAgainstSpec checks the saved-state layout: the order of the 96
// tables, the symbol count of each, and how many of its CDFs are hashed.
func TestLayoutAgainstSpec(t *testing.T) {
	rows := mdRows(t, "Saved-state layout")
	if len(rows) != 96 || len(layoutNames) != 96 {
		t.Fatalf("%d spec rows, %d layout names, want 96", len(rows), len(layoutNames))
	}
	var c CDFs
	c.InitDefaults(100)
	got := c.TableHashes()
	for i, r := range rows {
		if got[i].Name != r[1] {
			t.Errorf("table %d is %s, want %s", i+1, got[i].Name, r[1])
		}
		var hashedN, total int
		if _, err := fmtSscanf(r[5], &hashedN, &total); err != nil {
			t.Fatalf("row %d: %q", i+1, r[5])
		}
		if got[i].CDFs != hashedN {
			t.Errorf("%s: %d CDFs hashed, spec says %d of %d", r[1], got[i].CDFs, hashedN, total)
		}
	}
}

func fmtSscanf(s string, a, b *int) (int, error) {
	f := strings.Fields(s)
	if len(f) != 3 || f[1] != "of" {
		return 0, os.ErrInvalid
	}
	x, err := strconv.Atoi(f[0])
	if err != nil {
		return 0, err
	}
	y, err := strconv.Atoi(f[2])
	if err != nil {
		return 0, err
	}
	*a, *b = x, y
	return 2, nil
}

// TestInitialStateHashes reproduces the four self-check hashes of section 4.
func TestInitialStateHashes(t *testing.T) {
	rows := mdRows(t, "Initial")
	if len(rows) != 4 {
		t.Fatalf("%d rows", len(rows))
	}
	for idx, r := range rows {
		q := []int{0, 21, 61, 121}[idx]
		var c CDFs
		c.InitDefaults(q)
		if got, want := c.Hash(), strings.Trim(r[2], "`"); got != want {
			t.Errorf("idx class %d: %s, want %s", idx, got, want)
		}
	}
}
