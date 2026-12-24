package sheets

import (
	"sort"
	"strings"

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
	// Area is the part of the page that the text of a shape may reach into,
	// past its box and past the Clip of the block.
	Area layout.Rect
	// Scale is the percentage of its size the sheet is printed at. Box is
	// scaled already; the text of a shape is set at this percentage.
	Scale int
}

type object struct {
	node   markup.Node
	part   *opc.Part
	anchor drawing.SheetAnchor
	// side says that the object is turned on its side.
	side bool
	// remark is the comment of an object that is one that shows.
	remark *remark
}

// maxObjects bounds the anchored objects of one sheet.
const maxObjects = 10_000

// readObjects reads the anchors of the drawing of a sheet (ECMA-376 Part 1,
// 20.5). A drawing that cannot be read is left out and noted.
func (b *builder) readObjects(p *plan, root markup.Node) error {
	ref := root.Child(nsMain, "drawing")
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
	for n := range drawing.SheetAnchors(doc.Root()) {
		a, ok := drawing.ParseSheetAnchor(n)
		if !ok || !a.PrintsWithSheet || hiddenObject(drawing.SheetObject(n)) {
			continue
		}
		if len(p.objects) == maxObjects {
			return limitError("a sheet has more drawing objects than layout places")
		}
		// Markers count from zero and are off the sheet in a damaged file.
		clamp := func(m *drawing.CellMarker) {
			m.Column = max(0, min(m.Column, spreadsheet.MaxColumns-1))
			m.Row = max(0, min(m.Row, spreadsheet.MaxRows-1))
			m.ColumnOffset, m.RowOffset = max(0, m.ColumnOffset), max(0, m.RowOffset)
		}
		clamp(&a.From)
		clamp(&a.To)
		p.objects = append(p.objects, &object{node: n, part: part, anchor: a, side: onItsSide(drawing.SheetObject(n))})
	}
	return nil
}

// hiddenObject reports the hidden attribute of an object's non-visual
// properties (ECMA-376 Part 1, 20.1.2.2.8).
func hiddenObject(n markup.Node) bool {
	for c := range n.Elements() {
		if strings.HasPrefix(c.LocalName(), "nv") {
			for d := range c.Elements() {
				if d.LocalName() == "cNvPr" {
					v, _ := d.Attr("", "hidden")
					return v == "1" || v == "true"
				}
			}
		}
	}
	return false
}

// onItsSide reports a turn nearer to a quarter or three quarters than to none
// or a half. The cells of the anchor of such an object bound it as it looks,
// so its own box has their width as its height (as Excel writes them).
func onItsSide(n markup.Node) bool {
	for c := range n.Elements() {
		xfrm := c
		if c.LocalName() == "spPr" || c.LocalName() == "grpSpPr" {
			for d := range c.Elements() {
				if d.LocalName() == "xfrm" {
					xfrm = d
				}
			}
		}
		if xfrm.LocalName() != "xfrm" {
			continue
		}
		if t, ok := drawing.ParseTransform(xfrm); ok {
			const eighth = layout.FullTurn / 8
			turn := ((int64(t.Rotation) % layout.FullTurn) + layout.FullTurn) % (layout.FullTurn / 2)
			return turn >= eighth && turn < 3*eighth
		}
	}
	return false
}

func emu(v drawing.EMU) layout.Length {
	const limit = 1 << 40
	return layout.Length(max(-limit, min(int64(v), limit))) * 10
}

// rowSizes finds how far down a height reaches before the heights of all rows
// are known.
type rowSizes struct {
	standard layout.Length
	// numbers are the rows of another height, in order, and extra what they and
	// those before them add to standard rows.
	numbers []int
	extra   []layout.Length
}

func (b *builder) rowSizes(p *plan) rowSizes {
	r := rowSizes{standard: b.defaultHeight(p)}
	var sum layout.Length
	for row := range p.s.Rows() {
		h, ok := row.HeightPoints()
		size := layout.Pt(max(0, min(h, 409.5)))
		if row.Hidden() {
			size, ok = 0, true
		}
		if ok {
			sum += size - r.standard
			r.numbers, r.extra = append(r.numbers, row.Number()), append(r.extra, sum)
		}
	}
	return r
}

// foot is how far down row n ends.
func (r *rowSizes) foot(n int) layout.Length {
	v := layout.Length(n) * r.standard
	if i := sort.SearchInts(r.numbers, n+1); i > 0 {
		v += r.extra[i-1]
	}
	return v
}

// farthest is the last cell the object reaches, as far as can be said before
// the heights of rows that grow with their text are known; it is never short.
func (o *object) farthest(p *plan, rows *rowSizes) spreadsheet.Ref {
	a := o.anchor
	if a.Kind == drawing.TwoCellAnchor {
		to := spreadsheet.Ref{Row: a.To.Row + 1, Column: a.To.Column + 1}
		// An end on the edge of a cell does not reach into it.
		if a.To.ColumnOffset == 0 && a.To.Column > a.From.Column {
			to.Column--
		}
		if a.To.RowOffset == 0 && a.To.Row > a.From.Row {
			to.Row--
		}
		// An object on its side reaches past its cells.
		if o.side {
			n := max(to.Row-a.From.Row, to.Column-a.From.Column)
			to.Row, to.Column = min(to.Row+n, spreadsheet.MaxRows), min(to.Column+n, spreadsheet.MaxColumns)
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
	for ; col < spreadsheet.MaxColumns && wide > p.widths.of(col); col++ {
		wide -= p.widths.of(col)
	}
	end := rows.foot(row-1) + high
	row += sort.Search(spreadsheet.MaxRows-row, func(k int) bool { return rows.foot(row+k) >= end })
	return spreadsheet.Ref{Row: row, Column: col}
}

// bounds is where the object is on the sheet, unscaled.
func (o *object) bounds(p *plan) layout.Rect {
	g := &p.grid
	// An offset stays within its cell, as a hidden column has no room.
	at := func(edge []layout.Length, n int, offset drawing.EMU) layout.Length {
		if n+1 < len(edge) {
			return edge[n] + min(emu(offset), edge[n+1]-edge[n])
		}
		return edge[len(edge)-1] + emu(offset)
	}
	a := o.anchor
	switch a.Kind {
	case drawing.TwoCellAnchor:
		left, top := at(g.x, a.From.Column, a.From.ColumnOffset), at(g.y, a.From.Row, a.From.RowOffset)
		r := layout.Rect{X: left, Y: top, Width: max(0, at(g.x, a.To.Column, a.To.ColumnOffset)-left),
			Height: max(0, at(g.y, a.To.Row, a.To.RowOffset)-top)}
		if o.side {
			r.X, r.Y = r.X+(r.Width-r.Height)/2, r.Y+(r.Height-r.Width)/2
			r.Width, r.Height = r.Height, r.Width
		}
		return r
	case drawing.OneCellAnchor:
		return layout.Rect{X: at(g.x, a.From.Column, a.From.ColumnOffset), Y: at(g.y, a.From.Row, a.From.RowOffset),
			Width: max(0, emu(a.Extent.CX)), Height: max(0, emu(a.Extent.CY))}
	}
	return layout.Rect{X: emu(a.Position.X), Y: emu(a.Position.Y), Width: max(0, emu(a.Extent.CX)), Height: max(0, emu(a.Extent.CY))}
}

// seen is the rectangle of the sheet that the object shows in: that of its
// box, turned if it is on its side.
func (o *object) seen(p *plan) layout.Rect {
	r := o.bounds(p)
	if o.side {
		r.X, r.Y = r.X+(r.Width-r.Height)/2, r.Y+(r.Height-r.Width)/2
		r.Width, r.Height = r.Height, r.Width
	}
	return r
}
