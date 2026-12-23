package document

import (
	"math"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// maxColumns is the most columns Word accepts in a table.
const maxColumns = 63

// AddTable appends a table holding the given rows of cell texts, in the Table
// Grid style, with columns of equal width that span the text width of the last
// section. Short rows are filled with empty cells. It fails with
// [diag.ErrInvalid] for no rows, no columns or more than 63.
func (c container) AddTable(rows [][]string) (Table, error) {
	fragment, style, err := c.tableXML(rows)
	if err != nil {
		return Table{}, err
	}
	t := writer(c.node)
	var last markup.Node
	for b := range c.Blocks() {
		last = b.Node()
	}
	if sameStyle(last, style) {
		if _, err := c.appendBlock(t.el("p", "")); err != nil {
			return Table{}, err
		}
	}
	n, err := c.appendBlock(fragment)
	if err != nil {
		return Table{}, err
	}
	// A cell ends with a paragraph.
	if isW(c.node, "tc") {
		if _, err := c.appendBlock(t.el("p", "")); err != nil {
			return Table{}, err
		}
	}
	return Table{c.d, c.part, n}, nil
}

// blockAt returns the elements of the blocks and checks that i is a place
// among them or just after them.
func (c container) blockAt(i int) ([]markup.Node, error) {
	var blocks []markup.Node
	for b := range c.Blocks() {
		blocks = append(blocks, b.Node())
	}
	if i < 0 || i > len(blocks) {
		return nil, invalid("docx.block-index", "no block "+itoa(i))
	}
	return blocks, nil
}

// InsertParagraph inserts a paragraph holding text, without formatting, before
// the block that [Story.Blocks] yields i-th; i equal to the number of blocks
// appends. Tabs, line feeds and form feeds in text become tabs, line breaks and
// page breaks.
func (c container) InsertParagraph(i int, text string) (Paragraph, error) {
	blocks, err := c.blockAt(i)
	if err != nil {
		return Paragraph{}, err
	}
	if i == len(blocks) {
		return c.AddParagraph(text)
	}
	n, err := blocks[i].InsertXMLBefore(writer(c.node).paragraph(text, ""))
	if err != nil {
		return Paragraph{}, err
	}
	return Paragraph{c.d, c.part, n}, nil
}

// InsertTable is [Story.AddTable] before the i-th block; i equal to the number
// of blocks appends. An empty paragraph keeps the table apart from a table of
// the same style it would otherwise touch.
func (c container) InsertTable(i int, rows [][]string) (Table, error) {
	blocks, err := c.blockAt(i)
	if err != nil {
		return Table{}, err
	}
	if i == len(blocks) {
		return c.AddTable(rows)
	}
	fragment, style, err := c.tableXML(rows)
	if err != nil {
		return Table{}, err
	}
	empty := writer(c.node).el("p", "")
	if i > 0 && sameStyle(blocks[i-1], style) {
		if _, err := blocks[i].InsertXMLBefore(empty); err != nil {
			return Table{}, err
		}
	}
	n, err := blocks[i].InsertXMLBefore(fragment)
	if err != nil {
		return Table{}, err
	}
	if sameStyle(blocks[i], style) {
		if _, err := blocks[i].InsertXMLBefore(empty); err != nil {
			return Table{}, err
		}
	}
	return Table{c.d, c.part, n}, nil
}

// sameStyle reports a table of the style. Tables of one style with no
// paragraph between them are one table (ECMA-376 Part 1, 17.4.37).
func sameStyle(n markup.Node, style string) bool {
	if !isW(n, "tbl") {
		return false
	}
	id, _ := childVal(child(n, "tblPr"), "tblStyle")
	return id == style
}

// Remove deletes the table. A table cell that would no longer end with a
// paragraph gets an empty one.
func (t Table) Remove() error {
	parent := t.node.Parent()
	if err := t.d.removeNode(t.part, t.node); err != nil {
		return err
	}
	if !isW(parent, "tc") {
		return nil
	}
	var last markup.Node
	for c := range parent.Elements() {
		last = c
	}
	if isW(last, "p") {
		return nil
	}
	_, err := parent.AppendXML(writer(parent).el("p", ""))
	return err
}

// tableXML builds a new table and adds the style it uses.
func (c container) tableXML(rows [][]string) (xml, styleID string, err error) {
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	if cols == 0 || cols > maxColumns {
		return "", "", invalid("docx.table", "a table has one to 63 columns and at least one row")
	}
	style, err := c.d.Styles().AddBuiltIn("Table Grid")
	if err != nil {
		return "", "", err
	}
	width := Twips(9360)
	if sections, err := c.d.Sections(); err == nil && len(sections) > 0 {
		s := sections[len(sections)-1].Setup()
		if w := s.Width - s.Margins.Left - s.Margins.Right - s.Margins.Gutter; w > 0 {
			width = w
		}
	}
	col := itoa(max(int(width)/cols, 1))
	t := writer(c.node)
	var grid, body strings.Builder
	for range cols {
		grid.WriteString(t.el("gridCol", "", "w", col))
	}
	for _, r := range rows {
		var cells strings.Builder
		for i := range cols {
			text := ""
			if i < len(r) {
				text = r[i]
			}
			cells.WriteString(t.el("tc", t.el("tcPr", t.el("tcW", "", "w", col, "type", "dxa"))+t.paragraph(text, "")))
		}
		body.WriteString(t.el("tr", cells.String()))
	}
	tblPr := t.el("tblPr", t.el("tblStyle", "", "val", style.ID)+t.el("tblW", "", "w", "0", "type", "auto")+
		t.el("tblLook", "", "val", "04A0", "firstRow", "1", "lastRow", "0", "firstColumn", "1", "lastColumn", "0", "noHBand", "0", "noVBand", "1"))
	return t.el("tbl", tblPr+t.el("tblGrid", grid.String())+body.String()), style.ID, nil
}

// xmlWithout returns the XML of the children of n, leaving out those named.
func xmlWithout(n markup.Node, names ...string) string {
	var b strings.Builder
	for c := range n.Elements() {
		if !slices.Contains(names, wName(c)) {
			b.Write(c.XML())
		}
	}
	return b.String()
}

// place is a stored cell and the grid columns it takes in its row.
type place struct {
	node       markup.Node
	start, end int
}

func places(row markup.Node) (cells []place, before, after int) {
	trPr := child(row, "trPr")
	before, after = span(trPr, "gridBefore", 0), span(trPr, "gridAfter", 0)
	col := before
	for _, n := range cellNodes(row) {
		w := span(child(n, "tcPr"), "gridSpan", 1)
		cells = append(cells, place{n, col, col + w})
		col += w
	}
	return cells, before, after
}

func setTrPr(row markup.Node, local string, v int) error {
	trPr := row.Child(nsW, "trPr")
	if v == 0 {
		return removeAll(trPr, local)
	}
	if trPr.IsZero() {
		return nil
	}
	return replaceChild(trPr, trPrOrder, local, writer(row).el(local, "", "val", itoa(v)))
}

func setSpan(cell markup.Node, width int) error {
	tcPr, err := ensureFirst(cell, "tcPr")
	if err != nil {
		return err
	}
	if width <= 1 {
		return removeAll(tcPr, "gridSpan")
	}
	return replaceChild(tcPr, tcPrOrder, "gridSpan", writer(cell).el("gridSpan", "", "val", itoa(width)))
}

// setVMerge sets the vertical merge of a cell: "restart", "continue" or "" for
// none.
func setVMerge(cell markup.Node, state string) error {
	tcPr, err := ensureFirst(cell, "tcPr")
	if err != nil {
		return err
	}
	fragment := ""
	switch t := writer(cell); state {
	case "restart":
		fragment = t.el("vMerge", "", "val", "restart")
	case "continue":
		fragment = t.el("vMerge", "")
	}
	return replaceChild(tcPr, tcPrOrder, "vMerge", fragment)
}

// InsertRow inserts a row before the row at index, or after the last one when
// index is the number of rows. The new row is formatted like the one above it
// (the first row, at the top) and its cells are empty. A vertical merge that
// the insertion splits goes on through the new row.
func (t Table) InsertRow(index int) error {
	rows := t.rowNodes()
	if index < 0 || index > len(rows) || len(rows) == 0 {
		return invalid("docx.table", "no such row")
	}
	source := rows[max(index-1, 0)]
	grid := t.Logical()
	w := writer(t.node)
	var b strings.Builder
	for _, c := range source.Child(nsW, "tblPrEx").XML() {
		b.WriteByte(c)
	}
	if trPr := child(source, "trPr"); !trPr.IsZero() {
		if inner := xmlWithout(trPr, "ins", "del", "trPrChange"); inner != "" {
			b.WriteString(w.el("trPr", inner))
		}
	}
	cells, _, _ := places(source)
	for _, c := range cells {
		tcPr := child(c.node, "tcPr")
		props := ""
		if !tcPr.IsZero() {
			var parts []string
			for n := range tcPr.Elements() {
				switch wName(n) {
				case "vMerge", "cellIns", "cellDel", "cellMerge", "tcPrChange":
				default:
					parts = append(parts, string(n.XML()))
				}
			}
			// The merge continues where the cells above and below are one.
			up, ok1 := grid.At(index-1, c.start)
			down, ok2 := grid.At(index, c.start)
			if ok1 && ok2 && up.Node() == down.Node() {
				at := 0
				for at < len(parts) && !strings.Contains(parts[at], ":tcBorders") && !strings.Contains(parts[at], ":shd") &&
					!strings.Contains(parts[at], ":vAlign") {
					at++
				}
				parts = slices.Insert(parts, at, w.el("vMerge", ""))
			}
			props = w.el("tcPr", strings.Join(parts, ""))
		}
		pPr := ""
		for p := range t.cell(c.node).Paragraphs() {
			if n := p.pPr(); !n.IsZero() {
				if inner := xmlWithout(n, "sectPr", "pPrChange"); inner != "" {
					pPr = w.el("pPr", inner)
				}
			}
			break
		}
		b.WriteString(w.el("tc", props+w.el("p", pPr)))
	}
	row := w.el("tr", b.String())
	var err error
	if index == 0 {
		_, err = rows[0].InsertXMLBefore(row)
	} else {
		_, err = rows[index-1].InsertXMLAfter(row)
	}
	return err
}

// DeleteRow removes a row. A merged cell that started there starts in the next
// row. The only row cannot be removed.
func (t Table) DeleteRow(index int) error {
	rows := t.rowNodes()
	if index < 0 || index >= len(rows) || len(rows) == 1 {
		return invalid("docx.table", "no such row, or the only one")
	}
	grid := t.Logical()
	cells, _, _ := places(rows[index])
	for _, c := range cells {
		region, ok := grid.At(index, c.start)
		if !ok || region.Node() != c.node || region.Rows < 2 {
			continue
		}
		next, _, _ := places(rows[index+1])
		for _, n := range next {
			if n.start == c.start {
				state := "restart"
				if region.Rows == 2 {
					state = ""
				}
				if err := setVMerge(n.node, state); err != nil {
					return err
				}
			}
		}
	}
	return t.d.removeNode(t.part, rows[index])
}

func (t Table) gridCols() []markup.Node {
	var out []markup.Node
	for c := range kids(child(t.node, "tblGrid")) {
		if isW(c, "gridCol") {
			out = append(out, c)
		}
	}
	return out
}

// maxWidth is the widest a column is made: 22 inches, the widest page Word
// takes.
const maxWidth = 31680

// ColumnWidth returns the width of a column as the grid of the table declares
// it, zero when it declares none.
func (t Table) ColumnWidth(column int) Twips {
	if grid := t.Grid(); column >= 0 && column < len(grid) {
		return grid[column]
	}
	return 0
}

// SetColumnWidth sets the width of a grid column, from zero; [Table.Grid]
// reads the widths. The grid and the cells are kept in step: every cell that
// covers the column, merged ones included, gets the sum of the widths of its
// columns as its preferred width, and so does the table where it states a
// width. A grid that does not have a column for every place of the table is
// completed with columns as wide as the average of those it has.
//
// Word may still widen a column whose content does not fit, unless the table
// has a fixed layout ([TableProperties.FixedLayout]).
func (t Table) SetColumnWidth(column int, width Twips) error {
	columns := t.Logical().Columns
	if column < 0 || column >= columns {
		return invalid("docx.table", "no such column")
	}
	if width <= 0 || width > maxWidth {
		return invalid("docx.table", "a column is wider than nothing and at most 22 inches")
	}
	if columns > maxColumns {
		return invalid("docx.table", "the table has more columns than Word takes")
	}
	if err := t.completeGrid(columns); err != nil {
		return err
	}
	if err := t.gridCols()[column].SetAttr(nsW, "w", itoa(int(width))); err != nil {
		return err
	}
	widths := t.Grid()
	sum := func(from, to int) int {
		total := 0
		for _, v := range widths[max(from, 0):min(max(to, 0), len(widths))] {
			total += int(v)
		}
		return total
	}
	for _, row := range t.rowNodes() {
		cells, before, after := places(row)
		for _, c := range cells {
			if column < c.start || column >= c.end {
				continue
			}
			if err := t.cell(c.node).SetFormat(CellProperties{Width: Set(Width{"dxa", sum(c.start, c.end)})}); err != nil {
				return err
			}
		}
		// The room left before and after the cells of a row.
		end := before
		if len(cells) > 0 {
			end = cells[len(cells)-1].end
		}
		trPr := child(row, "trPr")
		for _, side := range []struct {
			local    string
			from, to int
		}{{"wBefore", 0, before}, {"wAfter", end, end + after}} {
			n := child(trPr, side.local)
			if n.IsZero() || column < side.from || column >= side.to || attrS(n, "type") != "dxa" {
				continue
			}
			if err := n.SetAttr(nsW, "w", itoa(sum(side.from, side.to))); err != nil {
				return err
			}
		}
	}
	switch stated := t.Direct().Width.Value; stated.Type {
	case "dxa":
		return t.SetFormat(TableProperties{Width: Set(Width{"dxa", sum(0, len(widths))})})
	case "pct":
		// A share of the page no longer says what the columns do.
		return t.SetFormat(TableProperties{Width: Set(Width{Type: "auto"})})
	}
	return nil
}

// completeGrid gives the grid at least a number of columns.
func (t Table) completeGrid(columns int) error {
	cols := t.gridCols()
	if len(cols) >= columns {
		return nil
	}
	total, stated := 0, 0
	for _, v := range t.Grid() {
		if v > 0 {
			total, stated = total+int(v), stated+1
		}
	}
	// An inch, where no column says how wide it is.
	average := 1440
	if stated > 0 {
		average = min(total/stated, maxWidth)
	}
	w := writer(t.node)
	grid := child(t.node, "tblGrid")
	if grid.IsZero() {
		tblPr, err := ensureFirst(t.node, "tblPr")
		if err != nil {
			return err
		}
		if _, err := tblPr.InsertXMLAfter(w.el("tblGrid", "")); err != nil {
			return err
		}
		grid = child(t.node, "tblGrid")
	}
	add := strings.Repeat(w.el("gridCol", "", "w", itoa(average)), columns-len(cols))
	// The record of an earlier grid stays last (ECMA-376 Part 1, 17.4.49).
	if change := child(grid, "tblGridChange"); !change.IsZero() {
		_, err := change.InsertXMLBefore(add)
		return err
	}
	_, err := grid.AppendXML(add)
	return err
}

// InsertColumn inserts a grid column before the column, or after the last one
// when column is the number of columns. Cells that span the place grow wider;
// elsewhere rows gain an empty cell.
func (t Table) InsertColumn(column int) error {
	grid := t.Logical()
	if column < 0 || column > grid.Columns || grid.Columns >= maxColumns {
		return invalid("docx.table", "no such column, or the table is full")
	}
	w := writer(t.node)
	cols := t.gridCols()
	width := "0"
	if len(cols) > 0 {
		width = attrS(cols[min(max(column-1, 0), len(cols)-1)], "w")
	}
	for _, row := range t.rowNodes() {
		cells, before, after := places(row)
		if column < before {
			if err := setTrPr(row, "gridBefore", before+1); err != nil {
				return err
			}
			continue
		}
		at := slices.IndexFunc(cells, func(c place) bool { return column < c.end })
		switch {
		case at >= 0 && cells[at].start < column:
			if err := setSpan(cells[at].node, cells[at].end-cells[at].start+1); err != nil {
				return err
			}
		case at < 0 && len(cells) > 0 && column > cells[len(cells)-1].end:
			if err := setTrPr(row, "gridAfter", after+1); err != nil {
				return err
			}
		default:
			cell := w.el("tc", w.el("tcPr", w.el("tcW", "", "w", width, "type", "dxa"))+w.el("p", ""))
			var err error
			switch {
			case at >= 0:
				_, err = cells[at].node.InsertXMLBefore(cell)
			case len(cells) > 0:
				_, err = cells[len(cells)-1].node.InsertXMLAfter(cell)
			default:
				_, err = row.AppendXML(cell)
			}
			if err != nil {
				return err
			}
		}
	}
	col := w.el("gridCol", "", "w", width)
	switch {
	case column < len(cols):
		_, err := cols[column].InsertXMLBefore(col)
		return err
	case len(cols) > 0:
		_, err := cols[len(cols)-1].InsertXMLAfter(col)
		return err
	}
	return nil
}

// DeleteColumn removes a grid column: cells that span it grow narrower and
// cells that cover only it are removed. The only column cannot be removed.
func (t Table) DeleteColumn(column int) error {
	grid := t.Logical()
	if column < 0 || column >= grid.Columns || grid.Columns == 1 {
		return invalid("docx.table", "no such column, or the only one")
	}
	for _, row := range t.rowNodes() {
		cells, before, after := places(row)
		if column < before {
			if err := setTrPr(row, "gridBefore", before-1); err != nil {
				return err
			}
			continue
		}
		at := slices.IndexFunc(cells, func(c place) bool { return column < c.end })
		var err error
		switch {
		case at < 0:
			if after > 0 {
				err = setTrPr(row, "gridAfter", after-1)
			}
		case cells[at].end-cells[at].start > 1:
			err = setSpan(cells[at].node, cells[at].end-cells[at].start-1)
		case len(cells) == 1:
			err = t.d.removeNode(t.part, row)
		default:
			err = t.d.removeNode(t.part, cells[at].node)
		}
		if err != nil {
			return err
		}
	}
	if cols := t.gridCols(); column < len(cols) {
		return cols[column].Remove()
	}
	return nil
}

// Merge joins a block of grid positions, rows high and columns wide with its
// top-left corner at row and column, into one cell. The content of the cells is
// kept, in reading order. It fails with [diag.ErrInvalid] if rows or columns is
// less than 1, the block cuts through a merged cell or a row does not fill it.
func (t Table) Merge(row, column, rows, columns int) error {
	grid := t.Logical()
	bad := invalid("docx.table-merge", "the rectangle does not consist of whole cells")
	if row < 0 || column < 0 || rows < 1 || columns < 1 || rows > grid.Rows()-row || columns > math.MaxInt-column {
		return bad
	}
	lastRow, lastColumn := row+rows-1, column+columns-1
	for r := row; r <= lastRow; r++ {
		for c := column; c <= lastColumn; {
			cell, ok := grid.At(r, c)
			if !ok || cell.Row < row || cell.Column < column || cell.Row+cell.Rows > lastRow+1 || cell.Column+cell.Columns > lastColumn+1 {
				return bad
			}
			c = cell.Column + cell.Columns
		}
	}
	nodes := t.rowNodes()
	var anchor markup.Node
	for r := row; r <= lastRow; r++ {
		cells, _, _ := places(nodes[r])
		var keep markup.Node
		for _, c := range cells {
			if c.start < column || c.end > lastColumn+1 {
				continue
			}
			if keep.IsZero() {
				keep = c.node
				if anchor.IsZero() {
					anchor = keep
					continue
				}
			}
			// Move what the cell says to the anchor.
			for n := range c.node.Elements() {
				if isW(n, "tcPr") || isW(n, "p") && t.cell(c.node).empty(n) {
					continue
				}
				if t.cell(anchor).Text() == "" {
					for a := range anchor.Elements() {
						if isW(a, "p") && t.cell(anchor).empty(a) {
							if err := a.Remove(); err != nil {
								return err
							}
						}
					}
				}
				if err := anchor.AppendChild(n); err != nil {
					return err
				}
			}
			if c.node != keep {
				if err := c.node.Remove(); err != nil {
					return err
				}
				continue
			}
			for n := range keep.Elements() {
				if !isW(n, "tcPr") {
					if err := n.Remove(); err != nil {
						return err
					}
				}
			}
			if _, err := keep.AppendXML(writer(keep).el("p", "")); err != nil {
				return err
			}
		}
		if err := setSpan(keep, lastColumn-column+1); err != nil {
			return err
		}
		state := ""
		if lastRow > row {
			state = "continue"
			if r == row {
				state = "restart"
			}
		}
		if err := setVMerge(keep, state); err != nil {
			return err
		}
	}
	for c := range anchor.Elements() {
		if isW(c, "p") {
			return nil
		}
	}
	_, err := anchor.AppendXML(writer(anchor).el("p", ""))
	return err
}

// empty reports whether a paragraph holds no content.
func (c Cell) empty(p markup.Node) bool {
	for n := range p.Elements() {
		if !isW(n, "pPr") {
			return false
		}
	}
	return true
}
