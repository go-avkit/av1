package block

import (
	"errors"
	"testing"

	"github.com/go-avkit/av1/entropy"
)

// The default CDFs of Mv_Hp and Mv_Sign, and of Delta_Q and Delta_Lf, are
// byte-identical, so the saved-CDF hashes of the goldens cannot catch a read
// from the wrong table. These tests do: they check WHICH table a syntax
// element adapted.

type lcg uint32

func (l *lcg) byte() byte {
	*l = *l*1664525 + 1013904223
	return byte(*l >> 24)
}

func TestMvReadSites(t *testing.T) {
	r := lcg(7)
	var sawClass0, sawClassN, sawNoHP, sawNeg, sawPos int
	for n := 0; n < 600; n++ {
		data := make([]byte, 32)
		for i := range data {
			data[i] = r.byte()
		}
		allowHP := n%3 != 0
		var d entropy.Decoder
		if err := d.Init(data, false); err != nil {
			t.Fatal(err)
		}
		var def, c entropy.CDFs
		def.InitDefaults(0)
		c.InitDefaults(0)
		mag := readMvComponent(&d, &c, 0, 1, false, allowHP)
		abs := max(mag, -mag)
		// mv_sign is the first symbol read; it decides the sign.
		var d2 entropy.Decoder
		if err := d2.Init(data, false); err != nil {
			t.Fatal(err)
		}
		var fresh entropy.CDFs
		fresh.InitDefaults(0)
		if neg := d2.Symbol(fresh.MvSign[0][1][:]) != 0; neg != (mag < 0) {
			t.Fatalf("mv_sign %v but magnitude %d", neg, mag)
		}
		if mag < 0 {
			sawNeg++
		} else {
			sawPos++
		}
		classN := abs >= 17 // class 0 gives at most 16
		if c.MvSign[0][1] == def.MvSign[0][1] {
			t.Fatal("mv_sign did not adapt MvSign")
		}
		if (c.MvHp[0][1] != def.MvHp[0][1]) != (classN && allowHP) {
			t.Fatalf("mv_hp read site wrong: mag %d allowHP %v MvHp changed %v", mag, allowHP, c.MvHp[0][1] != def.MvHp[0][1])
		}
		if (c.MvClass0Hp[0][1] != def.MvClass0Hp[0][1]) != (!classN && allowHP) {
			t.Fatalf("mv_class0_hp read site wrong: mag %d allowHP %v", mag, allowHP)
		}
		// No other component or context may have moved.
		if c.MvSign[0][0] != def.MvSign[0][0] || c.MvSign[1][1] != def.MvSign[1][1] ||
			c.MvHp[0][0] != def.MvHp[0][0] || c.MvHp[1][1] != def.MvHp[1][1] {
			t.Fatal("a table of another component or context adapted")
		}
		switch {
		case !allowHP:
			sawNoHP++
		case classN:
			sawClassN++
		default:
			sawClass0++
		}
	}
	if sawNeg == 0 || sawPos == 0 {
		t.Fatalf("signs not both seen: neg %d pos %d", sawNeg, sawPos)
	}
	if sawClass0 == 0 || sawClassN == 0 || sawNoHP == 0 {
		t.Fatalf("paths not all seen: class0 %d classN %d no-hp %d", sawClass0, sawClassN, sawNoHP)
	}
}

func TestMvDiff(t *testing.T) {
	// The intrabc context uses its own tables.
	r := lcg(3)
	data := make([]byte, 64)
	for i := range data {
		data[i] = r.byte()
	}
	var d entropy.Decoder
	if err := d.Init(data, false); err != nil {
		t.Fatal(err)
	}
	var def, c entropy.CDFs
	def.InitDefaults(0)
	c.InitDefaults(0)
	readMvDiff(&d, &c, true, true, false)
	if c.MvJoint[1] == def.MvJoint[1] || c.MvJoint[0] != def.MvJoint[0] {
		t.Fatal("intrabc must read MvJoint[1] only")
	}
}

// deltaRun decodes random tiles with the given delta settings and reports
// which of the three delta tables ever adapted.
func deltaRun(t *testing.T, lfPresent, multi bool) (q, lf, lfMulti bool) {
	t.Helper()
	r := lcg(11)
	var def entropy.CDFs
	def.InitDefaults(0)
	for n := 0; n < 40; n++ {
		data := make([]byte, 300)
		for i := range data {
			data[i] = r.byte()
		}
		seq, fh := synth(0, 40, 24)
		fh.DeltaQ.Present = true
		fh.DeltaQ.Res = 1
		fh.DeltaLF.Present = lfPresent
		fh.DeltaLF.Multi = multi
		var c entropy.CDFs
		c.InitDefaults(0)
		// Random data may end in a decode error (overread, long Golomb
		// code); the tables adapted before it still tell the read sites.
		if _, err := DecodeTile(seq, fh, 0, data, &c); errors.Is(err, ErrUnsupported) {
			t.Fatal(err)
		}
		q = q || c.DeltaQ != def.DeltaQ
		lf = lf || c.DeltaLf != def.DeltaLf
		lfMulti = lfMulti || c.DeltaLFMulti != def.DeltaLFMulti
	}
	return
}

func TestDeltaReadSites(t *testing.T) {
	if q, lf, m := deltaRun(t, false, false); !q || lf || m {
		t.Errorf("delta q only: DeltaQ %v DeltaLf %v DeltaLFMulti %v", q, lf, m)
	}
	if q, lf, m := deltaRun(t, true, false); !q || !lf || m {
		t.Errorf("delta lf single: DeltaQ %v DeltaLf %v DeltaLFMulti %v", q, lf, m)
	}
	if q, lf, m := deltaRun(t, true, true); !q || lf || !m {
		t.Errorf("delta lf multi: DeltaQ %v DeltaLf %v DeltaLFMulti %v", q, lf, m)
	}
}
