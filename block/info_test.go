package block

import (
	"testing"

	"github.com/go-avkit/av1/postfilter"
)

func TestCdefInfo(t *testing.T) {
	if (&tile{}).cdefInfo() != nil {
		t.Error("a tile outside a frame has no side information")
	}
	in := postfilter.NewInfo(2, 2)
	if (&tile{f: &Frame{info: in}}).cdefInfo() != in {
		t.Error("the frame's side information was not returned")
	}
}
