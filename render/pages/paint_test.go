package pages_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
)

// everyFormat writes all pages in every format.
func everyFormat(t *testing.T, d *render.Result) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	write := func(name string, to func(*bytes.Buffer) error) {
		var b bytes.Buffer
		if err := to(&b); err != nil {
			t.Fatal(name, err)
		}
		out[name] = b.Bytes()
	}
	write("pdf", func(b *bytes.Buffer) error { return d.WritePDF(b, render.PDFOptions{}) })
	write("svg", func(b *bytes.Buffer) error { return d.WriteSVG(b, 0, render.SVGOptions{}) })
	for name, kind := range map[string]format.Format{"png": format.PNG, "jpeg": format.JPEG, "tiff": format.TIFF, "webp": format.WebP} {
		write(name, func(b *bytes.Buffer) error { return d.WriteImage(b, 0, render.ImageOptions{Format: kind}) })
	}
	return out
}

// An equation is painted with its diagonal and tagged as a formula, and the
// same input gives the same bytes in every format.
func TestEquationAndSameBytes(t *testing.T) {
	paint := func() *render.Result {
		fonts := layout.NewFonts()
		for _, data := range [][]byte{testfont.Build("Calibri"), testfont.BuildMath("Cambria Math")} {
			if err := fonts.Add(data); err != nil {
				t.Fatal(err)
			}
		}
		d := document.New()
		body, _ := d.Body()
		p, _ := body.Paragraph(0)
		p.SetText("so ")
		if _, err := p.Node().AppendXML(`<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">` +
			`<m:borderBox><m:borderBoxPr><m:strikeBLTR m:val="1"/></m:borderBoxPr><m:e><m:r><m:t>x</m:t></m:r></m:e></m:borderBox></m:oMath>`); err != nil {
			t.Fatal(err)
		}
		painted, err := pages.Paint(d, render.WithFonts(fonts))
		if err != nil {
			t.Fatal(err)
		}
		return painted
	}
	first, second := everyFormat(t, paint()), everyFormat(t, paint())
	for name, data := range first {
		if !bytes.Equal(data, second[name]) {
			t.Errorf("%s differs from one painting to the next", name)
		}
	}
	if svg := string(first["svg"]); strings.Count(svg, "<path") < 2 {
		t.Errorf("no diagonal: %s", svg)
	}
	var pdf bytes.Buffer
	if err := paint().WritePDF(&pdf, render.PDFOptions{Uncompressed: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pdf.String(), "/Formula") {
		t.Error("no formula in the structure")
	}
}
