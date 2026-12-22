package sheets

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const nsRelationships = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

// Object is the Source of the block of a picture, chart or shape on a sheet.
// The block is empty but for its Clip, the part of the page the object may
// show in.
type Object struct {
	Sheet *spreadsheet.Sheet
	// Anchor is the anchor element of the drawing part, which holds the object
	// (see drawing.SheetObject) and whose relationships are those of Drawing.
	Anchor  markup.Node
	Drawing *opc.Part
	// Box is where the whole object is on the page.
	Box layout.Rect
}

type object struct {
	node   markup.Node
	part   *opc.Part
	anchor drawing.SheetAnchor
}

// maxObjects bounds the anchored objects of one sheet.
const maxObjects = 10_000

// readObjects reads the anchors of the drawing of a sheet (ECMA-376 Part 1,
// 20.5). A drawing that cannot be read is left out and noted.
func (b *builder) readObjects(p *plan) error {
	ref := p.s.Node().Child(nsMain, "drawing")
	if ref.IsZero() || p.s.Part() == nil {
		return nil
	}
	id, _ := ref.Attr(nsRelationships, "id")
	rels, err := p.s.Part().Relationships()
	if err != nil {
		b.note("layout.drawing")
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok || rel.External {
		b.note("layout.drawing")
		return nil
	}
	part := rels.Part(rel)
	if part == nil {
		b.note("layout.drawing")
		return nil
	}
	data, err := part.Data()
	if err != nil {
		return err
	}
	doc, err := markup.Parse(data)
	if err != nil {
		b.note("layout.drawing")
		return nil
	}
	for n := range doc.Root().Elements() {
		a, ok := drawing.ParseSheetAnchor(n)
		if !ok || !a.PrintsWithSheet {
			continue
		}
		if len(p.objects) == maxObjects {
			return limitError("a sheet has more drawing objects than layout places")
		}
		// Markers count from zero and are off the sheet in a damaged file.
		clamp := func(m *drawing.CellMarker) {
			m.Column = max(0, min(m.Column, spreadsheet.MaxCols-1))
			m.Row = max(0, min(m.Row, spreadsheet.MaxRows-1))
		}
		clamp(&a.From)
		clamp(&a.To)
		switch drawing.SheetObject(n).LocalName() {
		case "graphicFrame":
			b.note("layout.chart")
		case "sp", "grpSp", "cxnSp":
			b.note("layout.shape")
		}
		p.objects = append(p.objects, &object{node: n, part: part, anchor: a})
	}
	return nil
}

func emu(v drawing.EMU) layout.Length {
	const limit = 1 << 40
	return layout.Length(max(-limit, min(int64(v), limit))) * 10
}

// farthest is the last cell the object reaches. The cells an object of one
// cell or none covers follow from the column widths and, roughly, the standard
// row height.
func (o *object) farthest(p *plan) spreadsheet.Ref {
	a := o.anchor
	if a.Kind == drawing.TwoCellAnchor {
		to := spreadsheet.Ref{Row: a.To.Row + 1, Col: a.To.Column + 1}
		// An end on the edge of a cell does not reach into it.
		if a.To.ColumnOffset == 0 && a.To.Column > a.From.Column {
			to.Col--
		}
		if a.To.RowOffset == 0 && a.To.Row > a.From.Row {
			to.Row--
		}
		return to
	}
	col, row := a.From.Column+1, a.From.Row+1
	wide := emu(a.Extent.CX) + emu(a.From.ColumnOffset)
	high := emu(a.Extent.CY) + emu(a.From.RowOffset)
	if a.Kind == drawing.AbsoluteAnchor {
		col, row = 1, 1
		wide, high = wide+emu(a.Position.X), high+emu(a.Position.Y)
	}
	for ; col < spreadsheet.MaxCols && wide > p.widths.of(col); col++ {
		wide -= p.widths.of(col)
	}
	rows := int(min(max(0, high-1)/(15*layout.Point), spreadsheet.MaxRows))
	return spreadsheet.Ref{Row: min(row+rows, spreadsheet.MaxRows), Col: col}
}

// bounds is where the object is on the sheet, unscaled.
func (o *object) bounds(p *plan) layout.Rect {
	g := &p.grid
	x := func(column int, offset drawing.EMU) layout.Length {
		return g.x[min(column, len(g.x)-1)] + emu(offset)
	}
	y := func(row int, offset drawing.EMU) layout.Length { return g.y[min(row, len(g.y)-1)] + emu(offset) }
	a := o.anchor
	switch a.Kind {
	case drawing.TwoCellAnchor:
		left, top := x(a.From.Column, a.From.ColumnOffset), y(a.From.Row, a.From.RowOffset)
		return layout.Rect{X: left, Y: top, Width: max(0, x(a.To.Column, a.To.ColumnOffset)-left),
			Height: max(0, y(a.To.Row, a.To.RowOffset)-top)}
	case drawing.OneCellAnchor:
		return layout.Rect{X: x(a.From.Column, a.From.ColumnOffset), Y: y(a.From.Row, a.From.RowOffset),
			Width: max(0, emu(a.Extent.CX)), Height: max(0, emu(a.Extent.CY))}
	}
	return layout.Rect{X: emu(a.Position.X), Y: emu(a.Position.Y), Width: max(0, emu(a.Extent.CX)), Height: max(0, emu(a.Extent.CY))}
}
