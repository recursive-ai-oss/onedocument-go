package drawing

import (
	"iter"

	"recursiveai.org/go/onedocument/markup"
)

// TablePart is a region of a table that a table style formats. Later parts are
// stronger than earlier ones.
type TablePart uint8

// The parts, weakest first: the whole table, the alternating bands of columns
// and of rows, the first and last column, the first and last row, and the four
// corner cells.
const (
	WholeTable TablePart = iota
	Band1Vertical
	Band2Vertical
	Band1Horizontal
	Band2Horizontal
	LastColumn
	FirstColumn
	LastRow
	FirstRow
	SouthEastCell
	SouthWestCell
	NorthEastCell
	NorthWestCell
	tableParts
)

var tablePartNames = [tableParts]string{"wholeTbl", "band1V", "band2V", "band1H", "band2H", "lastCol", "firstCol",
	"lastRow", "firstRow", "seCell", "swCell", "neCell", "nwCell"}

// TableEdge is a border of a table style part: the outer edges of the region
// the part covers, the edges between its cells, and the diagonals.
type TableEdge uint8

// The edges.
const (
	LeftEdge TableEdge = iota
	RightEdge
	TopEdge
	BottomEdge
	InsideHorizontal
	InsideVertical
	DiagonalDown // top left to bottom right
	DiagonalUp   // bottom left to top right
	tableEdges
)

var tableEdgeNames = [tableEdges]string{"left", "right", "top", "bottom", "insideH", "insideV", "tl2br", "tr2bl"}

// TableBorder is a border of a part: a line of its own, or a reference to a
// theme line style.
type TableBorder struct {
	Line Line
	Ref  Opt[StyleReference]
}

// TablePartStyle is what a table style gives one part.
type TablePartStyle struct {
	Bold, Italic Opt[bool]
	// Font is the theme font and colour of the text (a:fontRef); Typeface is
	// an a:font written in its place.
	Font     FontReference
	Typeface Opt[FontCollection]
	Color    Color
	// Fill is the fill of the cells, FillRef a theme fill in its place.
	Fill    Fill
	FillRef Opt[StyleReference]
	Borders [tableEdges]Opt[TableBorder]
}

// TableStyle is one style of a presentation's table style part.
type TableStyle struct {
	ID, Name string // ID is a GUID in braces
	// BackgroundFill, or BackgroundRef, and Effects or EffectRef lie behind
	// the whole table.
	BackgroundFill Fill
	BackgroundRef  Opt[StyleReference]
	Effects        Effects
	EffectRef      Opt[StyleReference]
	Parts          [tableParts]Opt[TablePartStyle]
}

func styleReference(n markup.Node) Opt[StyleReference] {
	return Opt[StyleReference]{StyleReference{intAttr(n, "idx").Value, colorIn(n)}, !n.IsZero()}
}

func tableBorder(n markup.Node) Opt[TableBorder] {
	if n.IsZero() {
		return Opt[TableBorder]{}
	}
	return Set(TableBorder{ParseLine(dml(n, "ln")), styleReference(dml(n, "lnRef"))})
}

func onOff(s string) Opt[bool] {
	switch s {
	case "on":
		return Set(true)
	case "off":
		return Set(false)
	}
	return Opt[bool]{}
}

func tablePart(n markup.Node) TablePartStyle {
	var p TablePartStyle
	text := dml(n, "tcTxStyle")
	p.Bold, p.Italic = onOff(attr(text, "b")), onOff(attr(text, "i"))
	f := dml(text, "fontRef")
	p.Font = FontReference{attr(f, "idx"), colorIn(f)}
	if font := dml(text, "font"); !font.IsZero() {
		p.Typeface = Set(fontCollection(font))
	}
	p.Color = colorIn(text)
	cell := dml(n, "tcStyle")
	p.Fill = fillIn(dml(cell, "fill"))
	p.FillRef = styleReference(dml(cell, "fillRef"))
	borders := dml(cell, "tcBdr")
	for i, name := range tableEdgeNames {
		p.Borders[i] = tableBorder(dml(borders, name))
	}
	return p
}

// ParseTableStyle reads a:tblStyle, or the a:tableStyle that a table's
// properties may hold itself.
func ParseTableStyle(n markup.Node) TableStyle {
	s := TableStyle{ID: attr(n, "styleId"), Name: attr(n, "styleName")}
	bg := dml(n, "tblBg")
	s.BackgroundFill = fillIn(dml(bg, "fill"))
	s.BackgroundRef = styleReference(dml(bg, "fillRef"))
	s.Effects = effectsIn(dml(bg, "effect"))
	s.EffectRef = styleReference(dml(bg, "effectRef"))
	for i, name := range tablePartNames {
		if part := dml(n, name); !part.IsZero() {
			s.Parts[i] = Set(tablePart(part))
		}
	}
	return s
}

// TableStyleList is a view of a presentation's table style part, root element
// a:tblStyleLst. PowerPoint keeps there the styles that the tables use; those
// built into it may be named by a table without being listed.
type TableStyleList struct{ Node markup.Node }

// TableStylesContentType and TableStylesRelationshipType identify the part.
const (
	TableStylesContentType      = "application/vnd.openxmlformats-officedocument.presentationml.tableStyles+xml"
	TableStylesRelationshipType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/tableStyles"
)

// Default returns the id of the style that new tables take.
func (l TableStyleList) Default() string { return attr(l.Node, "def") }

// Styles iterates over the a:tblStyle elements.
func (l TableStyleList) Styles() iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		for c := range consumer.Children(l.Node) {
			if dmlName(c) == "tblStyle" && !yield(c) {
				return
			}
		}
	}
}

// Lookup returns the style with an id.
func (l TableStyleList) Lookup(id string) (TableStyle, bool) {
	for n := range l.Styles() {
		if attr(n, "styleId") == id {
			return ParseTableStyle(n), true
		}
	}
	return TableStyle{}, false
}

// TableProperties is what a:tblPr says about the style of a table: which
// parts are formatted, and which style.
type TableProperties struct {
	RightToLeft               bool
	FirstRow, FirstColumn     bool
	LastRow, LastColumn       bool
	BandedRows, BandedColumns bool
	StyleID                   string // a:tableStyleId
	Style                     Opt[TableStyle]
	Fill                      Fill
	Effects                   Effects
}

// ParseTableProperties reads a:tblPr.
func ParseTableProperties(n markup.Node) TableProperties {
	flag := func(name string) bool { return boolAttr(n, name).Value }
	p := TableProperties{
		RightToLeft: flag("rtl"), FirstRow: flag("firstRow"), FirstColumn: flag("firstCol"), LastRow: flag("lastRow"),
		LastColumn: flag("lastCol"), BandedRows: flag("bandRow"), BandedColumns: flag("bandCol"),
		StyleID: dml(n, "tableStyleId").Text(), Fill: fillIn(n), Effects: effectsIn(n),
	}
	if s := dml(n, "tableStyle"); !s.IsZero() {
		p.Style = Set(ParseTableStyle(s))
	}
	return p
}

var tablePropertySlots = slots{fillNames, "effectLst effectDag", "tableStyle tableStyleId"}

// SetTableProperties writes the flags and the style id to a:tblPr. The fill,
// the effects and an inline style are left as they are.
func SetTableProperties(n markup.Node, p TableProperties) error {
	if n.IsZero() {
		return errNoNode
	}
	was := ParseTableProperties(n)
	attrs := func(p TableProperties) []string {
		flag := func(b bool) string {
			if b {
				return "1"
			}
			return ""
		}
		return []string{"rtl", flag(p.RightToLeft), "firstRow", flag(p.FirstRow), "firstCol", flag(p.FirstColumn),
			"lastRow", flag(p.LastRow), "lastCol", flag(p.LastColumn), "bandRow", flag(p.BandedRows),
			"bandCol", flag(p.BandedColumns)}
	}
	if err := setChanged(n, attrs(was), attrs(p)); err != nil {
		return err
	}
	if was.StyleID == p.StyleID {
		return nil
	}
	frag := ""
	if p.StyleID != "" {
		frag = "<a:tableStyleId>" + markup.Escape(p.StyleID) + "</a:tableStyleId>"
	}
	return tablePropertySlots.replace(n, 2, frag)
}

// CellStyle is the formatting that a table style gives one cell, with colours
// absolute.
type CellStyle struct {
	Fill                     Fill
	Left, Right, Top, Bottom Line
	DiagonalDown, DiagonalUp Line
	// Text is the weakest list style of the cell's text, to be put last in a
	// [TextStyles] chain.
	Text ListStyle
}

// region is the rows and columns that a part covers around a cell.
type region struct {
	part                     TablePart
	top, bottom, left, right int
}

// regions lists the parts that apply to a cell, weakest first.
func regions(p TableProperties, row, col, rows, cols int) []region {
	lastRow, lastCol := rows-1, cols-1
	out := []region{{WholeTable, 0, lastRow, 0, lastCol}}
	add := func(part TablePart, top, bottom, left, right int) {
		out = append(out, region{part, top, bottom, left, right})
	}
	// Bands are counted from the first row or column that is not a header.
	band := func(i, last int, first, lastSet bool) (int, bool) {
		if first {
			i--
		}
		return i % 2, i >= 0 && !(lastSet && i+b2i(first) == last)
	}
	if n, ok := band(col, lastCol, p.FirstColumn, p.LastColumn); ok && p.BandedColumns {
		add(Band1Vertical+TablePart(n), 0, lastRow, col, col)
	}
	if n, ok := band(row, lastRow, p.FirstRow, p.LastRow); ok && p.BandedRows {
		add(Band1Horizontal+TablePart(n), row, row, 0, lastCol)
	}
	if p.LastColumn && col == lastCol {
		add(LastColumn, 0, lastRow, lastCol, lastCol)
	}
	if p.FirstColumn && col == 0 {
		add(FirstColumn, 0, lastRow, 0, 0)
	}
	if p.LastRow && row == lastRow {
		add(LastRow, lastRow, lastRow, 0, lastCol)
	}
	if p.FirstRow && row == 0 {
		add(FirstRow, 0, 0, 0, lastCol)
	}
	for _, c := range []struct {
		part     TablePart
		set      bool
		row, col int
	}{
		{SouthEastCell, p.LastRow && p.LastColumn, lastRow, lastCol},
		{SouthWestCell, p.LastRow && p.FirstColumn, lastRow, 0},
		{NorthEastCell, p.FirstRow && p.LastColumn, 0, lastCol},
		{NorthWestCell, p.FirstRow && p.FirstColumn, 0, 0},
	} {
		if c.set && row == c.row && col == c.col {
			add(c.part, row, row, col, col)
		}
	}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TableCell resolves what a style gives the cell at a row and column, counted
// from 0, of a table of rows by cols cells. props says which parts the table
// turns on. A solid background of the table shows in a cell without a fill and
// through a translucent one, and is mixed into the fill returned. The cell's own a:tcPr is applied with [CellStyle.Override].
func (r *Resolver) TableCell(s TableStyle, props TableProperties, row, col, rows, cols int) CellStyle {
	var out CellStyle
	var text ParagraphProperties
	ctx := r.Colors(Color{})
	for _, g := range regions(props, row, col, rows, cols) {
		if !s.Parts[g.part].Set {
			continue
		}
		p := s.Parts[g.part].Value
		if p.Fill.Kind != FillUnset {
			out.Fill = p.Fill.Resolve(ctx)
		} else if p.FillRef.Set {
			out.Fill = r.StyleFill(p.FillRef.Value)
		}
		// An edge of the cell takes the outer border of the region where the
		// two coincide, and the inner one elsewhere.
		pick := func(outer bool, edge, inside TableEdge, into *Line) {
			if !outer {
				edge = inside
			}
			if b := p.Borders[edge]; b.Set {
				*into = r.tableLine(b.Value).Inherit(*into)
			}
		}
		pick(col == g.left, LeftEdge, InsideVertical, &out.Left)
		pick(col == g.right, RightEdge, InsideVertical, &out.Right)
		pick(row == g.top, TopEdge, InsideHorizontal, &out.Top)
		pick(row == g.bottom, BottomEdge, InsideHorizontal, &out.Bottom)
		pick(true, DiagonalDown, DiagonalDown, &out.DiagonalDown)
		pick(true, DiagonalUp, DiagonalUp, &out.DiagonalUp)

		layer := p.Font.TextStyle().Default
		if p.Typeface.Set {
			c := p.Typeface.Value
			layer.DefaultRun.Latin, layer.DefaultRun.EastAsian, layer.DefaultRun.ComplexScript =
				Set(c.Latin), Set(c.EastAsian), Set(c.ComplexScript)
		}
		if p.Color.IsSet() {
			layer.DefaultRun.Fill = Solid(p.Color)
		}
		layer.DefaultRun.Bold, layer.DefaultRun.Italic = p.Bold, p.Italic
		text = layer.Inherit(text)
	}
	out.Fill = r.onTableBackground(s, out.Fill)
	out.Text = ListStyle{Default: r.Paragraph(text)}
	return out
}

// onTableBackground returns a cell's fill as it looks over the background of
// the table (a:tblBg, ECMA-376 Part 1, 20.1.4.2.25), when that is one colour.
func (r *Resolver) onTableBackground(s TableStyle, fill Fill) Fill {
	var under Fill
	ctx := r.Colors(Color{})
	if s.BackgroundFill.Kind != FillUnset {
		under = s.BackgroundFill.Resolve(ctx)
	} else if s.BackgroundRef.Set {
		under = r.StyleFill(s.BackgroundRef.Value)
	}
	if under.Kind != SolidFill {
		return fill
	}
	bottom, ok := under.Color.Resolve(ctx)
	if !ok || bottom.A != 255 {
		return fill
	}
	switch fill.Kind {
	case FillUnset, NoFill:
		return under
	case SolidFill:
		top, ok := fill.Color.Resolve(ctx)
		if !ok || top.A == 255 {
			return fill
		}
		mix := func(over, below uint8) uint8 {
			return uint8((int(over)*int(top.A) + int(below)*(255-int(top.A)) + 127) / 255)
		}
		return Solid(SRGB(RGB{mix(top.R, bottom.R), mix(top.G, bottom.G), mix(top.B, bottom.B)}))
	}
	return fill
}

func (r *Resolver) tableLine(b TableBorder) Line {
	if b.Ref.Set {
		ref := b.Ref.Value
		return b.Line.Resolve(r.Colors(Color{})).Inherit(r.format().Line(ref.Index).Resolve(r.Colors(ref.Color)))
	}
	return b.Line.Resolve(r.Colors(Color{}))
}

var cellLineNames = []string{"lnL", "lnR", "lnT", "lnB", "lnTlToBr", "lnBlToTr"}

// Override returns the cell style with what the cell's own properties, a:tcPr,
// say about its fill and borders.
func (c CellStyle) Override(tcPr markup.Node, ctx ColorContext) CellStyle {
	for i, into := range []*Line{&c.Left, &c.Right, &c.Top, &c.Bottom, &c.DiagonalDown, &c.DiagonalUp} {
		if ln := dml(tcPr, cellLineNames[i]); !ln.IsZero() {
			*into = ParseLine(ln).Resolve(ctx).Inherit(*into)
		}
	}
	if f := fillIn(tcPr); f.Kind != FillUnset {
		c.Fill = f.Resolve(ctx)
	}
	return c
}
