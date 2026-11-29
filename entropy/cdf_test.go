package entropy

import "testing"

func TestDefaultCDFsAreValid(t *testing.T) {
	for _, q := range []int{0, 40, 100, 200} {
		var c CDFs
		c.InitDefaults(q)
		n := 0
		c.Each(func(name string, cdf []uint16) {
			n++
			last := len(cdf) - 1
			if last < 2 {
				t.Fatalf("%s: too short %v", name, cdf)
			}
			if cdf[last-1] != 32768 || cdf[last] != 0 {
				t.Fatalf("%s: bad terminal %v", name, cdf)
			}
			for i := 1; i < last; i++ {
				if cdf[i] < cdf[i-1] {
					t.Fatalf("%s: not monotone %v", name, cdf)
				}
			}
		})
		if n < 1000 {
			t.Fatalf("only %d CDF arrays visited", n)
		}
	}
}

func TestCoeffQIdx(t *testing.T) {
	for q, want := range map[int]int{0: 0, 20: 0, 21: 1, 60: 1, 61: 2, 120: 2, 121: 3, 255: 3} {
		if got := CoeffQIdx(q); got != want {
			t.Errorf("q=%d: %d want %d", q, got, want)
		}
	}
}

func TestClearCountersAndHash(t *testing.T) {
	var c CDFs
	c.InitDefaults(100)
	h0 := c.Hash(true)
	c.Each(func(_ string, cdf []uint16) { cdf[len(cdf)-1] = 7 })
	if c.Hash(true) == h0 {
		t.Fatal("counters not hashed")
	}
	if c.Hash(false) != hashOf(100, false) {
		t.Fatal("counterless hash depends on counters")
	}
	c.ClearCounters()
	if c.Hash(true) != h0 {
		t.Fatal("ClearCounters did not restore")
	}
}

func TestHashIgnoresTileIntraFrameYMode(t *testing.T) {
	var c CDFs
	c.InitDefaults(100)
	h := c.Hash(true)
	c.IntraFrameYMode[0][0][0] ^= 1
	if c.Hash(true) != h {
		t.Fatal("the per-tile intra-frame y-mode table is hashed")
	}
	c.ResetTile()
	if c.IntraFrameYMode != DefaultIntraFrameYModeCdf {
		t.Fatal("ResetTile did not restore the default")
	}
}

func hashOf(q int, withCounters bool) string {
	var c CDFs
	c.InitDefaults(q)
	return c.Hash(withCounters)
}
