package sheets_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The picture of a header is painted.
func TestHeaderPicturePainted(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, color.NRGBA{B: 255, A: 255})
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	w := spreadsheet.New()
	s := w.Sheet("Sheet1")
	s.Cell("A1").SetString("a")
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	picture, err := w.Package().Add("/xl/media/logo.png", "image/png", data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	vml, err := w.Package().Add("/xl/drawings/vmlDrawing9.vml", "application/vnd.openxmlformats-officedocument.vmlDrawing",
		[]byte(`<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:r="`+rel+`">`+
			`<v:shape id="RH" style="width:40pt;height:20pt"><v:imagedata r:id="rId1"/></v:shape></xml>`))
	if err != nil {
		t.Fatal(err)
	}
	of, err := vml.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	if id := of.Add(rel+"/image", picture).ID; id != "rId1" {
		t.Fatal(id)
	}
	rels, err := s.Part().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	legacy := rels.Add(rel+"/vmlDrawing", vml).ID
	const main = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
	for _, xml := range []string{`<headerFooter ` + main + `><oddHeader>&amp;R&amp;G</oddHeader></headerFooter>`,
		`<legacyDrawingHF ` + main + ` xmlns:r="` + rel + `" r:id="` + legacy + `"/>`} {
		if _, err := s.Node().AppendXML(xml); err != nil {
			t.Fatal(err)
		}
	}
	painted, err := sheets.Paint(w, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	var svg strings.Builder
	if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(svg.String(), "<image") {
		t.Errorf("the picture is not painted: %s", svg.String())
	}
}
