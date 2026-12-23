package pages_test

import (
	"bytes"
	"regexp"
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

// A shape of VML set in a line keeps its text, and a box of fixed size shows
// the lines that fit it, as Word does; one that grows with its text shows all.
func TestTextBoxLines(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	paragraph := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }
	box := func(body, text string) string {
		return `<w:r ` + w + `><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing">` +
			`<wp:extent cx="1828800" cy="406400"/><wp:docPr id="1" name="Box"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
			`<a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:spPr/><wps:txbx><w:txbxContent>` + paragraph(text+"first") + paragraph(text+"second") + paragraph(text+"third") +
			`</w:txbxContent></wps:txbx>` + body + `</wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`
	}
	vml := `<w:r ` + w + `><w:pict><v:rect xmlns:v="urn:schemas-microsoft-com:vml" style="width:110pt;height:40pt">` +
		`<v:textbox><w:txbxContent>` + paragraph("legacy") + `</w:txbxContent></v:textbox></v:rect></w:pict></w:r>`
	d := document.New()
	body, _ := d.Body()
	for _, run := range []string{box(`<wps:bodyPr/>`, "fixed "), box(`<wps:bodyPr><a:spAutoFit xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"/></wps:bodyPr>`, "grown "), vml} {
		p, err := body.AddParagraph("")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Node().AppendXML(run); err != nil {
			t.Fatal(err)
		}
	}
	painted, err := pages.Paint(d, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	var svg strings.Builder
	if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{">fixed first</text>", ">grown third</text>", ">legacy</text>"} {
		if !strings.Contains(svg.String(), want) {
			t.Errorf("%s is not painted", want)
		}
	}
	if strings.Contains(svg.String(), "fixed third") {
		t.Error("a line below the box is painted")
	}
}

// The text of a text box set in a line is content: its paragraphs and lists are
// in the structure, after the paragraph that holds the box, and the lists
// around it go on.
func TestInlineTextBoxTagged(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	content := `<w:txbxContent><w:p><w:r><w:t>boxed</w:t></w:r></w:p>` +
		`<w:tbl><w:tblGrid><w:gridCol w:w="1000"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>celled</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:txbxContent>`
	for name, run := range map[string]string{
		"DrawingML": `<w:r ` + w + `><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing">` +
			`<wp:extent cx="1828800" cy="914400"/><wp:docPr id="1" name="Box"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
			`<a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:spPr/><wps:txbx>` + content + `</wps:txbx><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`,
		"VML": `<w:r ` + w + `><w:pict><v:rect xmlns:v="urn:schemas-microsoft-com:vml" style="width:144pt;height:72pt">` +
			`<v:textbox>` + content + `</v:textbox></v:rect></w:pict></w:r>`,
	} {
		d := document.New()
		body, _ := d.Body()
		p, err := body.AddParagraph("before")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Node().AppendXML(run); err != nil {
			t.Fatal(err)
		}
		painted, err := pages.Paint(d, render.WithFonts(fonts))
		if err != nil {
			t.Fatal(err)
		}
		var pdf bytes.Buffer
		if err := painted.WritePDF(&pdf, render.PDFOptions{Uncompressed: true}); err != nil {
			t.Fatal(err)
		}
		// The paragraph, that of the box and that of its cell.
		if n := len(regexp.MustCompile(`/S\s*/P\b`).FindAll(pdf.Bytes(), -1)); n != 3 {
			t.Errorf("%s: %d paragraphs in the structure", name, n)
		}
		var svg strings.Builder
		if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(svg.String(), ">celled</text>") {
			t.Errorf("%s: the table of the box is not painted", name)
		}
	}
}
