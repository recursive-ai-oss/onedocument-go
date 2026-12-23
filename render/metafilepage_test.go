package render_test

import (
	"encoding/binary"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
)

// emf is an enhanced metafile of 100 by 100 units with the records given
// between its header and its end.
func emf(records ...[]uint32) []byte {
	header := make([]uint32, 22)
	header[0], header[1] = 1, 88
	copy(header[2:], []uint32{0, 0, 99, 99, 0, 0, 2646, 2646, 0x464d4520, 0x10000, 0, uint32(len(records) + 2), 1, 0, 0, 1000, 1000, 265, 265})
	all := append([][]uint32{header}, records...)
	all = append(all, []uint32{14, 20, 0, 16, 20})
	var out []byte
	for _, r := range all {
		for _, v := range r {
			out = binary.LittleEndian.AppendUint32(out, v)
		}
	}
	binary.LittleEndian.PutUint32(out[48:], uint32(len(out)))
	return out
}

// inverted is a PATBLT that inverts the pixels under it, which vectors cannot
// express.
var inverted = []uint32{76, 100, 0, 0, 99, 99, 10, 10, 50, 50, 0x005a0049, 0, 0, 0, 0, 0x3f800000, 0, 0, 0x3f800000, 0, 0, 0, 0, 0, 0}

func TestMetafile(t *testing.T) {
	side := layout.Pt(100)
	for _, c := range []struct {
		name    string
		data    []byte
		options render.MetafileOptions
		want    render.Condition
	}{
		{"not a metafile", []byte("no"), render.MetafileOptions{}, render.MetafileDamaged},
		{"too many records", emf(inverted, inverted), render.MetafileOptions{MaxRecords: 2}, render.MetafileDamaged},
		{"bitmap", emf(inverted), render.MetafileOptions{}, render.MetafileRasterised},
		{"vectors", emf(inverted), render.MetafileOptions{NoRasterFallback: true}, render.MetafileApproximated},
	} {
		painted, err := render.Metafile(c.data, side, side, render.WithMetafiles(c.options))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(painted.Conditions, c.want) {
			t.Errorf("%s: %v", c.name, painted.Conditions)
		}
	}
	painted, err := render.Metafile(emf(inverted), side, side, render.WithMetafiles(render.MetafileOptions{MaxRasterSide: 16}))
	if err != nil {
		t.Fatal(err)
	}
	if w, h, _, ok := painted.ImagePixels(1); !ok || w != 16 || h != 16 {
		t.Errorf("bitmap of %d by %d", w, h)
	}
	if _, err := render.Metafile(nil, 0, side); err == nil {
		t.Error("a page without width")
	}
	if !render.MetafileDamaged.Dropped() || render.MetafileRasterised.Dropped() {
		t.Error("severities")
	}
}

func ExampleMetafile() {
	painted, err := render.Metafile(emf(), layout.Pt(100), layout.Pt(100))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(painted.Pages), painted.Conditions)
	// Output: 1 []
}
