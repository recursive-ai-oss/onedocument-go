package presentation

import (
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Table is the table of a graphic frame. Its cells are addressed on the grid,
// counted from zero: a merged cell keeps its place and those it covers.
type Table struct {
	listed atomic.Pointer[listing]
	shape  *Shape
	node   markup.Node // a:tbl
}

// Table returns the table of the shape, and false when it holds none.
func (s *Shape) Table() (*Table, bool) {
	if s.node.LocalName() != "graphicFrame" {
		return nil, false
	}
	for n := range consumer.Children(s.graphicData()) {
		if n.Is(nsA, "tbl") {
			return &Table{shape: s, node: n}, true
		}
	}
	return nil, false
}

// Node returns the a:tbl element.
func (t *Table) Node() markup.Node { return t.node }

func children(n markup.Node, local string) []markup.Node {
	var out []markup.Node
	for c := range n.Elements() {
		if c.Is(nsA, local) {
			out = append(out, c)
		}
	}
	return out
}

// listing is the rows, columns and cells of a table as of one version of its
// part, listed once rather than for every cell that is asked for.
type listing struct {
	version       uint64
	rows, columns []markup.Node
	cells         [][]markup.Node
}

func (t *Table) listing() *listing {
	v := t.node.Document().Version()
	if g := t.listed.Load(); g != nil && g.version == v {
		return g
	}
	g := &listing{version: v, rows: slices.Clip(children(t.node, "tr")), columns: slices.Clip(children(t.node.Child(nsA, "tblGrid"), "gridCol"))}
	for _, r := range g.rows {
		g.cells = append(g.cells, children(r, "tc"))
	}
	t.listed.Store(g)
	return g
}

func (t *Table) rows() []markup.Node    { return t.listing().rows }
func (t *Table) columns() []markup.Node { return t.listing().columns }

// Rows returns the number of rows.
func (t *Table) Rows() int { return len(t.rows()) }

// Columns returns the number of columns of the grid.
func (t *Table) Columns() int { return len(t.columns()) }

// Style returns the identifier of the table style, "" for none.
func (t *Table) Style() string { return t.node.Child(nsA, "tblPr").Child(nsA, "tableStyleId").Text() }

func (t *Table) writable() error { return t.shape.surface.writable() }

func (t *Table) invalid(msg string) error { return t.shape.surface.p.invalid("pptx.table", msg) }

func at(list []markup.Node, i int) markup.Node {
	if i >= 0 && i < len(list) {
		return list[i]
	}
	return markup.Node{}
}

// ColumnWidth returns the width of a column, zero when there is none.
func (t *Table) ColumnWidth(column int) drawing.EMU {
	return drawing.EMU(intAttr(at(t.columns(), column), "w", 0))
}

// RowHeight returns the least height of a row, which its text may exceed.
func (t *Table) RowHeight(row int) drawing.EMU {
	return drawing.EMU(intAttr(at(t.rows(), row), "h", 0))
}

func (t *Table) setSide(n markup.Node, name string, v drawing.EMU) error {
	if err := t.writable(); err != nil {
		return err
	}
	if n.IsZero() || v < 0 {
		return t.invalid("no such row or column, or a negative size")
	}
	if err := n.SetAttr("", name, strconv.FormatInt(int64(v), 10)); err != nil {
		return err
	}
	return t.fit()
}

// SetColumnWidth sets the width of a column.
func (t *Table) SetColumnWidth(column int, width drawing.EMU) error {
	return t.setSide(at(t.columns(), column), "w", width)
}

// SetRowHeight sets the least height of a row.
func (t *Table) SetRowHeight(row int, height drawing.EMU) error {
	return t.setSide(at(t.rows(), row), "h", height)
}

// fit gives the frame the size of the grid.
func (t *Table) fit() error {
	var size drawing.Size
	for _, c := range t.columns() {
		size.CX += drawing.EMU(intAttr(c, "w", 0))
	}
	for _, r := range t.rows() {
		size.CY += drawing.EMU(intAttr(r, "h", 0))
	}
	x, ok := t.shape.ownTransform()
	if !ok {
		return nil
	}
	x.Extent = drawing.Set(size)
	return t.shape.SetTransform(x)
}

// Cell is one place on the grid of a table.
type Cell struct {
	table       *Table
	node        markup.Node // a:tc
	row, column int
}

// Cell returns the cell at a place, or nil outside the grid.
func (t *Table) Cell(row, column int) *Cell {
	var tc markup.Node
	if g := t.listing(); row >= 0 && row < len(g.cells) {
		tc = at(g.cells[row], column)
	}
	if tc.IsZero() {
		return nil
	}
	return &Cell{t, tc, row, column}
}

// Node returns the a:tc element.
func (c *Cell) Node() markup.Node { return c.node }

// TextBody returns a view of the text of the cell.
func (c *Cell) TextBody() drawing.TextBody {
	return drawing.TextBody{Node: c.node.Child(nsA, "txBody")}
}

// Text returns the text of the cell, its paragraphs separated by line feeds and
// its line breaks as vertical tabs.
func (c *Cell) Text() string { return c.TextBody().Text() }

// SetText replaces the text of the cell, as [Shape.SetText] does.
func (c *Cell) SetText(text string) error {
	if err := c.table.writable(); err != nil {
		return err
	}
	body := c.node.Child(nsA, "txBody")
	if body.IsZero() {
		var err error
		if body, err = c.node.PrependXML(c.table.shape.surface.p.qualify(c.node, "<a:txBody><a:bodyPr/><a:lstStyle/><a:p/></a:txBody>")); err != nil {
			return err
		}
	}
	return c.table.shape.surface.p.setBodyText(body, text)
}

// Span returns how many rows and columns the cell covers: 1 and 1 unless it is
// merged, and 0 and 0 when another cell covers it.
func (c *Cell) Span() (rows, columns int) {
	if boolAttr(c.node, "hMerge", false) || boolAttr(c.node, "vMerge", false) {
		return 0, 0
	}
	return int(max(intAttr(c.node, "rowSpan", 1), 1)), int(max(intAttr(c.node, "gridSpan", 1), 1))
}

func (c *Cell) properties() markup.Node { return c.node.Child(nsA, "tcPr") }

// bodyProperties is what a:tcPr says about the text of the cell (ECMA-376 Part
// 1, 21.1.3.17).
func (c *Cell) bodyProperties() drawing.BodyProperties {
	var out drawing.BodyProperties
	n := c.properties()
	inset := func(name string) drawing.Opt[drawing.EMU] {
		if v, ok := n.Attr("", name); ok {
			if i, err := strconv.ParseInt(v, 10, 32); err == nil {
				return drawing.Set(drawing.EMU(i))
			}
		}
		return drawing.Opt[drawing.EMU]{}
	}
	out.InsetLeft, out.InsetRight, out.InsetTop, out.InsetBottom = inset("marL"), inset("marR"), inset("marT"), inset("marB")
	if v := attr(n, "anchor"); v != "" {
		out.Anchor = drawing.Set(v)
	}
	if v := attr(n, "vert"); v != "" {
		out.Vertical = drawing.Set(v)
	}
	return out
}

// Fill returns the fill written on the cell; an unset one is that of the table
// style.
func (c *Cell) Fill() drawing.Fill {
	for e := range c.properties().Elements() {
		if f := drawing.ParseFill(e); f.Kind != drawing.FillUnset {
			return f
		}
	}
	return drawing.Fill{}
}

// SetFill sets the fill of the cell; an unset fill leaves it to the table
// style.
func (c *Cell) SetFill(f drawing.Fill) error {
	if err := c.table.writable(); err != nil {
		return err
	}
	if f.Kind == drawing.PictureFill || f.Kind == drawing.GroupFill {
		return c.table.invalid("a cell fill set here cannot be a picture or group fill")
	}
	p := c.table.shape.surface.p
	n := c.properties()
	if n.IsZero() {
		if f.Kind == drawing.FillUnset {
			return nil
		}
		var err error
		if n, err = p.appendTo(c.node, "<a:tcPr/>"); err != nil {
			return err
		}
	}
	for e := range n.Elements() {
		if drawing.ParseFill(e).Kind != drawing.FillUnset {
			if err := e.Remove(); err != nil {
				return err
			}
		}
	}
	if f.Kind == drawing.FillUnset {
		return nil
	}
	for e := range n.Elements() {
		if e.Is(nsA, "headers") || e.Is(nsA, "extLst") {
			_, err := p.insertBefore(e, f.XML())
			return err
		}
	}
	_, err := p.appendTo(n, f.XML())
	return err
}

// region is a merged block of cells.
type region struct{ row, column, rows, columns int }

func (r region) overlaps(o region) bool {
	return r.row < o.row+o.rows && o.row < r.row+r.rows && r.column < o.column+o.columns && o.column < r.column+r.columns
}

// grid returns the cells by row, and fails when a row does not fill the grid.
func (t *Table) grid() ([][]markup.Node, error) {
	n := t.Columns()
	var out [][]markup.Node
	for _, tr := range t.rows() {
		cells := children(tr, "tc")
		if len(cells) != n {
			return nil, t.invalid("a row does not have a cell for every column")
		}
		out = append(out, cells)
	}
	return out, nil
}

func (t *Table) regions(grid [][]markup.Node) []region {
	var out []region
	for r, row := range grid {
		for c, tc := range row {
			rows, columns := (&Cell{node: tc}).Span()
			if rows > 1 || columns > 1 {
				out = append(out, region{r, c, min(rows, len(grid)-r), min(columns, len(row)-c)})
			}
		}
	}
	return out
}

// mark writes the merge attributes of every cell (ECMA-376 Part 1, 21.1.3.13).
func mark(grid [][]markup.Node, regions []region) error {
	for r, row := range grid {
		for c, tc := range row {
			want := map[string]int{}
			for _, g := range regions {
				if r < g.row || r >= g.row+g.rows || c < g.column || c >= g.column+g.columns {
					continue
				}
				if r == g.row && g.rows > 1 {
					want["rowSpan"] = g.rows
				}
				if c == g.column && g.columns > 1 {
					want["gridSpan"] = g.columns
				}
				if c > g.column {
					want["hMerge"] = 1
				}
				if r > g.row {
					want["vMerge"] = 1
				}
			}
			for _, name := range []string{"rowSpan", "gridSpan", "hMerge", "vMerge"} {
				v, ok := want[name]
				if !ok {
					tc.RemoveAttr("", name)
				} else if err := tc.SetAttr("", name, strconv.Itoa(v)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Merge joins a block of cells into one, whose text is that of all of them.
// The block may not overlap a merged cell.
func (t *Table) Merge(row, column, rows, columns int) error {
	if err := t.writable(); err != nil {
		return err
	}
	grid, err := t.grid()
	if err != nil {
		return err
	}
	if row < 0 || column < 0 || rows < 1 || columns < 1 || rows > len(grid)-row || columns > t.Columns()-column {
		return t.invalid("the block is not on the grid")
	}
	block := region{row, column, rows, columns}
	regions := t.regions(grid)
	if slices.ContainsFunc(regions, block.overlaps) {
		return t.invalid("the block overlaps a merged cell")
	}
	origin := t.Cell(row, column)
	text := []string{}
	if s := origin.Text(); s != "" {
		text = append(text, s)
	}
	for r := row; r < row+rows; r++ {
		for c := column; c < column+columns; c++ {
			if cell := t.Cell(r, c); (r != row || c != column) && cell.Text() != "" {
				text = append(text, cell.Text())
				if err := cell.SetText(""); err != nil {
					return err
				}
			}
		}
	}
	if joined := strings.Join(text, "\n"); joined != origin.Text() {
		if err := origin.SetText(joined); err != nil {
			return err
		}
	}
	return mark(grid, append(regions, block))
}

// Split undoes the merge the cell is the origin of.
func (c *Cell) Split() error {
	if err := c.table.writable(); err != nil {
		return err
	}
	grid, err := c.table.grid()
	if err != nil {
		return err
	}
	regions := c.table.regions(grid)
	i := slices.IndexFunc(regions, func(g region) bool { return g.row == c.row && g.column == c.column })
	if i < 0 {
		return nil
	}
	return mark(grid, slices.Delete(regions, i, i+1))
}

// emptyLike writes an empty cell with the formatting of another.
func emptyLike(tc markup.Node) string {
	var pPr, end string
	first := tc.Child(nsA, "txBody").Child(nsA, "p")
	if n := first.Child(nsA, "pPr"); !n.IsZero() {
		pPr = string(n.XML())
	}
	if n := first.Child(nsA, "r").Child(nsA, "rPr"); !n.IsZero() {
		end = renamed(n, "endParaRPr")
	} else if n := first.Child(nsA, "endParaRPr"); !n.IsZero() {
		end = string(n.XML())
	}
	props := "<a:tcPr/>"
	if n := tc.Child(nsA, "tcPr"); !n.IsZero() {
		props = string(n.XML())
	}
	return "<a:tc><a:txBody><a:bodyPr/><a:lstStyle/><a:p>" + pPr + end + "</a:p></a:txBody>" + props + "</a:tc>"
}

// renamed returns the XML of an element under another local name.
func renamed(n markup.Node, local string) string {
	s := string(n.XML())
	old, name := n.QName(), local
	if prefix := n.Prefix(); prefix != "" {
		name = prefix + ":" + local
	}
	s = "<" + name + strings.TrimPrefix(s, "<"+old)
	if rest, ok := strings.CutSuffix(s, "</"+old+">"); ok {
		s = rest + "</" + name + ">"
	}
	return s
}

// InsertRow adds an empty row before the row at index, or after the last one
// when index is the number of rows. It is formatted like the row above it, and
// a merged cell it falls inside grows.
func (t *Table) InsertRow(index int) error {
	if err := t.writable(); err != nil {
		return err
	}
	grid, err := t.grid()
	if err != nil {
		return err
	}
	if index < 0 || index > len(grid) || len(grid) == 0 || len(grid) >= maxTableSide {
		return t.invalid("a row cannot be added there")
	}
	regions := t.regions(grid)
	rows := t.rows()
	like := max(index-1, 0)
	var b strings.Builder
	b.WriteString(`<a:tr h="` + strconv.FormatInt(int64(t.RowHeight(like)), 10) + `">`)
	for _, tc := range grid[like] {
		b.WriteString(emptyLike(tc))
	}
	b.WriteString("</a:tr>")
	p := t.shape.surface.p
	var added markup.Node
	if index < len(rows) {
		added, err = p.insertBefore(rows[index], b.String())
	} else {
		added, err = rows[len(rows)-1].InsertXMLAfter(p.qualify(t.node, b.String()))
	}
	if err != nil {
		return err
	}
	for i, g := range regions {
		if g.row >= index {
			regions[i].row++
		} else if g.row+g.rows > index {
			regions[i].rows++
		}
	}
	if err := mark(slices.Insert(grid, index, children(added, "tc")), regions); err != nil {
		return err
	}
	return t.fit()
}

// moveText gives a cell the text of one that is about to go.
func moveText(from, to markup.Node) error {
	a, b := from.Child(nsA, "txBody"), to.Child(nsA, "txBody")
	if a.IsZero() || b.IsZero() {
		return nil
	}
	_, err := b.ReplaceXML(string(a.XML()))
	return err
}

// DeleteRow removes a row. A merged cell that covers it shrinks. The last row
// cannot be removed; remove the shape instead.
func (t *Table) DeleteRow(index int) error {
	if err := t.writable(); err != nil {
		return err
	}
	grid, err := t.grid()
	if err != nil {
		return err
	}
	if index < 0 || index >= len(grid) || len(grid) == 1 {
		return t.invalid("that row cannot be removed")
	}
	regions := t.regions(grid)
	for i, g := range regions {
		switch {
		case g.row > index:
			regions[i].row--
		case g.row+g.rows > index:
			if g.row == index && g.rows > 1 {
				if err := moveText(grid[index][g.column], grid[index+1][g.column]); err != nil {
					return err
				}
			}
			regions[i].rows--
		}
	}
	if err := t.rows()[index].Remove(); err != nil {
		return err
	}
	regions = slices.DeleteFunc(regions, func(g region) bool { return g.rows == 0 || g.rows == 1 && g.columns == 1 })
	if err := mark(slices.Delete(grid, index, index+1), regions); err != nil {
		return err
	}
	return t.fit()
}

// InsertColumn adds an empty column before the column at index, or after the
// last one when index is the number of columns. It is as wide as, and formatted
// like, the column before it, and a merged cell it falls inside grows.
func (t *Table) InsertColumn(index int) error {
	if err := t.writable(); err != nil {
		return err
	}
	grid, err := t.grid()
	if err != nil {
		return err
	}
	cols := t.columns()
	if index < 0 || index > len(cols) || len(cols) == 0 || len(cols) >= maxTableSide {
		return t.invalid("a column cannot be added there")
	}
	regions := t.regions(grid)
	like := max(index-1, 0)
	p := t.shape.surface.p
	insert := func(list []markup.Node, xml string) (markup.Node, error) {
		if index < len(list) {
			return p.insertBefore(list[index], xml)
		}
		last := list[len(list)-1]
		return last.InsertXMLAfter(p.qualify(last.Parent(), xml))
	}
	if _, err := insert(cols, `<a:gridCol w="`+strconv.FormatInt(int64(t.ColumnWidth(like)), 10)+`"/>`); err != nil {
		return err
	}
	for r := range grid {
		tc, err := insert(grid[r], emptyLike(grid[r][like]))
		if err != nil {
			return err
		}
		grid[r] = slices.Insert(grid[r], index, tc)
	}
	for i, g := range regions {
		if g.column >= index {
			regions[i].column++
		} else if g.column+g.columns > index {
			regions[i].columns++
		}
	}
	if err := mark(grid, regions); err != nil {
		return err
	}
	return t.fit()
}

// DeleteColumn removes a column. A merged cell that covers it shrinks. The last
// column cannot be removed.
func (t *Table) DeleteColumn(index int) error {
	if err := t.writable(); err != nil {
		return err
	}
	grid, err := t.grid()
	if err != nil {
		return err
	}
	cols := t.columns()
	if index < 0 || index >= len(cols) || len(cols) == 1 {
		return t.invalid("that column cannot be removed")
	}
	regions := t.regions(grid)
	for i, g := range regions {
		switch {
		case g.column > index:
			regions[i].column--
		case g.column+g.columns > index:
			if g.column == index && g.columns > 1 {
				if err := moveText(grid[g.row][index], grid[g.row][index+1]); err != nil {
					return err
				}
			}
			regions[i].columns--
		}
	}
	// The cells are listed again: moving text has replaced some bodies.
	if grid, err = t.grid(); err != nil {
		return err
	}
	if err := cols[index].Remove(); err != nil {
		return err
	}
	for r := range grid {
		if err := grid[r][index].Remove(); err != nil {
			return err
		}
		grid[r] = slices.Delete(grid[r], index, index+1)
	}
	regions = slices.DeleteFunc(regions, func(g region) bool { return g.columns == 0 || g.rows == 1 && g.columns == 1 })
	if err := mark(grid, regions); err != nil {
		return err
	}
	return t.fit()
}
