package vmlshape

import (
	"testing"

	"recursiveai.org/go/onedocument/markup"
)

func read(t testing.TB, inner string) (Content, bool) {
	d, err := markup.Parse([]byte(`<w:pict xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"` +
		` xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office">` + inner + `</w:pict>`))
	if err != nil {
		return Content{}, false
	}
	return Read(d.Root()), true
}

func TestGroupsInGroups(t *testing.T) {
	// The outer group shows 1000 units as 100 pt, the inner one its 100 units as
	// 50 pt, turned into the outer group's.
	c, ok := read(t, `<v:group style="position:absolute;width:100pt;height:100pt">`+
		`<v:group style="width:500;height:500" coordsize="100,100">`+
		`<v:shape style="position:absolute;width:50;height:20"><v:imagedata croptop="0.25" cropleft="32768f"/></v:shape>`+
		`</v:group></v:group><v:shapetype/><v:rect/>`)
	if !ok || len(c.Pictures) != 1 || !c.Others || !c.Floating || c.Object {
		t.Fatalf("%+v", c)
	}
	p := c.Pictures[0]
	if p.Width != 25*12700 || p.Height != 10*12700 || !p.Floating || p.Crop != [4]int{50_000, 25_000, 0, 0} {
		t.Errorf("%+v", p)
	}
}

func FuzzRead(f *testing.F) {
	f.Add(`<v:group style="width:1in" coordsize="0,-1"><v:shape style="width:1e999;height:NaNpt"><v:imagedata cropleft="f" croptop="Inf"/></v:shape></v:group>`)
	f.Fuzz(func(t *testing.T, inner string) {
		c, _ := read(t, inner)
		for _, p := range c.Pictures {
			if p.Width < 0 || p.Height < 0 || p.Width >= 1<<36 || p.Height >= 1<<36 {
				t.Errorf("size %d x %d", p.Width, p.Height)
			}
			for _, v := range p.Crop {
				if v < -100_000 || v > 100_000 {
					t.Errorf("crop %d", v)
				}
			}
		}
	})
}
