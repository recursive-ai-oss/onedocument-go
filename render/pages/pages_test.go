package pages_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
)

// The text of a text box set in a line is painted, and so is the page colour.
func TestInlineTextBoxAndBackground(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	d := document.New()
	body, _ := d.Body()
	p, err := body.AddParagraph("before")
	if err != nil {
		t.Fatal(err)
	}
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	_, err = p.Node().AppendXML(`<w:r ` + w + `><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing">` +
		`<wp:extent cx="1828800" cy="914400"/><wp:docPr id="1" name="Box"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
		`<a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
		`<wps:spPr/><wps:txbx><w:txbxContent><w:p><w:r><w:t>inside</w:t></w:r></w:p></w:txbxContent></wps:txbx><wps:bodyPr/>` +
		`</wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`)
	if err != nil {
		t.Fatal(err)
	}
	root := p.Node().Parent().Parent()
	if _, err := root.PrependXML(`<w:background ` + w + ` w:color="ABCDEF"/>`); err != nil {
		t.Fatal(err)
	}
	painted, err := pages.Paint(d, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	var svg strings.Builder
	if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{">before</text>", ">inside</text>", `fill="#ABCDEF"`} {
		if !strings.Contains(svg.String(), want) {
			t.Errorf("%s is not painted", want)
		}
	}
}
