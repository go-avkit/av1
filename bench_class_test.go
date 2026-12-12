package av1_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-avkit/av1"
)

// benchClass decodes one vector per iteration and reports frames per second.
func benchClass(b *testing.B, name string) {
	data, err := os.ReadFile(filepath.Join(cleanroomDir(), "vectors", name))
	if err != nil {
		b.Skip(err)
	}
	tus, err := readIVF(data)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	frames := 0
	for i := 0; i < b.N; i++ {
		d := av1.Decoder{}
		for _, tu := range tus {
			pics, err := d.Decode(tu)
			if err != nil {
				b.Fatal(err)
			}
			frames += len(pics)
		}
	}
	b.ReportMetric(float64(frames)/b.Elapsed().Seconds(), "fps")
}

func BenchmarkClassIntra8(b *testing.B) { benchClass(b, "av1-1-b8-02-allintra.ivf") }
func BenchmarkClassInter8(b *testing.B) { benchClass(b, "av1-1-b8-00-quantizer-10.ivf") }
func BenchmarkClass10bit(b *testing.B)  { benchClass(b, "av1-1-b10-00-quantizer-10.ivf") }
