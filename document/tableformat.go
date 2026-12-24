package document

import (
	"slices"

	"recursiveai.org/go/onedocument/markup"
)

// TableFormat is the formatting of a table as it results from its style and its
// own properties.
type TableFormat struct {
	StyleID     string
	Width       Width
	Alignment   Alignment
	Indent      Twips
	CellSpacing Twips
	FixedLayout bool
	RightToLeft bool
	Look        TableLook
	// Position is set for a floating table Word places as one.
	Position  Opt[TablePosition]
	NoOverlap bool
	// Borders not drawn have a Style that is not [Border.Visible].
	BorderTop, BorderLeft, BorderBottom, BorderRight, BorderInsideHorizontal, BorderInsideVertical Border
}

// CellFormat is the formatting of a cell as it results from the table style and
// the properties of the table, row and cell.
type CellFormat struct {
	Width                                            Width
	BorderTop, BorderLeft, BorderBottom, BorderRight Border
	// Margins are 0 where neither the table style, the table nor the cell
	// states one, as Word has them; the tables Word creates take 108 twips at
	// the left and right from its default table style.
	MarginTop, MarginLeft, MarginBottom, MarginRight Twips
	// Fill is the shading colour of the cell, "" for none.
	Fill          Color
	VerticalAlign string // "top", "center" or "bottom"
	TextDirection string
	NoWrap        bool
}

// The conditional parts of a table style, in the order they apply (ECMA-376
// Part 1, 17.7.6).
var conditions = []string{"wholeTable", "band1Vert", "band2Vert", "band1Horz", "band2Horz", "firstCol", "lastCol",
	"firstRow", "lastRow", "nwCell", "neCell", "swCell", "seCell"}

const (
	wholeTable = iota
	band1Vert
	band2Vert
	band1Horz
	band2Horz
	firstCol
	lastCol
	firstRow
	lastRow
	nwCell
	neCell
	swCell
	seCell
)

// layer is what one part of a table style says.
type layer struct {
	chain
	table TableProperties
	cell  CellProperties
}

func (l *layer) add(n markup.Node) {
	para := parseParagraphProperties(child(n, "pPr"))
	run := parseRunProperties(child(n, "rPr"))
	l.para.overlay(&para)
	l.run.overlay(&run)
	l.table.overlay(parseTableProperties(child(n, "tblPr")))
	l.cell.overlay(parseCellProperties(child(n, "tcPr")))
}

type tableStyle struct {
	base             layer
	parts            [13]*layer
	rowBand, colBand int
}

func (d *Document) tableStyle(id string) *tableStyle {
	s := &tableStyle{rowBand: 1, colBand: 1}
	def := d.styleRef(id, TableStyle)
	if def == nil {
		return s
	}
	for _, x := range slices.Backward(d.lineage(def)) {
		s.base.add(x.node)
		tblPr := child(x.node, "tblPr")
		if v, ok := childInt(tblPr, "tblStyleRowBandSize"); ok && v > 0 {
			s.rowBand = v
		}
		if v, ok := childInt(tblPr, "tblStyleColBandSize"); ok && v > 0 {
			s.colBand = v
		}
		for n := range kids(x.node) {
			if !isW(n, "tblStylePr") {
				continue
			}
			if i := slices.Index(conditions, attrS(n, "type")); i >= 0 {
				if s.parts[i] == nil {
					s.parts[i] = &layer{}
				}
				s.parts[i].add(n)
			}
		}
	}
	return s
}

// tableInfo is what resolving the content of a table needs.
type tableInfo struct {
	style *tableStyle
	props TableProperties // style and direct together
	look  TableLook
	grid  Grid
	cells map[markup.Node]cellPos
}

type cellPos struct {
	row, column, rows, columns int
	// first and last tell the first and last stored cell of the row.
	first, last bool
	conditions  []int
}

func (t Table) info() *tableInfo {
	return t.d.current().tables.get(t.node, func() *tableInfo {
		direct := t.Direct()
		ti := &tableInfo{style: t.d.tableStyle(direct.Style.Value), grid: t.Logical(), cells: map[markup.Node]cellPos{}}
		ti.props.overlay(ti.style.base.table)
		if w := ti.style.parts[wholeTable]; w != nil {
			ti.props.overlay(w.table)
		}
		ti.props.overlay(direct)
		// Without w:tblLook Word takes the look to be 0x04A0 ([MS-OI29500]
		// 2.1.160): first row, first column and row bands.
		ti.look = direct.Look.Or(TableLook{FirstRow: true, FirstColumn: true, BandedRows: true})
		rows := ti.grid.Rows()
		for r, row := range t.rowNodes() {
			stored := cellNodes(row)
			for _, c := range ti.grid.rows[r] {
				// A region that began higher up is already noted, and going through its
				// cells again in every row would cost the square of its height.
				if c.Row != r {
					continue
				}
				ti.cells[c.Node()] = cellPos{row: r, column: c.Column, rows: c.Rows, columns: c.Columns}
				for _, covered := range c.Covered {
					ti.cells[covered.Node()] = cellPos{row: c.Row, column: c.Column, rows: c.Rows, columns: c.Columns}
				}
			}
			for i, n := range stored {
				p := ti.cells[n]
				p.first, p.last = i == 0, i == len(stored)-1
				p.conditions = ti.conditionsOf(p, rows)
				ti.cells[n] = p
			}
		}
		return ti
	})
}

func (ti *tableInfo) conditionsOf(p cellPos, rows int) []int {
	look, s := ti.look, ti.style
	out := []int{wholeTable}
	isFirstRow, isLastRow := look.FirstRow && p.row == 0, look.LastRow && p.row+p.rows == rows
	isFirstCol, isLastCol := look.FirstColumn && p.first, look.LastColumn && p.last
	// Word applies column bands after row bands ([MS-OI29500] 2.1.246).
	if look.BandedRows {
		at := p.row
		if look.FirstRow {
			at--
		}
		if at >= 0 {
			out = append(out, band1Horz+(at/s.rowBand)%2)
		}
	}
	if look.BandedColumns {
		at := p.column
		if look.FirstColumn {
			at--
		}
		if at >= 0 && !isFirstCol {
			out = append(out, band1Vert+(at/s.colBand)%2)
		}
	}
	for _, c := range []struct {
		on bool
		i  int
	}{{isFirstCol, firstCol}, {isLastCol, lastCol}, {isFirstRow, firstRow}, {isLastRow, lastRow},
		{isFirstRow && isFirstCol, nwCell}, {isFirstRow && isLastCol, neCell}, {isLastRow && isFirstCol, swCell}, {isLastRow && isLastCol, seCell}} {
		if c.on {
			out = append(out, c.i)
		}
	}
	return out
}

// cellLayers returns the paragraph and run properties the table style gives the
// content of the cell.
func (d *Document) cellLayers(tc markup.Node) *chain {
	tbl := tc.Parent()
	for tbl.Kind() == markup.ElementNode && !isW(tbl, "tbl") {
		tbl = tbl.Parent()
	}
	if !isW(tbl, "tbl") {
		return nil
	}
	ti := Table{d: d, node: tbl}.info()
	out := &chain{}
	out.para.overlay(&ti.style.base.para)
	out.run.overlay(&ti.style.base.run)
	for _, i := range ti.cells[tc].conditions {
		if l := ti.style.parts[i]; l != nil {
			out.para.overlay(&l.para)
			out.run.overlay(&l.run)
		}
	}
	return out
}

func (d *Document) border(o Opt[Border]) Border {
	b := o.Value
	b.Color.Value = d.colors().color(b.Color)
	return b
}

// Format returns the resolved formatting of the table.
func (t Table) Format() TableFormat {
	ti := t.info()
	p := ti.props
	f := TableFormat{
		Width: p.Width.Or(Width{Type: "auto"}), Alignment: p.Alignment.Value, Indent: p.Indent.Value,
		CellSpacing: p.CellSpacing.Value, FixedLayout: p.FixedLayout.Value, RightToLeft: p.RightToLeft.Value, Look: ti.look,
	}
	// Word reads a width of nothing, or of "nil", as automatic
	// ([MS-OI29500] 2.1.166).
	if f.Width.Value == 0 || f.Width.Type == "nil" || f.Width.Type == "auto" {
		f.Width = Width{Type: "auto"}
	}
	if t.floats() {
		f.Position = p.Position
	}
	f.NoOverlap = p.NoOverlap.Value
	if s := t.d.styleRef(p.Style.Value, TableStyle); s != nil {
		f.StyleID = s.id
	}
	for i, dst := range []*Border{&f.BorderTop, &f.BorderLeft, &f.BorderBottom, &f.BorderRight, &f.BorderInsideHorizontal, &f.BorderInsideVertical} {
		*dst = t.d.border(*p.Borders.sides()[i])
	}
	return f
}

// Format returns the resolved formatting of the cell.
func (c Cell) Format() CellFormat {
	ti := c.t.info()
	pos := ti.cells[c.node]
	atTop, atBottom := pos.row == 0, pos.row+pos.rows >= ti.grid.Rows()
	atLeft, atRight := pos.first, pos.last
	table := ti.props
	row := c.node.Parent()
	for row.Kind() == markup.ElementNode && !isW(row, "tr") {
		row = row.Parent()
	}
	table.overlay(parseTableProperties(child(row, "tblPrEx")))

	// The edges of the cell take the table's outer or inner borders.
	var borders [4]Opt[Border]
	edges := [4]bool{atTop, atLeft, atBottom, atRight}
	apply := func(b TableBorders, inner [4]bool, outer [4]bool) {
		outerSides := [4]Opt[Border]{b.Top, b.Left, b.Bottom, b.Right}
		innerSides := [4]Opt[Border]{b.InsideHorizontal, b.InsideVertical, b.InsideHorizontal, b.InsideVertical}
		for i := range borders {
			if outer[i] {
				over(&borders[i], outerSides[i])
			}
			if inner[i] {
				over(&borders[i], innerSides[i])
			}
		}
	}
	inside := [4]bool{!atTop, !atLeft, !atBottom, !atRight}
	apply(table.Borders, inside, edges)

	var cell CellProperties
	cell.overlay(ti.style.base.cell)
	for _, i := range pos.conditions {
		if l := ti.style.parts[i]; l != nil {
			cell.overlay(l.cell)
			apply(l.cell.Borders, inside, [4]bool{true, true, true, true})
		}
	}
	direct := c.Direct()
	cell.overlay(direct)
	apply(direct.Borders, [4]bool{}, [4]bool{true, true, true, true})

	margins := table.CellMargins
	margins.overlay(cell.Margins)
	f := CellFormat{
		Width:     cell.Width.Or(Width{Type: "auto"}),
		BorderTop: c.d.border(borders[0]), BorderLeft: c.d.border(borders[1]), BorderBottom: c.d.border(borders[2]), BorderRight: c.d.border(borders[3]),
		MarginTop: margins.Top.Value, MarginLeft: margins.Left.Value, MarginBottom: margins.Bottom.Value, MarginRight: margins.Right.Value,
		VerticalAlign: cell.VerticalAlign.Or("top"), TextDirection: cell.TextDirection.Or("lrTb"), NoWrap: cell.NoWrap.Value,
	}
	shade := table.Shading
	over(&shade, cell.Shading)
	if s, ok := shade.Get(); ok {
		f.Fill = fill(c.d.colors(), s)
	}
	return f
}
