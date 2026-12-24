package presentation_test

import (
	"reflect"
	"testing"

	"recursiveai.org/go/onedocument/presentation"
)

const (
	spaceA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	spaceP = "http://schemas.openxmlformats.org/presentationml/2006/main"
)

// A table takes the master's other style: a cell's own list style and the
// colour of the table style win over it, and it wins over the default text
// style of the presentation, which gives what it leaves unsaid.
func TestTableTextTakesTheOtherStyle(t *testing.T) {
	p := presentation.New()
	for m := range p.Masters() {
		for n := range m.Node().Child(spaceP, "txStyles").Child(spaceP, "otherStyle").Descendants() {
			if n.Is(spaceA, "defRPr") {
				if err := n.SetAttr("", "sz", "3200"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// Italics that only the presentation asks for.
	for n := range p.Node().Child(spaceP, "defaultTextStyle").Descendants() {
		if n.Is(spaceA, "defRPr") {
			if err := n.SetAttr("", "i", "1"); err != nil {
				t.Fatal(err)
			}
		}
	}
	var layout *presentation.Layout
	for m := range p.Masters() {
		for l := range m.Layouts() {
			if layout == nil {
				layout = l
			}
		}
	}
	slide, err := p.AddSlide(layout)
	if err != nil {
		t.Fatal(err)
	}
	shape, err := slide.AddTable(2, 1, presentation.Rect{Width: 4000000, Height: 1000000})
	if err != nil {
		t.Fatal(err)
	}
	table, _ := shape.Table()
	for row := range 2 {
		if err := table.Cell(row, 0).SetText("a"); err != nil {
			t.Fatal(err)
		}
	}
	// The second cell states a size of its own.
	body := table.Cell(1, 0).Node().Child(spaceA, "txBody")
	list := body.Child(spaceA, "lstStyle")
	if list.IsZero() {
		t.Fatal("the cell has no list style")
	}
	if _, err := list.AppendXML(`<a:lvl1pPr xmlns:a="` + spaceA + `"><a:defRPr sz="1100"/></a:lvl1pPr>`); err != nil {
		t.Fatal(err)
	}

	res := slide.Resolve()
	first := res.CellText(table.Cell(0, 0)).Paragraphs[0].Runs[0].Properties
	second := res.CellText(table.Cell(1, 0)).Paragraphs[0].Runs[0].Properties
	if first.Size.Value != 3200 || second.Size.Value != 1100 {
		t.Errorf("sizes %v and %v, want 3200 and 1100", first.Size, second.Size)
	}
	if !first.Italic.Value {
		t.Error("what the other style leaves unsaid is not taken from the presentation")
	}
	// The header row of the built-in style has bold, light text; the other
	// style says dark.
	if !first.Bold.Value || reflect.DeepEqual(first.Fill.Color, second.Fill.Color) {
		t.Errorf("the table style does not win: header %+v, row %+v", first.Fill, second.Fill)
	}
}
