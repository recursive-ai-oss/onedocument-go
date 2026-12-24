package dmlpicture

import (
	"testing"

	"recursiveai.org/go/onedocument/markup"
)

func read(inner string) (Content, bool) {
	d, err := markup.Parse([]byte(`<w:drawing xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"` +
		` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` + inner + `</w:drawing>`))
	if err != nil {
		return Content{}, false
	}
	return Read(d.Root()), true
}

func FuzzRead(f *testing.F) {
	f.Add(`<inline><extent cx="-1" cy="999999999999"/><wgp><grpSpPr><a:xfrm><a:ext cx="5"/><a:chExt cx="0" cy="1"/></a:xfrm></grpSpPr>` +
		`<grpSp><pic><spPr><a:xfrm><a:ext cx="1e9" cy="99999999999"/></a:xfrm></spPr><a:srcRect l="x"/><a:blip/></pic></grpSp></wgp></inline>`)
	f.Fuzz(func(t *testing.T, inner string) {
		c, _ := read(inner)
		for _, p := range c.Pictures {
			if p.Width < 0 || p.Height < 0 || p.Width >= 1<<36 || p.Height >= 1<<36 {
				t.Errorf("size %d x %d", p.Width, p.Height)
			}
		}
	})
}
