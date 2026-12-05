package av1_test

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-avkit/av1"
	"github.com/go-avkit/av1/header"
)

func cleanroomDir() string {
	if d := os.Getenv("AV1_CLEANROOM"); d != "" {
		return d
	}
	return filepath.Join("..", "go-avkit-av1-cleanroom")
}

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

// loadVector returns the temporal units of a vector and its per-frame md5s.
func loadVector(t testing.TB, name string) ([][]byte, []string) {
	t.Helper()
	dir := filepath.Join(cleanroomDir(), "vectors")
	data, err := os.ReadFile(filepath.Join(dir, name+".ivf"))
	if err != nil {
		t.Fatalf("vector %s: %v", name, err)
	}
	tus, err := readIVF(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	md, err := os.ReadFile(filepath.Join(dir, name+".ivf.md5"))
	if err != nil {
		t.Fatalf("md5 of %s: %v", name, err)
	}
	var sums []string
	for _, l := range strings.Split(strings.TrimSpace(string(md)), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			t.Fatalf("%s: bad md5 line %q", name, l)
		}
		sums = append(sums, f[0])
	}
	return tus, sums
}

// pictureMD5 hashes a picture the way libaom does: planar Y, U, V, one byte
// per sample at 8 bits and two (little endian) above; a monochrome picture
// gets mid-grey 4:2:0 chroma planes.
func pictureMD5(p av1.Picture) string {
	h := md5.New()
	var buf []byte
	put := func(v uint16) {
		if p.BitDepth == 8 {
			buf = append(buf, byte(v))
		} else {
			buf = append(buf, byte(v), byte(v>>8))
		}
	}
	for pl := 0; pl < p.NumPlanes; pl++ {
		pp := p.Planes[pl]
		for y := 0; y < pp.H; y++ {
			buf = buf[:0]
			for _, v := range pp.Pix[y*pp.Stride : y*pp.Stride+pp.W] {
				put(v)
			}
			h.Write(buf)
		}
	}
	if p.NumPlanes == 1 {
		cw, ch := (p.Width+1)/2, (p.Height+1)/2
		buf = buf[:0]
		for i := 0; i < cw; i++ {
			put(128 << uint(p.BitDepth-8))
		}
		for i := 0; i < 2*ch; i++ {
			h.Write(buf)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// checkVector decodes the first n temporal units (all when n <= 0) and
// compares each shown picture with the vector's md5 list.
func checkVector(t *testing.T, name string, n int) {
	t.Helper()
	tus, sums := loadVector(t, name)
	if n <= 0 || n > len(tus) {
		n = len(tus)
	}
	var d av1.Decoder
	shown := 0
	for i := 0; i < n; i++ {
		pics, err := d.Decode(tus[i])
		if err != nil {
			t.Fatalf("%s unit %d: %v", name, i, err)
		}
		for _, p := range pics {
			if shown >= len(sums) {
				t.Fatalf("%s: more pictures than md5 lines", name)
			}
			if got := pictureMD5(p); got != sums[shown] {
				t.Fatalf("%s picture %d: md5 %s, want %s", name, shown, got, sums[shown])
			}
			shown++
		}
	}
	if shown == 0 {
		t.Fatalf("%s: no picture decoded", name)
	}
}

func TestAllIntraMD5(t *testing.T) {
	checkVector(t, "av1-1-b8-02-allintra", 0)
	checkVector(t, "av1-1-b8-16-intra_only-intrabc-extreme-dv", 0)
	for _, w := range []string{"16", "18", "34", "64", "66", "196", "198", "202", "210", "226"} {
		for _, h := range []string{"16", "18", "32", "64", "66", "196", "226"} {
			name := "av1-1-b8-01-size-" + w + "x" + h
			if _, err := os.Stat(filepath.Join(cleanroomDir(), "vectors", name+".ivf")); err != nil {
				continue // the matrix has holes
			}
			checkVector(t, name, 1)
		}
	}
	for _, name := range []string{
		"av1-1-b8-23-film_grain-50", "av1-1-b10-23-film_grain-50",
		"av1-1-b8-00-quantizer-00", "av1-1-b10-00-quantizer-00",
		"av1-1-b8-24-monochrome", "av1-1-b10-24-monochrome",
	} {
		checkVector(t, name, 1)
	}
}

func TestFilmGrainIsApplied(t *testing.T) {
	tus, _ := loadVector(t, "av1-1-b8-23-film_grain-50")
	var d av1.Decoder
	pics, err := d.Decode(tus[0])
	if err != nil || len(pics) != 1 || !pics[0].GrainApplied {
		t.Fatalf("pics %d err %v", len(pics), err)
	}
}

// TestOperatingPointDropsLayers: av1-1-b8-22-svc-L1T2 has two temporal layers;
// the second temporal unit belongs to the enhancement layer, so operating
// point 1 (the base layer alone) drops it where operating point 0 decodes it.
func TestOperatingPointDropsLayers(t *testing.T) {
	tus, _ := loadVector(t, "av1-1-b8-22-svc-L1T2")
	var all av1.Decoder
	if _, err := all.Decode(tus[0]); err != nil {
		t.Fatal(err)
	}
	if pics, err := all.Decode(tus[1]); err != nil || len(pics) != 1 {
		t.Fatalf("operating point 0: %d pictures, %v", len(pics), err)
	}
	base := av1.Decoder{OperatingPoint: 1}
	if _, err := base.Decode(tus[0]); err != nil {
		t.Fatal(err)
	}
	pics, err := base.Decode(tus[1])
	if err != nil || len(pics) != 0 {
		t.Fatalf("operating point 1: %d pictures, %v", len(pics), err)
	}
	bad := av1.Decoder{OperatingPoint: 99}
	if _, err := bad.Decode(tus[0]); err == nil {
		t.Fatal("operating point 99 accepted")
	}
}

// TestLimitsRefuseBeforeAllocating is a bomb test: a real stream under tiny
// limits is refused with a typed error and without a large allocation.
func TestLimitsRefuseBeforeAllocating(t *testing.T) {
	tu, err := os.ReadFile(filepath.Join("testdata", "key66x66.tu"))
	if err != nil {
		t.Fatal(err)
	}
	d := av1.Decoder{Limits: av1.Limits{Header: header.Limits{MaxPicSize: 100}}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = d.Decode(tu)
	runtime.ReadMemStats(&after)
	var le *header.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("got %v, want a *header.LimitError", err)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 1<<20 {
		t.Fatalf("a refused frame allocated %d bytes", grown)
	}
}

func TestDecodeGarbageIsRefused(t *testing.T) {
	var d av1.Decoder
	for _, in := range [][]byte{{0xff, 0xff, 0xff, 0xff, 0xff}, {0x0a, 0x7f}} {
		if pics, err := d.Decode(in); err == nil || len(pics) != 0 {
			t.Fatalf("input %x accepted (%d pictures)", in, len(pics))
		}
	}
}

// TestWriteFuzzCorpus regenerates testdata/fuzz/FuzzDecode from the vectors
// when AV1_WRITE_CORPUS is set; the files are committed.
func TestWriteFuzzCorpus(t *testing.T) {
	if os.Getenv("AV1_WRITE_CORPUS") == "" {
		t.Skip("set AV1_WRITE_CORPUS to regenerate the corpus")
	}
	dir := filepath.Join("testdata", "fuzz", "FuzzDecode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"av1-1-b8-01-size-16x16", "av1-1-b8-01-size-66x66", "av1-1-b8-01-size-18x34"} {
		tus, _ := loadVector(t, name)
		body := fmt.Sprintf("go test fuzz v1\n[]byte(%q)\n", tus[0])
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if name == "av1-1-b8-01-size-66x66" {
			if err := os.WriteFile(filepath.Join("testdata", "key66x66.tu"), tus[0], 0o644); err != nil {
				t.Fatal(err)
			}
			// inter temporal units, to be decoded after the key frame
			for i := 1; i <= 3 && i < len(tus) && name == "av1-1-b8-01-size-66x66"; i++ {
				body := fmt.Sprintf("go test fuzz v1\n[]byte(%q)\n", tus[i])
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-inter%d", name, i)), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// FuzzDecode feeds arbitrary temporal units, after a real key frame so that
// frame headers refer to live state.
func FuzzDecode(f *testing.F) {
	// the seeds are the committed files of testdata/fuzz/FuzzDecode
	f.Add([]byte{0x0a, 0x0b, 0x00, 0x00, 0x00, 0x24, 0x4f, 0x7e, 0x7f, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, tu []byte) {
		d := av1.Decoder{Limits: av1.Limits{Header: header.Limits{MaxPicSize: 1 << 16, MaxHSize: 1024, MaxVSize: 1024}}}
		if key, err := os.ReadFile(filepath.Join("testdata", "key66x66.tu")); err == nil {
			d.Decode(key) // a live key frame for inter frames to refer to
		}
		pics, _ := d.Decode(tu)
		for _, p := range pics {
			for pl := 0; pl < p.NumPlanes; pl++ {
				if pp := p.Planes[pl]; pp.W <= 0 || pp.H <= 0 || len(pp.Pix) < (pp.H-1)*pp.Stride+pp.W {
					t.Fatalf("plane %d malformed", pl)
				}
			}
		}
	})
}
