package onedocument_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/format"
)

const groupNS = ` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"` +
	` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"` +
	` xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"` +
	` xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"` +
	` xmlns:wpg="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"`

func xfrm(x, cx, cy, more string) string {
	return `<a:xfrm><a:off x="` + x + `" y="0"/><a:ext cx="` + cx + `" cy="` + cy + `"/>` + more + `</a:xfrm>`
}

func groupPic(alt, x, cx, cy, crop string) string {
	return `<pic:pic><pic:nvPicPr><pic:cNvPr id="2" name="p" descr="` + alt + `"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="{id}"/>` + crop +
		`<a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr>` + xfrm(x, cx, cy, "") + `</pic:spPr></pic:pic>`
}

// groupDrawing is a group shown 200 by 50 pt, its coordinates twice as large.
func groupDrawing(inner string) string {
	return `<w:p><w:r><w:drawing><wp:inline` + groupNS + `><wp:extent cx="2540000" cy="635000"/><wp:docPr id="1" name="g" descr="the group"/>` +
		`<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"><wpg:wgp><wpg:grpSpPr>` +
		xfrm("0", "2540000", "635000", `<a:chOff x="0" y="0"/><a:chExt cx="5080000" cy="1270000"/>`) + `</wpg:grpSpPr>` +
		inner + `</wpg:wgp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
}

func TestPicturesOfGroups(t *testing.T) {
	// The second picture is in a group of the group, whose coordinates are
	// half as large again.
	nested := `<wpg:grpSp><wpg:grpSpPr>` + xfrm("2540000", "2540000", "1270000", `<a:chOff x="0" y="0"/><a:chExt cx="1270000" cy="635000"/>`) + `</wpg:grpSpPr>` +
		groupPic("two", "0", "635000", "635000", `<a:srcRect l="25000"/>`) + `</wpg:grpSp>`
	caption := `<wps:wsp><wps:spPr>` + xfrm("0", "1270000", "635000", "") + `</wps:spPr><wps:txbx><w:txbxContent><w:p><w:r><w:t>caption</w:t></w:r></w:p></w:txbxContent></wps:txbx><wps:bodyPr/></wps:wsp>`
	line := `<wps:wsp><wps:spPr>` + xfrm("0", "1270000", "0", "") + `<a:prstGeom prst="line"/></wps:spPr><wps:bodyPr/></wps:wsp>`
	first := groupPic("one", "0", "2540000", "1270000", "")
	for _, c := range []struct {
		name, body string
		shapes     bool
	}{
		{"two pictures", groupDrawing(first + nested), false},
		{"with a text box", groupDrawing(first + caption + nested), false},
		{"with a line", groupDrawing(first + line + nested), true},
	} {
		data := pictureFile(t, c.body)
		for _, to := range []struct {
			format  format.Format
			picture string
			want    []string
		}{
			{format.HTML, "<img ", []string{`alt="one" width="133" height="67"`, `alt="two" width="67" height="67"`}},
			{format.Markdown, "](media/", []string{"![one]", "![two]"}},
			{format.RTF, `\pngblip`, []string{`\picwgoal2000`, `\piccropl`}},
			{format.ODT, "<draw:image ", []string{`svg:width="100pt"`, "<svg:desc>two</svg:desc>"}},
		} {
			out, losses := written(t, data, to.format)
			if n := strings.Count(out, to.picture); n != 2 {
				t.Errorf("%s as %v: %d pictures, want 2 (%s)", c.name, to.format, n, losses)
			}
			for _, w := range to.want {
				if !strings.Contains(out, w) {
					t.Errorf("%s as %v: no %q", c.name, to.format, w)
				}
			}
			if c.name == "with a text box" && to.format != format.RTF && strings.Count(out, "caption") != 1 {
				t.Errorf("%s as %v: the caption", c.name, to.format)
			}
			said := strings.Contains(losses, ".drawings") || strings.Contains(losses, "rtf.shape ") || strings.HasSuffix(losses, "rtf.shape")
			if to.format == format.ODT {
				said = strings.Contains(losses, "odt.shapes")
			}
			if said != c.shapes {
				t.Errorf("%s as %v: losses %q", c.name, to.format, losses)
			}
		}
		if out, losses := written(t, data, format.PDF); !strings.Contains(out, "/Image") {
			t.Errorf("%s as PDF: no picture (%s)", c.name, losses)
		}
	}
}
