package pages

import (
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// maxColumns bounds the grid of a table; Word allows 63.
const maxColumns = 1024

// edge is one side of a cell.
type edge struct {
	width layout.Length
	color string
	// style is the number of the line style, which weighs it in a conflict.
	style int
	// own is a border the cell itself states.
	own bool
}

// The numbers of the border styles ([MS-OI29500] 2.1.169).
var borderNumbers = map[string]int{
	"single": 1, "thick": 2, "double": 3, "dotted": 4, "dashed": 5, "dotDash": 6, "dotDotDash": 7, "triple": 8,
	"thinThickSmallGap": 9, "thickThinSmallGap": 10, "thinThickThinSmallGap": 11, "thinThickMediumGap": 12,
	"thickThinMediumGap": 13, "thinThickThinMediumGap": 14, "thinThickLargeGap": 15, "thickThinLargeGap": 16,
	"thinThickThinLargeGap": 17, "wave": 18, "doubleWave": 19, "dashSmallGap": 20, "dashDotStroked": 21,
	"threeDEmboss": 22, "threeDEngrave": 23, "outset": 24, "inset": 25,
}

func deletedRow(row markup.Node) bool {
	space := row.NamespaceURI()
	return !row.Child(space, "trPr").Child(space, "del").IsZero()
}

func edgeOf(b document.Border, own bool) edge {
	if !b.Visible() {
		return edge{own: own}
	}
	n := borderNumbers[b.Style]
	if n == 0 {
		n = 1
	}
	return edge{width: borderWidth(b), color: borderColor(b), style: n, own: own}
}

func darkness(c string) int {
	if len(c) != 6 {
		return 0
	}
	v := func(i int) int {
		n := 0
		for _, r := range c[i : i+2] {
			n *= 16
			switch {
			case r <= '9':
				n += int(r - '0')
			case r <= 'F':
				n += int(r-'A') + 10
			default:
				n += int(r-'a') + 10
			}
		}
		return n
	}
	return v(0) + v(4) + 2*v(2)
}

// stronger is the border drawn where two cells meet: one a cell states beats one
// of the table, then the heavier, the earlier style and the darker colour.
func stronger(a, b edge) edge {
	wa, wb := a.width*layout.Length(a.style), b.width*layout.Length(b.style)
	switch {
	case a.own != b.own:
		if b.own {
			return b
		}
	case wa != wb:
		if wb > wa {
			return b
		}
	case a.style != b.style:
		if b.style < a.style {
			return b
		}
	case darkness(b.color) < darkness(a.color):
		return b
	}
	return a
}

const (
	sideTop = iota
	sideLeft
	sideBottom
	sideRight
)

type tableCell struct {
	row, column, rows, columns                       int
	width                                            document.Width
	marginTop, marginLeft, marginBottom, marginRight layout.Length
	fill, valign                                     string
	edges                                            [4]edge
	blocks                                           []block
}

type tableRow struct {
	deleted                  bool
	index                    int
	height                   layout.Length
	exact, header, cantSplit bool
	cells                    []*tableCell
}

type tableBlock struct {
	table  document.Table
	format document.TableFormat
	grid   []layout.Length
	cols   int
	rows   []*tableRow
	mode   int
	// float places a floating table, nil for one in the flow.
	float *tableFloat
	// at finds the cell that covers a grid position.
	at map[[2]int]*tableCell

	measured   bool
	minW, maxW []layout.Length
	layouts    map[layout.Length]*tableLayout
}

func (*tableBlock) isBlock() {}

func (b *builder) table(t document.Table, depth int) (*tableBlock, error) {
	tb := &tableBlock{table: t, format: t.Format(), mode: b.settings.CompatibilityMode, at: map[[2]int]*tableCell{}, layouts: map[layout.Length]*tableLayout{}}
	for _, w := range t.Grid() {
		if len(tb.grid) < maxColumns {
			tb.grid = append(tb.grid, clampTwips(w, 0, maxPage))
		}
	}
	for r := range t.Rows() {
		p := r.Direct()
		row := &tableRow{index: len(tb.rows), header: p.Header.Or(false), cantSplit: p.CantSplit.Or(false), exact: p.ExactHeight.Or(false)}
		if v, ok := p.Height.Get(); ok {
			row.height = clampTwips(v, 0, maxPage)
		}
		// A row deleted as a tracked change is not in the accepted reading.
		row.deleted = deletedRow(r.Node())
		tb.rows = append(tb.rows, row)
	}
	if depth == 1 && b.inBody() {
		tb.float = floatingTable(t)
	}
	grid := t.Logical()
	tb.cols = min(max(grid.Columns, len(tb.grid), 1), maxColumns)
	budget := 1 << 20 // grid positions
	for lc := range grid.Cells() {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		if lc.Row >= len(tb.rows) || lc.Column >= tb.cols || tb.rows[lc.Row].deleted {
			continue
		}
		f := lc.Format()
		d := lc.Direct().Borders
		c := &tableCell{
			row: lc.Row, column: lc.Column, rows: max(1, min(lc.Rows, len(tb.rows)-lc.Row)), columns: max(1, min(lc.Columns, tb.cols-lc.Column)),
			width: f.Width, fill: rgb(f.Fill), valign: f.VerticalAlign,
			marginTop: max(0, twips(f.MarginTop)), marginLeft: max(0, twips(f.MarginLeft)),
			marginBottom: max(0, twips(f.MarginBottom)), marginRight: max(0, twips(f.MarginRight)),
		}
		if f.TextDirection != "lrTb" {
			b.note("layout.table-text-direction")
		}
		c.edges = [4]edge{edgeOf(f.BorderTop, d.Top.IsSet()), edgeOf(f.BorderLeft, d.Left.IsSet()),
			edgeOf(f.BorderBottom, d.Bottom.IsSet()), edgeOf(f.BorderRight, d.Right.IsSet())}
		var content []document.Block
		for bl := range lc.Blocks() {
			content = append(content, bl)
		}
		var err error
		if c.blocks, err = b.blocks(content, 0, depth); err != nil {
			return nil, err
		}
		tb.rows[c.row].cells = append(tb.rows[c.row].cells, c)
		if budget -= c.rows * c.columns; budget < 0 {
			b.note("layout.table-truncated")
			break
		}
		for r := c.row; r < c.row+c.rows; r++ {
			for k := c.column; k < c.column+c.columns; k++ {
				tb.at[[2]int{r, k}] = c
			}
		}
	}
	return tb, nil
}

// preferred is the width a cell or table states, of which base is the whole.
func preferred(w document.Width, base layout.Length) layout.Length {
	switch w.Type {
	case "dxa":
		return layout.Length(max(0, min(w.Value, maxPage))) * twip
	case "pct":
		return layout.Length(mulDiv(int64(base/10), int64(max(0, min(w.Value, 50_000))), 500))
	}
	return 0
}

// padding is how far the content of a cell stands in from its sides.
func (c *tableCell) padding() (left, right layout.Length) {
	return max(c.marginLeft, c.edges[sideLeft].width/2), max(c.marginRight, c.edges[sideRight].width/2)
}

// measure finds what each column needs at least, and takes without wrapping.
func (t *tableBlock) measure() {
	if t.measured {
		return
	}
	t.measured = true
	t.minW, t.maxW = make([]layout.Length, t.cols), make([]layout.Length, t.cols)
	for pass := range 2 {
		for _, r := range t.rows {
			for _, c := range r.cells {
				if (c.columns > 1) != (pass == 1) {
					continue
				}
				var lo, hi layout.Length
				for _, bl := range c.blocks {
					switch b := bl.(type) {
					case *paraBlock:
						n, w := b.text().Widths()
						b.release()
						lo, hi = max(lo, n), max(hi, w)
					case *tableBlock:
						b.measure()
						var n, w layout.Length
						for i := range b.minW {
							n, w = n+b.minW[i], w+b.maxW[i]
						}
						lo, hi = max(lo, n), max(hi, w)
					}
				}
				l, rt := c.padding()
				lo, hi = min(lo+l+rt, maxPage*twip), min(hi+l+rt, maxPage*twip)
				if c.columns == 1 {
					t.minW[c.column], t.maxW[c.column] = max(t.minW[c.column], lo), max(t.maxW[c.column], hi)
					continue
				}
				for _, x := range []struct {
					want layout.Length
					cols []layout.Length
				}{{lo, t.minW}, {hi, t.maxW}} {
					var have layout.Length
					for k := c.column; k < c.column+c.columns; k++ {
						have += x.cols[k]
					}
					if x.want > have {
						for k := c.column; k < c.column+c.columns; k++ {
							x.cols[k] += (x.want - have) / layout.Length(c.columns)
						}
					}
				}
			}
		}
	}
}

// widths decides the widths of the columns in the room there is.
func (t *tableBlock) widths(room layout.Length) []layout.Length {
	n := t.cols
	stated := preferred(t.format.Width, room)
	base := stated
	if base == 0 {
		base = room
	}
	pref := make([]layout.Length, n)
	cellStates := false
	for _, r := range t.rows {
		for _, c := range r.cells {
			if v := preferred(c.width, base); v > 0 {
				cellStates = true
				if c.columns == 1 && pref[c.column] == 0 {
					pref[c.column] = v
				}
			}
		}
	}
	// A spanning cell gives its width to columns none of which states one, in
	// proportion to the grid.
	for _, r := range t.rows {
		for _, c := range r.cells {
			v := preferred(c.width, base)
			if c.columns == 1 || v == 0 {
				continue
			}
			var grid, have layout.Length
			for k := c.column; k < c.column+c.columns; k++ {
				have += pref[k]
				if k < len(t.grid) {
					grid += t.grid[k]
				}
			}
			if have > 0 {
				continue
			}
			for k := c.column; k < c.column+c.columns; k++ {
				if grid > 0 && k < len(t.grid) {
					pref[k] = share(v, t.grid[k], grid)
				} else if grid == 0 {
					pref[k] = v / layout.Length(c.columns)
				}
			}
		}
	}
	out := make([]layout.Length, n)
	if t.format.FixedLayout {
		var sum layout.Length
		for i := range out {
			switch {
			case pref[i] > 0:
				out[i] = pref[i]
			case i < len(t.grid):
				out[i] = t.grid[i]
			default:
				out[i] = base / layout.Length(n)
			}
			sum += out[i]
		}
		if stated > 0 && !cellStates && sum > 0 {
			for i := range out {
				out[i] = share(stated, out[i], sum)
			}
		}
		return out
	}

	t.measure()
	free := make([]bool, n)
	var sum layout.Length
	for i := range out {
		covered := t.maxW[i] > 0
		switch {
		case pref[i] > 0:
			out[i] = max(pref[i], t.minW[i])
		case covered:
			out[i], free[i] = t.maxW[i], true
		case i < len(t.grid):
			out[i], free[i] = t.grid[i], true
		}
		sum += out[i]
	}
	limit := stated
	if limit == 0 {
		limit = room
	}
	// Too wide: the columns that state nothing give way first.
	for _, stating := range []bool{false, true} {
		var spare layout.Length
		for i := range out {
			if free[i] != stating {
				spare += max(0, out[i]-t.minW[i])
			}
		}
		over := sum - limit
		if over <= 0 || spare <= 0 {
			continue
		}
		take := min(over, spare)
		for i := range out {
			if free[i] != stating {
				cut := share(take, max(0, out[i]-t.minW[i]), spare)
				out[i] -= cut
				sum -= cut
			}
		}
	}
	// Narrower than it states: the columns that state nothing grow.
	if stated > 0 && sum < stated {
		anyFree := false
		for i := range out {
			anyFree = anyFree || free[i]
		}
		var of layout.Length
		for i := range out {
			if free[i] || !anyFree {
				of += out[i]
			}
		}
		if of > 0 {
			extra := stated - sum
			for i := range out {
				if free[i] || !anyFree {
					out[i] += share(extra, out[i], of)
				}
			}
		}
	}
	return out
}

// share is total*part/whole, to the nearest hundred units.
func share(total, part, whole layout.Length) layout.Length {
	if whole < 100 {
		return 0
	}
	return layout.Length(mulDiv(int64(total/100), int64(part/100), int64(whole/100))) * 100
}

type cellLayout struct {
	*tableCell
	// x and w are the box of the cell, x from the table's left.
	x, w    layout.Length
	frags   []frag
	content layout.Length
	// draw are the borders the cell paints.
	draw [4]edge
}

type rowLayout struct {
	*tableRow
	height layout.Length
	// topB and bottomB are the room of the borders above and below.
	topB, bottomB layout.Length
	cells         []*cellLayout
	// span is the number of rows that must stay together from this one.
	span int
}

type tableLayout struct {
	block *tableBlock
	// x is the left of the table from the left of the text area.
	x, width layout.Length
	cols     []layout.Length
	// colX is where each column starts, and the last where the table ends.
	colX []layout.Length
	// rows holds the first laid rows; those after them are nil until asked
	// for, so that a long table is not all shaped before any of it is placed.
	rows []*rowLayout
	laid int
}

func (t *tableBlock) layout(room layout.Length) *tableLayout {
	if l := t.layouts[room]; l != nil {
		return l
	}
	l := &tableLayout{block: t, cols: t.widths(room)}
	t.layouts[room] = l
	l.colX = make([]layout.Length, t.cols+1)
	for i, w := range l.cols {
		l.colX[i+1] = l.colX[i] + w
	}
	l.width = l.colX[t.cols]
	switch t.format.Alignment {
	case document.AlignCenter:
		l.x = (room - l.width) / 2
	case document.AlignEnd:
		l.x = room - l.width
	default:
		l.x = twips(t.format.Indent)
		// Up to Word 2010 the text of the first column, not the table's edge,
		// stands at the margin.
		if t.mode <= 14 && len(t.rows) > 0 && len(t.rows[0].cells) > 0 {
			l.x -= t.rows[0].cells[0].marginLeft
		}
		if t.format.RightToLeft {
			l.x = room - l.width - l.x
		}
	}
	l.rows = make([]*rowLayout, len(t.rows))
	return l
}

// row lays out the table as far as row i and returns it.
func (l *tableLayout) row(i int) *rowLayout {
	for l.laid <= i {
		l.group()
	}
	return l.rows[i]
}

// all lays out the whole table and returns its rows.
func (l *tableLayout) all() []*rowLayout {
	for l.laid < len(l.rows) {
		l.group()
	}
	return l.rows
}

// group lays out the next rows that merged cells tie together: the height of
// none of them depends on a row outside.
func (l *tableLayout) group() {
	t, start := l.block, l.laid
	end := start + 1
	for r := start; r < end; r++ {
		for _, c := range t.rows[r].cells {
			end = max(end, r+c.rows)
		}
	}
	l.laid = end
	for r := start; r < end; r++ {
		l.rows[r] = t.layoutRow(l, r)
	}
	// A merged cell that needs more than its rows have makes the last of them
	// taller.
	for r := start; r < end; r++ {
		rl := l.rows[r]
		for _, c := range rl.cells {
			if c.rows == 1 {
				continue
			}
			var have layout.Length
			for _, x := range l.rows[r : r+c.rows] {
				have += x.height
			}
			if need := c.marginTop + c.content + c.marginBottom + rl.topB; need > have {
				if last := l.rows[r+c.rows-1]; !last.exact {
					last.height += need - have
				}
			}
		}
	}
	// Rows that a merged cell crosses stay together.
	for r := start; r < end; r++ {
		to := r + l.rows[r].span
		for k := r + 1; k < to; k++ {
			to = max(to, k+l.rows[k].span)
		}
		l.rows[r].span = to - r
	}
}

// layoutRow lays out the cells of row r at the widths of l.
func (t *tableBlock) layoutRow(l *tableLayout, r int) *rowLayout {
	row, colX, gap := t.rows[r], l.colX, max(0, twips(t.format.CellSpacing))
	rl := &rowLayout{tableRow: row, span: 1}
	for _, c := range row.cells {
		cl := &cellLayout{tableCell: c, x: colX[c.column], w: colX[c.column+c.columns] - colX[c.column], draw: c.edges}
		if t.format.RightToLeft {
			cl.x = l.width - cl.x - cl.w
		}
		// Without spacing, neighbours share one border.
		if gap == 0 {
			if n := t.at[[2]int{r, c.column - 1}]; n != nil {
				cl.draw[sideLeft] = stronger(n.edges[sideRight], c.edges[sideLeft])
			}
			if n := t.at[[2]int{r - 1, c.column}]; n != nil {
				cl.draw[sideTop] = stronger(n.edges[sideBottom], c.edges[sideTop])
			}
			if t.at[[2]int{r, c.column + c.columns}] != nil {
				cl.draw[sideRight] = edge{}
			}
			if t.at[[2]int{r + c.rows, c.column}] != nil {
				cl.draw[sideBottom] = edge{}
			}
			if t.format.RightToLeft {
				cl.draw[sideLeft], cl.draw[sideRight] = cl.draw[sideRight], cl.draw[sideLeft]
			}
		} else {
			cl.x += gap / 2
			cl.w = max(0, cl.w-gap)
		}
		left, right := c.padding()
		cl.frags, cl.content = stack(c.blocks, max(layout.Point, cl.w-left-right))
		// The lines are kept, not what they were made from.
		for _, bl := range c.blocks {
			if p, ok := bl.(*paraBlock); ok {
				p.release()
			}
		}
		rl.cells = append(rl.cells, cl)
		rl.topB = max(rl.topB, cl.draw[sideTop].width)
		rl.span = max(rl.span, c.rows)
		if r+c.rows == len(t.rows) {
			last := cl.draw[sideBottom].width
			rl.bottomB = max(rl.bottomB, last)
		}
	}
	rl.height = rl.natural()
	return rl
}

// natural is the height a row needs for the cells that are in it alone.
func (r *rowLayout) natural() layout.Length {
	if r.deleted {
		return 0
	}
	var h, bottom layout.Length
	for _, c := range r.cells {
		bottom = max(bottom, c.marginBottom)
		if c.rows == 1 {
			h = max(h, c.marginTop+c.content+c.marginBottom)
		}
	}
	switch {
	case r.exact && r.tableRow.height > 0:
		// Word adds the bottom margin to an exact height ([MS-OI29500]
		// 2.1.180).
		h = r.tableRow.height + bottom
	default:
		h = max(h, r.tableRow.height)
	}
	return h + r.topB + r.bottomB
}

func (t *tableLayout) newTable(x, y layout.Length) *Table {
	return &Table{Rect: layout.Rect{X: x + t.x, Y: y, Width: t.width}, ColumnWidths: t.cols, Table: t.block.table}
}

// emitRow puts a row of the given height into out, with the text area at x.
func (t *tableLayout) emitRow(out *Table, r *rowLayout, x, y, height layout.Length, repeated bool, s sink) {
	x += t.x
	row := &Row{Index: r.index, Repeated: repeated, Rect: layout.Rect{X: x, Y: y, Width: t.width, Height: height}}
	out.Rows = append(out.Rows, row)
	out.Height = y + height - out.Y
	for _, c := range r.cells {
		h := height
		if c.rows > 1 {
			for _, below := range t.rows[r.index+1 : r.index+c.rows] {
				h += below.height
			}
		}
		cell := &Cell{Column: c.column, ColumnSpan: c.columns, RowSpan: c.rows, Rect: layout.Rect{X: x + c.x, Y: y, Width: c.w, Height: h}}
		row.Cells = append(row.Cells, cell)
		s.fill(layered{layout.Fill{Rect: cell.Rect, Color: c.fill}, layerShade}, 0, 0)

		free := h - r.topB - r.bottomB - c.marginTop - c.marginBottom - c.content
		var down layout.Length
		switch c.valign {
		case "center":
			down = max(0, free/2)
		case "bottom":
			down = max(0, free)
		}
		frags := c.frags
		if r.exact {
			// What does not fit an exact row is cut off.
			room := h - r.topB - r.bottomB - c.marginTop
			for i := range frags {
				if frags[i].y+frags[i].h > room {
					frags = frags[:i]
					break
				}
			}
		}
		left, right := c.padding()
		emit(frags, x+c.x+left, y+r.topB+c.marginTop+down, sink{lines: &cell.Lines, tables: &cell.Tables, fills: s.fills,
			place: s.place, colWidth: max(layout.Point, c.w-left-right)})

		line := func(e edge, fx, fy, w, h layout.Length) {
			s.fill(layered{layout.Fill{Rect: layout.Rect{X: fx, Y: fy, Width: w, Height: h}, Color: e.color}, layerBorder}, 0, 0)
		}
		l, rt, tp, bt := c.draw[sideLeft], c.draw[sideRight], c.draw[sideTop], c.draw[sideBottom]
		line(tp, cell.X-l.width/2, y, cell.Width+l.width/2+rt.width/2, tp.width)
		line(bt, cell.X-l.width/2, y+h-bt.width, cell.Width+l.width/2+rt.width/2, bt.width)
		line(l, cell.X-l.width/2, y, l.width, h)
		line(rt, cell.X+cell.Width-rt.width/2, y, rt.width, h)
	}
}

// split cuts a row after what fits in the given height. ok is false when some
// cell could not place anything.
func (t *tableLayout) split(r *rowLayout, room layout.Length) (head, rest *rowLayout, ok bool) {
	h, x := *r, *r
	h.cells, x.cells = nil, nil
	h.bottomB, h.exact = 0, false
	h.tableRow, x.tableRow = &tableRow{index: r.index, header: r.header}, &tableRow{index: r.index, header: r.header}
	var used layout.Length
	moved := false
	for _, c := range r.cells {
		free := room - r.topB - c.marginTop - c.marginBottom
		k := 0
		for k < len(c.frags) && c.frags[k].y+c.frags[k].h <= free {
			k++
		}
		if k == 0 && len(c.frags) > 0 {
			return nil, nil, false
		}
		a, b := *c, *c
		a.frags, a.content = c.frags[:k], 0
		if k > 0 {
			a.content = c.frags[k-1].y + c.frags[k-1].h
		}
		b.frags, b.content = nil, 0
		if k < len(c.frags) {
			moved = true
			offset := c.frags[k].y
			for _, f := range c.frags[k:] {
				f.y -= offset
				b.frags = append(b.frags, f)
			}
			b.content = c.content - offset
		}
		used = max(used, c.marginTop+a.content+c.marginBottom)
		h.cells, x.cells = append(h.cells, &a), append(x.cells, &b)
	}
	if !moved {
		return nil, nil, false
	}
	h.height = used + h.topB
	x.height = x.natural()
	return &h, &x, true
}
