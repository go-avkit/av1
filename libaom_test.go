package av1_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/go-avkit/av1"
)

// pendingVectors lists the libaom vectors that do not match yet, with the
// reason. A listed vector that starts passing fails the test until it is
// removed from this list.
var pendingVectors = map[string]string{}

// libaomVectors returns the names of every vector that has a md5 file, and the
// file to decode (the mkv vectors are remuxed to IVF).
func libaomVectors(t *testing.T) map[string]string {
	t.Helper()
	dir := filepath.Join(cleanroomDir(), "vectors")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("no vectors: %v", err)
	}
	out := map[string]string{}
	for _, e := range ents {
		n := e.Name()
		switch {
		case strings.HasSuffix(n, ".ivf.md5"):
			out[strings.TrimSuffix(n, ".ivf.md5")] = filepath.Join(dir, strings.TrimSuffix(n, ".md5"))
		case strings.HasSuffix(n, ".mkv.md5"):
			base := strings.TrimSuffix(n, ".mkv.md5")
			out[base] = filepath.Join(dir, "remux", base+".mkv.ivf")
		}
	}
	return out
}

// decodeVector decodes a whole IVF file and returns the first divergence from
// the md5 list, or "".
func decodeVector(t *testing.T, ivf, md5 string, op int) string {
	t.Helper()
	data, err := os.ReadFile(ivf)
	if err != nil {
		return err.Error()
	}
	tus, err := readIVF(data)
	if err != nil {
		return err.Error()
	}
	md, err := os.ReadFile(md5)
	if err != nil {
		return err.Error()
	}
	var sums []string
	for _, l := range strings.Split(strings.TrimSpace(string(md)), "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			sums = append(sums, f[0])
		}
	}
	d := av1.Decoder{OperatingPoint: op}
	shown := 0
	for i, tu := range tus {
		pics, err := d.Decode(tu)
		for _, p := range pics {
			if shown >= len(sums) {
				return "more pictures than md5 lines"
			}
			if got := pictureMD5(p); got != sums[shown] {
				return "picture " + itoa(shown) + " (unit " + itoa(i) + ") md5 " + got + ", want " + sums[shown]
			}
			shown++
		}
		if err != nil {
			return "unit " + itoa(i) + ": " + err.Error()
		}
	}
	if shown != len(sums) {
		return "decoded " + itoa(shown) + " pictures, md5 list has " + itoa(len(sums))
	}
	return ""
}

func itoa(n int) string { return strconv.Itoa(n) }

// TestLibaomMD5 decodes every libaom test vector and compares each shown
// picture with libaom's md5.
func TestLibaomMD5(t *testing.T) {
	vecs := libaomVectors(t)
	if len(vecs) == 0 {
		t.Skip("no vectors")
	}
	for name := range pendingVectors {
		if _, ok := vecs[name]; !ok {
			t.Errorf("pending vector %s does not exist", name)
		}
	}
	for name, file := range vecs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			md5 := filepath.Join(cleanroomDir(), "vectors", name+".ivf.md5")
			if _, err := os.Stat(md5); err != nil {
				md5 = filepath.Join(cleanroomDir(), "vectors", name+".mkv.md5")
			}
			bad := decodeVector(t, file, md5, 0)
			why, pending := pendingVectors[name]
			switch {
			case bad == "" && pending:
				t.Errorf("%s now passes; remove it from pendingVectors (%s)", name, why)
			case bad != "" && !pending:
				t.Errorf("%s: %s", name, bad)
			case bad != "":
				t.Logf("pending: %s (%s)", bad, why)
			}
		})
	}
}
