package document

import (
	"iter"
	"recursiveai.org/go/onedocument/diag"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// maxSpan is the widest a cell or a row margin is read as, so that a file
// cannot make a table arbitrarily wide.
const maxSpan = 16384

// Table is a table (w:tbl). It is a small value; two values are equal when they
// are the same table.
type Table struct {
	d    *Document
	part *opc.Part
	node markup.Node
}

func (Table) isBlock() {}

// Node returns the w:tbl element.
func (t Table) Node() markup.Node { return t.node }

// Row is a row of a table (w:tr).
type Row struct {
	t    Table
	node markup.Node
}

// Node returns the w:tr element.
func (r Row) Node() markup.Node { return r.node }

// Cell is a cell of a table (w:tc). It holds blocks as a [Story] does.
type Cell struct {
	container
	t Table
}

// Table returns the table of the cell.
func (c Cell) Table() Table { return c.t }

func (t Table) rowNodes() []markup.Node {
	var out []markup.Node
	walk(t.node, func(n markup.Node) bool {
		if isW(n, "tr") {
			out = append(out, n)
		}
		return true
	})
	return out
}

func cellNodes(row markup.Node) []markup.Node {
	var out []markup.Node
	walk(row, func(n markup.Node) bool {
		if isW(n, "tc") {
			out = append(out, n)
		}
		return true
	})
	return out
}

// Rows iterates over the rows, those inside content controls and tracked
// insertions included.
func (t Table) Rows() iter.Seq[Row] {
	return func(yield func(Row) bool) {
		for _, n := range t.rowNodes() {
			if !yield(Row{t, n}) {
				return
			}
		}
	}
}

// Row returns the i-th row, counting from zero.
func (t Table) Row(i int) (Row, bool) {
	rows := t.rowNodes()
	if i < 0 || i >= len(rows) {
		return Row{}, false
	}
	return Row{t, rows[i]}, true
}

// Cells iterates over the cells of the row as they are stored.
func (r Row) Cells() iter.Seq[Cell] {
	return func(yield func(Cell) bool) {
		for _, n := range cellNodes(r.node) {
			if !yield(r.t.cell(n)) {
				return
			}
		}
	}
}

func (t Table) cell(n markup.Node) Cell { return Cell{container{t.d, t.part, n}, t} }

// Grid returns the widths of the grid columns the table declares.
func (t Table) Grid() []Twips {
	var out []Twips
	for c := range kids(child(t.node, "tblGrid")) {
		if isW(c, "gridCol") {
			out = append(out, twipsAttr(c, "w").Value)
		}
	}
	return out
}

func span(n markup.Node, local string, least int) int {
	v, ok := childInt(n, local)
	if !ok || v < least || v > maxSpan {
		return least
	}
	return v
}

// LogicalCell is a cell of the table as it shows: merged cells count once.
type LogicalCell struct {
	// Cell is the stored cell that holds the content, at the top left of the
	// region.
	Cell
	// Row and Column are the grid position of the top left corner, and Rows
	// and Columns the size of the region.
	Row, Column, Rows, Columns int
	// Covered are the stored cells merged into the region.
	Covered []Cell
}

// Grid is the logical layout of a table.
type Grid struct {
	// Columns is the number of grid columns: that of the declared grid, or of
	// the widest row.
	Columns int
	rows    [][]*LogicalCell // the regions that cross each row, by column
}

// Rows returns the number of rows.
func (g Grid) Rows() int { return len(g.rows) }

// At returns the cell that covers a grid position. Positions before the first
// and after the last cell of a row have none.
func (g Grid) At(row, column int) (LogicalCell, bool) {
	if row < 0 || row >= len(g.rows) {
		return LogicalCell{}, false
	}
	r := g.rows[row]
	i, found := slices.BinarySearchFunc(r, column, func(c *LogicalCell, col int) int { return c.Column - col })
	if !found {
		i--
	}
	if i < 0 || column >= r[i].Column+r[i].Columns {
		return LogicalCell{}, false
	}
	return *r[i], true
}

// Cells iterates over the logical cells, row by row, each at its top left
// corner.
func (g Grid) Cells() iter.Seq[LogicalCell] {
	return func(yield func(LogicalCell) bool) {
		for i, row := range g.rows {
			for _, c := range row {
				if c.Row == i && !yield(*c) {
					return
				}
			}
		}
	}
}

// mergeState reads w:vMerge or w:hMerge: whether it is there, and whether it
// continues a region.
func mergeState(tcPr markup.Node, local string) (present, continues bool) {
	m := child(tcPr, local)
	if m.IsZero() {
		return false, false
	}
	return true, val(m) != "restart"
}

// Logical works out the merged cells of the table (ECMA-376 Part 1, 17.4.85).
func (t Table) Logical() Grid {
	g := Grid{Columns: len(t.Grid())}
	declared := g.Columns
	fault := func(code string, n markup.Node, msg string) { t.d.report(code, diag.Repaired, t.part, n, msg) }
	above := map[int]*LogicalCell{} // by starting column, the previous row
	for r, row := range t.rowNodes() {
		col := span(child(row, "trPr"), "gridBefore", 0)
		var cells []*LogicalCell
		here := map[int]*LogicalCell{}
		var across *LogicalCell // open horizontal merge
		for _, n := range cellNodes(row) {
			tcPr := child(n, "tcPr")
			width := span(tcPr, "gridSpan", 1)
			if e := child(tcPr, "gridSpan"); !e.IsZero() {
				if v, ok := childInt(tcPr, "gridSpan"); !ok || v < 1 || v > maxSpan {
					fault("docx.table-span-invalid", e, "a cell spans a number of columns that cannot be used")
				}
			}
			cell := t.cell(n)
			h, hContinues := mergeState(tcPr, "hMerge")
			if hContinues && across == nil {
				fault("docx.table-merge-orphan", n, "a merge continues with no cell that began it")
			}
			if hContinues && across != nil {
				across.Columns += width
				across.Covered = append(across.Covered, cell)
				col += width
				continue
			}
			if _, vContinues := mergeState(tcPr, "vMerge"); vContinues {
				if up := above[col]; up == nil {
					fault("docx.table-merge-orphan", n, "a merge continues with no cell that began it")
				} else {
					if width != up.Columns {
						fault("docx.table-merge-span-mismatch", n, "merged cells differ in width")
					}
					up.Rows = r - up.Row + 1
					up.Covered = append(up.Covered, cell)
					here[col] = up
					cells = append(cells, up)
					col += width
					across = nil
					continue
				}
			}
			c := &LogicalCell{Cell: cell, Row: r, Column: col, Rows: 1, Columns: width}
			here[col] = c
			cells = append(cells, c)
			across = nil
			if h && !hContinues {
				across = c
			}
			col += width
		}
		above = here
		used := col + span(child(row, "trPr"), "gridAfter", 0)
		if declared > 0 && used > declared {
			fault("docx.table-grid-mismatch", row, "a row covers more columns than the grid has")
		}
		g.Columns = max(g.Columns, used)
		g.rows = append(g.rows, cells)
	}
	return g
}

// Cell returns the logical cell that covers a grid position.
func (t Table) Cell(row, column int) (LogicalCell, bool) { return t.Logical().At(row, column) }

// Width is a preferred width of a table or cell.
type Width struct {
	// Type is "auto", "dxa" (Value in twips), "pct" (Value in fiftieths of a
	// percent) or "nil".
	Type  string
	Value int
}

func parseWidth(n markup.Node) Width {
	w := Width{Type: attrS(n, "type")}
	if w.Type == "" {
		w.Type = "dxa"
	}
	s := attrS(n, "w")
	if p, ok := strings.CutSuffix(s, "%"); ok {
		if f, err := strconv.ParseFloat(p, 64); err == nil {
			w.Type, w.Value = "pct", int(clampRound(float64(f*50)))
		}
		return w
	}
	v, _ := measure(s, 20)
	w.Value = int(v)
	return w
}

// Margins are the inner margins of cells; see [Opt].
type Margins struct{ Top, Left, Bottom, Right Opt[Twips] }

func parseMargins(n markup.Node) Margins {
	var m Margins
	for c := range kids(n) {
		v := twipsAttr(c, "w")
		switch wName(c) {
		case "top":
			m.Top = v
		case "left", "start":
			m.Left = v
		case "bottom":
			m.Bottom = v
		case "right", "end":
			m.Right = v
		}
	}
	return m
}

func (m *Margins) overlay(s Margins) {
	over(&m.Top, s.Top)
	over(&m.Left, s.Left)
	over(&m.Bottom, s.Bottom)
	over(&m.Right, s.Right)
}

// TableBorders are the borders of a table or of a cell. InsideHorizontal and
// InsideVertical run between cells.
type TableBorders struct {
	Top, Left, Bottom, Right, InsideHorizontal, InsideVertical Opt[Border]
}

func (b *TableBorders) sides() [6]*Opt[Border] {
	return [6]*Opt[Border]{&b.Top, &b.Left, &b.Bottom, &b.Right, &b.InsideHorizontal, &b.InsideVertical}
}

var tableBorderNames = [6]string{"top", "left", "bottom", "right", "insideH", "insideV"}

func parseTableBorders(n markup.Node) TableBorders {
	var b TableBorders
	for c := range kids(n) {
		name := wName(c)
		switch name {
		case "start":
			name = "left"
		case "end":
			name = "right"
		}
		if i := slices.Index(tableBorderNames[:], name); i >= 0 {
			*b.sides()[i] = Set(parseBorder(c))
		}
	}
	return b
}

func (b *TableBorders) overlay(s TableBorders) {
	d, src := b.sides(), s.sides()
	for i := range d {
		over(d[i], *src[i])
	}
}

// TableLook says which conditional parts of the table style apply.
type TableLook struct {
	FirstRow, LastRow, FirstColumn, LastColumn bool
	// BandedRows and BandedColumns shade alternate rows and columns.
	BandedRows, BandedColumns bool
}

var lookAttrs = [6]string{"firstRow", "lastRow", "firstColumn", "lastColumn", "noHBand", "noVBand"}

func parseLook(n markup.Node) TableLook {
	if n.IsZero() {
		return TableLook{}
	}
	mask, _ := strconv.ParseUint(val(n), 16, 16)
	var f [6]bool
	for i, name := range lookAttrs {
		if v, ok := attr(n, name); ok {
			f[i] = onOff(v)
		} else {
			f[i] = mask&(0x20<<i) != 0
		}
	}
	return TableLook{f[0], f[1], f[2], f[3], !f[4], !f[5]}
}

// TableProperties is the direct formatting of a table; see [Opt].
type TableProperties struct {
	Style       Opt[string]
	Width       Opt[Width]
	Alignment   Opt[Alignment]
	Indent      Opt[Twips]
	CellSpacing Opt[Twips]
	// FixedLayout keeps the column widths instead of fitting them to the
	// content.
	FixedLayout Opt[bool]
	RightToLeft Opt[bool]
	Look        Opt[TableLook]
	Borders     TableBorders
	CellMargins Margins
	Shading     Opt[Shading]
	// Position floats the table; NoOverlap keeps other floating tables off it.
	Position  Opt[TablePosition]
	NoOverlap Opt[bool]
}

func (p *TableProperties) overlay(s TableProperties) {
	over(&p.Style, s.Style)
	over(&p.Width, s.Width)
	over(&p.Alignment, s.Alignment)
	over(&p.Indent, s.Indent)
	over(&p.CellSpacing, s.CellSpacing)
	over(&p.FixedLayout, s.FixedLayout)
	over(&p.RightToLeft, s.RightToLeft)
	over(&p.Look, s.Look)
	over(&p.Position, s.Position)
	over(&p.NoOverlap, s.NoOverlap)
	p.Borders.overlay(s.Borders)
	p.CellMargins.overlay(s.CellMargins)
	over(&p.Shading, s.Shading)
}

func parseTableProperties(tblPr markup.Node) TableProperties {
	var p TableProperties
	if tblPr.IsZero() {
		return p
	}
	for c := range kids(tblPr) {
		switch wName(c) {
		case "tblStyle":
			p.Style = optString(c, "val")
		case "tblW":
			p.Width = Set(parseWidth(c))
		case "jc":
			if a, ok := parseAlignment(val(c)); ok {
				p.Alignment = Set(a)
			}
		case "tblInd":
			if w := parseWidth(c); w.Type == "dxa" {
				p.Indent = Set(Twips(w.Value))
			}
		case "tblCellSpacing":
			p.CellSpacing = twipsAttr(c, "w")
		case "tblLayout":
			p.FixedLayout = Set(attrS(c, "type") == "fixed")
		case "bidiVisual":
			p.RightToLeft = Set(toggle(c))
		case "tblpPr":
			if v, ok := parsePosition(c); ok {
				p.Position = Set(v)
			}
		case "tblOverlap":
			p.NoOverlap = Set(val(c) == "never")
		case "tblLook":
			p.Look = Set(parseLook(c))
		case "tblBorders":
			p.Borders = parseTableBorders(c)
		case "tblCellMar":
			p.CellMargins = parseMargins(c)
		case "shd":
			p.Shading = Set(parseShading(c))
		}
	}
	return p
}

// CellProperties is the direct formatting of a cell; see [Opt].
type CellProperties struct {
	Width   Opt[Width]
	Borders TableBorders
	Shading Opt[Shading]
	Margins Margins
	// VerticalAlign is "top", "center" or "bottom".
	VerticalAlign Opt[string]
	// TextDirection is a w:textDirection value such as "btLr".
	TextDirection   Opt[string]
	NoWrap, FitText Opt[bool]
}

func (p *CellProperties) overlay(s CellProperties) {
	over(&p.Width, s.Width)
	p.Borders.overlay(s.Borders)
	over(&p.Shading, s.Shading)
	p.Margins.overlay(s.Margins)
	over(&p.VerticalAlign, s.VerticalAlign)
	over(&p.TextDirection, s.TextDirection)
	over(&p.NoWrap, s.NoWrap)
	over(&p.FitText, s.FitText)
}

func parseCellProperties(tcPr markup.Node) CellProperties {
	var p CellProperties
	if tcPr.IsZero() {
		return p
	}
	for c := range kids(tcPr) {
		switch wName(c) {
		case "tcW":
			p.Width = Set(parseWidth(c))
		case "tcBorders":
			p.Borders = parseTableBorders(c)
		case "shd":
			p.Shading = Set(parseShading(c))
		case "tcMar":
			p.Margins = parseMargins(c)
		case "vAlign":
			p.VerticalAlign = optString(c, "val")
		case "textDirection":
			p.TextDirection = optString(c, "val")
		case "noWrap":
			p.NoWrap = Set(toggle(c))
		case "tcFitText":
			p.FitText = Set(toggle(c))
		}
	}
	return p
}

// RowProperties is the formatting of a row; see [Opt].
type RowProperties struct {
	Height Opt[Twips]
	// ExactHeight makes Height exact, not a minimum.
	ExactHeight Opt[bool]
	// Header repeats the row at the top of every page the table is on.
	Header    Opt[bool]
	CantSplit Opt[bool]
}

// Direct returns the properties of the row.
func (r Row) Direct() RowProperties {
	var p RowProperties
	for c := range kids(child(r.node, "trPr")) {
		switch wName(c) {
		case "trHeight":
			p.Height = twipsAttr(c, "val")
			p.ExactHeight = Set(attrS(c, "hRule") == "exact")
		case "tblHeader":
			p.Header = Set(toggle(c))
		case "cantSplit":
			p.CantSplit = Set(toggle(c))
		}
	}
	return p
}

// SetFormat applies every property that is set to the row.
func (r Row) SetFormat(p RowProperties) error {
	trPr := r.node.Child(nsW, "trPr")
	t := writer(r.node)
	if trPr.IsZero() {
		var err error
		if ex := r.node.Child(nsW, "tblPrEx"); !ex.IsZero() {
			trPr, err = ex.InsertXMLAfter(t.el("trPr", ""))
		} else {
			trPr, err = r.node.PrependXML(t.el("trPr", ""))
		}
		if err != nil {
			return err
		}
	}
	if v, ok := p.CantSplit.Get(); ok {
		if err := replaceChild(trPr, trPrOrder, "cantSplit", t.onOff("cantSplit", v)); err != nil {
			return err
		}
	}
	if v, ok := p.Height.Get(); ok {
		a := []string{"val", itoa(int(v))}
		if p.ExactHeight.Value {
			a = append(a, "hRule", "exact")
		}
		if err := replaceChild(trPr, trPrOrder, "trHeight", t.el("trHeight", "", a...)); err != nil {
			return err
		}
	}
	if v, ok := p.Header.Get(); ok {
		if err := replaceChild(trPr, trPrOrder, "tblHeader", t.onOff("tblHeader", v)); err != nil {
			return err
		}
	}
	return dropEmpty(trPr)
}

// Direct returns the formatting the table itself states.
func (t Table) Direct() TableProperties { return parseTableProperties(child(t.node, "tblPr")) }

func (t tag) tableBorders(name string, b TableBorders) string {
	var s strings.Builder
	for i, side := range b.sides() {
		if side.Set {
			s.WriteString(t.border(tableBorderNames[i], side.Value))
		}
	}
	return t.el(name, s.String())
}

func (t tag) margins(name string, m Margins) string {
	s := ""
	for _, x := range []struct {
		name string
		v    Opt[Twips]
	}{{"top", m.Top}, {"left", m.Left}, {"bottom", m.Bottom}, {"right", m.Right}} {
		if x.v.Set {
			s += t.el(x.name, "", "w", itoa(int(x.v.Value)), "type", "dxa")
		}
	}
	return t.el(name, s)
}

func (t tag) width(name string, w Width) string {
	typ := w.Type
	if typ == "" {
		typ = "dxa"
	}
	return t.el(name, "", "w", itoa(w.Value), "type", typ)
}

// SetFormat applies every property that is set to the table. Borders and cell
// margins are merged side by side with those already stated.
func (t Table) SetFormat(p TableProperties) error {
	tblPr, err := ensureFirst(t.node, "tblPr")
	if err != nil {
		return err
	}
	w := writer(t.node)
	set := func(local, fragment string) {
		if err == nil {
			err = replaceChild(tblPr, tblPrOrder, local, fragment)
		}
	}
	if v, ok := p.Style.Get(); ok {
		set("tblStyle", w.el("tblStyle", "", "val", v))
	}
	if v, ok := p.Position.Get(); ok {
		set("tblpPr", w.position(v))
	}
	if v, ok := p.NoOverlap.Get(); ok {
		overlap := "overlap"
		if v {
			overlap = "never"
		}
		set("tblOverlap", w.el("tblOverlap", "", "val", overlap))
	}
	if v, ok := p.RightToLeft.Get(); ok {
		set("bidiVisual", w.onOff("bidiVisual", v))
	}
	if v, ok := p.Width.Get(); ok {
		set("tblW", w.width("tblW", v))
	}
	if v, ok := p.Alignment.Get(); ok {
		set("jc", w.el("jc", "", "val", v.String()))
	}
	if v, ok := p.CellSpacing.Get(); ok {
		set("tblCellSpacing", w.width("tblCellSpacing", Width{"dxa", int(v)}))
	}
	if v, ok := p.Indent.Get(); ok {
		set("tblInd", w.width("tblInd", Width{"dxa", int(v)}))
	}
	if p.Borders != (TableBorders{}) {
		b := t.Direct().Borders
		b.overlay(p.Borders)
		set("tblBorders", w.tableBorders("tblBorders", b))
	}
	if v, ok := p.Shading.Get(); ok {
		set("shd", w.shading(v))
	}
	if v, ok := p.FixedLayout.Get(); ok {
		layout := "autofit"
		if v {
			layout = "fixed"
		}
		set("tblLayout", w.el("tblLayout", "", "type", layout))
	}
	if p.CellMargins != (Margins{}) {
		m := t.Direct().CellMargins
		m.overlay(p.CellMargins)
		set("tblCellMar", w.margins("tblCellMar", m))
	}
	if v, ok := p.Look.Get(); ok {
		bit := func(b bool) string { return boolText(b) }
		set("tblLook", w.el("tblLook", "", "firstRow", bit(v.FirstRow), "lastRow", bit(v.LastRow),
			"firstColumn", bit(v.FirstColumn), "lastColumn", bit(v.LastColumn), "noHBand", bit(!v.BandedRows), "noVBand", bit(!v.BandedColumns)))
	}
	return err
}

// SetStyle sets the table style by id or name. A built-in style the document
// lacks is added, as by [Styles.AddBuiltIn]; any other name the document has no
// table style for is an error matching [diag.ErrInvalid].
func (t Table) SetStyle(idOrName string) error {
	s, err := t.d.Styles().named(idOrName, TableStyle)
	if err != nil {
		return err
	}
	return t.SetFormat(TableProperties{Style: Set(s.ID)})
}

// Direct returns the formatting the cell itself states.
func (c Cell) Direct() CellProperties { return parseCellProperties(child(c.node, "tcPr")) }

// SetFormat applies every property that is set to the cell.
func (c Cell) SetFormat(p CellProperties) error {
	tcPr, err := ensureFirst(c.node, "tcPr")
	if err != nil {
		return err
	}
	w := writer(c.node)
	set := func(local, fragment string) {
		if err == nil {
			err = replaceChild(tcPr, tcPrOrder, local, fragment)
		}
	}
	if v, ok := p.Width.Get(); ok {
		set("tcW", w.width("tcW", v))
	}
	if p.Borders != (TableBorders{}) {
		b := c.Direct().Borders
		b.overlay(p.Borders)
		set("tcBorders", w.tableBorders("tcBorders", b))
	}
	if v, ok := p.Shading.Get(); ok {
		set("shd", w.shading(v))
	}
	if v, ok := p.NoWrap.Get(); ok {
		set("noWrap", w.onOff("noWrap", v))
	}
	if p.Margins != (Margins{}) {
		m := c.Direct().Margins
		m.overlay(p.Margins)
		set("tcMar", w.margins("tcMar", m))
	}
	if v, ok := p.TextDirection.Get(); ok {
		set("textDirection", w.el("textDirection", "", "val", v))
	}
	if v, ok := p.FitText.Get(); ok {
		set("tcFitText", w.onOff("tcFitText", v))
	}
	if v, ok := p.VerticalAlign.Get(); ok {
		set("vAlign", w.el("vAlign", "", "val", v))
	}
	return err
}

// SetText replaces the content of the cell with one paragraph holding text, in
// the formatting of the first paragraph and run there were.
func (c Cell) SetText(text string) error {
	var first Paragraph
	for p := range c.Paragraphs() {
		first = p
		break
	}
	t := writer(c.node)
	pPr, rPr := "", ""
	if !first.IsZero() {
		if n := first.pPr(); !n.IsZero() {
			if s := n.Child(nsW, "sectPr"); !s.IsZero() {
				if err := s.Remove(); err != nil {
					return err
				}
			}
			pPr = string(n.XML())
		}
		for r := range first.Runs() {
			if n := r.rPr(); !n.IsZero() {
				rPr = string(n.XML())
			}
			break
		}
	}
	var old []markup.Node
	for n := range c.node.Elements() {
		if !isW(n, "tcPr") {
			old = append(old, n)
		}
	}
	if err := c.d.release(c.part, old); err != nil {
		return err
	}
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	if text != "" {
		pPr += t.el("r", rPr+t.runContent(text, "t"))
	}
	_, err := c.node.AppendXML(t.el("p", pPr))
	return err
}
