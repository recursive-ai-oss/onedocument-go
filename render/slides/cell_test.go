package slides_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"recursiveai.org/go/onedocument/presentation"
)

// A table cell filled with a picture shows it.
func TestCellPictureFill(t *testing.T) {
	p, s := blank(t)
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for x := range 4 {
		for y := range 4 {
			img.Set(x, y, color.NRGBA{G: 255, A: 255})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	shape, err := s.AddTable(1, 1, presentation.Rect{Width: 1270000, Height: 1270000})
	if err != nil {
		t.Fatal(err)
	}
	table, _ := shape.Table()
	part, err := p.Package().Add("/ppt/media/fill.png", "image/png", data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	rels, err := s.Part().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	id := rels.Add(rel+"/image", part).ID
	const a = "http://schemas.openxmlformats.org/drawingml/2006/main"
	properties := table.Cell(0, 0).Node().Child(a, "tcPr")
	for c := range properties.Elements() {
		if err := c.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := properties.AppendXML(`<a:blipFill xmlns:a="` + a + `" xmlns:r="` + rel + `"><a:blip r:embed="` + id +
		`"/><a:stretch><a:fillRect/></a:stretch></a:blipFill>`); err != nil {
		t.Fatal(err)
	}
	_, _, painted := written(t, p)
	page, err := painted.Image(0, 72)
	if err != nil {
		t.Fatal(err)
	}
	if got := page.NRGBAAt(50, 20); got != (color.NRGBA{G: 255, A: 255}) {
		t.Errorf("the cell is %v", got)
	}
}
