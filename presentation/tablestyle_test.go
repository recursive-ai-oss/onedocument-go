package presentation

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onedocument/drawing"
)

// A table that names a style PowerPoint builds in resolves to it, the file's
// own definition of that id counts before it, and saving writes neither.
func TestBuiltinTableStyleResolution(t *testing.T) {
	p := deck(t)
	sh, err := p.Slide(0).AddTable(2, 2, Rect{0, 0, 300, 300})
	check(t, err)
	tbl, _ := sh.Table()
	check(t, tbl.Cell(0, 0).SetText("head"))
	fill := func(p *Presentation, c *Cell) string {
		f := p.Slide(0).Resolve().Cell(c).Fill
		if f.Kind != drawing.SolidFill {
			return ""
		}
		v, _ := f.Color.Resolve(drawing.ColorContext{})
		return drawing.RGB{R: v.R, G: v.G, B: v.B}.Hex()
	}
	// The new table names Medium Style 2 - Accent 1; accent 1 of the default
	// theme is 4472C4.
	if got := fill(p, tbl.Cell(0, 0)); got != "4472C4" {
		t.Error("header fill", got)
	}
	run := p.Slide(0).Resolve().CellText(tbl.Cell(0, 0)).Paragraphs[0].Runs[0].Properties
	if !run.Bold.Value {
		t.Error("the header is not bold")
	}
	var out bytes.Buffer
	_, err = p.WriteTo(&out)
	check(t, err)
	if part := p.Package().Part("/ppt/tableStyles.xml"); part == nil {
		t.Fatal("no table style part")
	}
	list, err := p.root(p.related(p.main, relTableStyles), nsA, "tblStyleLst")
	check(t, err)
	if !list.FirstElement().IsZero() {
		t.Error("a definition was written into the table style part")
	}
	_, err = list.AppendXML(`<a:tblStyle xmlns:a="` + nsA + `" styleId="{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}" styleName="own">` +
		`<a:wholeTbl><a:tcStyle><a:fill><a:solidFill><a:srgbClr val="010203"/></a:solidFill></a:fill></a:tcStyle></a:wholeTbl></a:tblStyle>`)
	check(t, err)
	if got := fill(p, tbl.Cell(0, 0)); got != "010203" {
		t.Error("the file's definition does not count:", got)
	}
}
