package sheets

import (
	"cmp"
	"errors"
	"slices"
	"sort"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// plan is what is known of a sheet before its pages are drawn.
type plan struct {
	s *spreadsheet.Sheet
	// src is the sheet of the caller's workbook, which the pages name; s is
	// read and may be a copy with calculated values.
	src    *spreadsheet.Sheet
	setup  pageSetup
	widths *widths
	grid   grid
	// cells are the columns, in order, of the cells of each row that have a
	// value or show a fill or border.
	cells map[int][]int
	// merges are the merged ranges from the left, and merging those that cross
	// each row, in the same order.
	merges  []spreadsheet.Range
	merging map[int][]int
	// dense says that rows or columns have fills or borders of their own, so
	// that places without a cell may show something.
	dense bool
	texts map[spreadsheet.Ref]*cellText
	// formats knows where table styles and conditional formats reach, and
	// looks holds the formats of the cells they reach.
	formats *spreadsheet.EffectiveFormats
	looks   map[spreadsheet.Ref]*cellStyle
	objects []*object

	titleRows, titleCols span
	scale                int
	headWidth            layout.Length // of the row headings, unscaled
	headHeight           layout.Length
	tiles                []tile
	// mirror, for a sheet that runs from right to left, is the sum of a place
	// and its mirror image across the page; zero otherwise.
	mirror layout.Length
	// chart says that this is a chart sheet, and remarks are the pages of
	// comments after those of the sheet.
	chart   bool
	remarks [][]*layout.Block
	// pictures are those of the headers and footers, by shape id.
	pictures map[string]*HeaderPicture
}

// tile is one page: the rows and columns it takes.
type tile struct{ rows, cols span }

// maxMergeRows bounds the rows that merged ranges cross, added up.
const maxMergeRows = 2_000_000

// merged is the index of the merged range that holds a cell, or -1.
func (p *plan) merged(row, col int) int {
	// Merged ranges do not overlap, so only the last one that starts at or
	// before the column can hold it.
	list := p.merging[row]
	k := sort.Search(len(list), func(k int) bool { return p.merges[list[k]].From.Column > col })
	if k > 0 && col <= p.merges[list[k-1]].To.Column {
		return list[k-1]
	}
	return -1
}

func (p *plan) scaled(l layout.Length) layout.Length { return l * layout.Length(p.scale) / 100 }

// place is where the cell at ref is, merged ranges included.
func (p *plan) place(ref spreadsheet.Ref) place {
	at := place{ref: ref, width: p.widths.of(ref.Column), cols: 1}
	rows := span{ref.Row, ref.Row}
	if i := p.merged(ref.Row, ref.Column); i >= 0 {
		g := p.merges[i]
		at.merged, at.cols, at.width = true, g.To.Column-g.From.Column+1, 0
		for c := g.From.Column; c <= g.To.Column; c++ {
			at.width += p.widths.of(c)
		}
		rows = span{g.From.Row, g.To.Row}
	}
	if len(p.grid.y) > rows.to {
		at.height = p.grid.y[rows.to] - p.grid.y[rows.from-1]
	}
	return at
}

// text is the text of a cell, set once.
func (b *builder) text(p *plan, ref spreadsheet.Ref) (*cellText, error) {
	if t, ok := p.texts[ref]; ok {
		return t, nil
	}
	c := p.s.CellAt(ref.Row, ref.Column)
	var t *cellText
	if c.Type() != spreadsheet.Empty {
		var err error
		st, at := b.look(p, ref), p.place(ref)
		// The text keeps clear of an icon at the left of its cell.
		var icon layout.Length
		if st.icon != nil {
			icon = min(iconSize(st, at.height), at.width)
			at.width -= icon
		}
		if t, err = b.setText(p, c, st, at); err != nil {
			return nil, err
		}
		if t != nil && icon > 0 {
			for _, l := range t.lines {
				l.Shift(icon, 0)
			}
			t.left, t.right, t.cx, t.width = t.left+icon, t.right+icon, t.cx+icon, t.width+icon
		}
	}
	p.texts[ref] = t
	return t, nil
}

// plan reads a sheet and cuts it into at most maxPages pages.
func (b *builder) plan(s *spreadsheet.Sheet, maxPages int) (*plan, error) {
	p := &plan{s: s, setup: readSetup(s.Node(), s.PageSetup()), cells: map[int][]int{}, merging: map[int][]int{}, texts: map[spreadsheet.Ref]*cellText{},
		looks: map[spreadsheet.Ref]*cellStyle{}, scale: 100}
	b.blackAndWhite, b.errors = p.setup.blackAndWhite, p.setup.errors
	p.widths = newWidths(s, b.screen)
	options := []spreadsheet.FormatOption{spreadsheet.WithFormatContext(b.ctx)}
	if !b.config.now.IsZero() {
		options = append(options, spreadsheet.WithToday(b.config.now))
	}
	p.formats = s.EffectiveFormats(options...)

	var used spreadsheet.Ref // the far corner of what shows
	grow := func(row, col int) { used.Row, used.Column = max(used.Row, row), max(used.Column, col) }
	count := 0
	for c := range s.Cells() {
		if count++; count > maxCells {
			return nil, limitError("a sheet has more cells than layout reads")
		}
		if count%4096 == 0 {
			if err := b.ctx.Err(); err != nil {
				return nil, err
			}
		}
		ref := c.Ref()
		if c.Type() == spreadsheet.Empty && !b.look(p, ref).shows() {
			// A formula left without a value prints blank, but it is part
			// of what Excel prints of the sheet.
			if _, ok := c.Formula(); !ok {
				continue
			}
		}
		p.cells[ref.Row] = append(p.cells[ref.Row], ref.Column)
		grow(ref.Row, ref.Column)
	}
	if err := b.formatted(p, &used); err != nil {
		return nil, err
	}
	for _, g := range s.MergedCells() {
		if g.Valid() {
			p.merges = append(p.merges, g)
		}
	}
	slices.SortStableFunc(p.merges, func(a, c spreadsheet.Range) int { return cmp.Compare(a.From.Column, c.From.Column) })
	for _, g := range p.merges {
		// A merged range counts when its first cell shows something.
		if _, ok := slices.BinarySearch(p.cells[g.From.Row], g.From.Column); ok {
			grow(g.To.Row, g.To.Column)
		}
	}
	if p.setup.rightToLeft {
		p.mirror = p.setup.left + p.setup.width - p.setup.right
	}
	if err := b.readObjects(p, s.Node()); err != nil {
		return nil, err
	}
	if p.setup.comments != "atEnd" && p.setup.comments != "asDisplayed" && len(s.Comments()) > 0 {
		b.note("layout.comments-not-printed")
	}
	if p.setup.comments == "asDisplayed" {
		if err := b.readNotes(p); err != nil {
			return nil, err
		}
	}
	if len(p.objects) > 0 {
		rows := b.rowSizes(p)
		for _, o := range p.objects {
			to := o.farthest(p, &rows)
			grow(to.Row, to.Column)
		}
	}
	for c := range s.Columns() {
		if i, ok := c.StyleIndex(); ok {
			if st := b.style(i); st.fill != "" || st.border {
				p.dense = true
			}
		}
	}
	for r := range s.Rows() {
		if i, ok := r.StyleIndex(); ok {
			if st := b.style(i); st.fill != "" || st.border {
				p.dense = true
			}
		}
	}

	areas := s.PrintArea()
	explicit := len(areas) > 0
	if !explicit {
		if used.Row == 0 {
			return p, b.remarks(p, maxPages)
		}
		areas = []spreadsheet.Range{{From: spreadsheet.Ref{Row: 1, Column: 1}, To: used}}
	} else {
		// Whole rows and columns are printed as far as the sheet is used.
		for i := range areas {
			g := &areas[i]
			if g.To.Row == spreadsheet.MaxRows {
				g.To.Row = max(g.From.Row, used.Row)
			}
			if g.To.Column == spreadsheet.MaxColumns {
				g.To.Column = max(g.From.Column, used.Column)
			}
		}
	}
	if len(areas) > maxAreas {
		return nil, limitError("a sheet has more print areas than layout takes")
	}
	rows, cols := titles(s)
	p.titleRows, p.titleCols = span{rows[0], rows[1]}, span{cols[0], cols[1]}
	lastRow, lastCol := max(used.Row, p.titleRows.to), max(used.Column, p.titleCols.to)
	for _, g := range areas {
		lastRow, lastCol = max(lastRow, g.To.Row), max(lastCol, g.To.Column)
	}

	if b.rows += lastRow; b.rows > maxRows {
		return nil, limitError("the sheets reach further down than layout follows")
	}

	// The rows each merged range crosses.
	entries := 0
	for i, g := range p.merges {
		for r := g.From.Row; r <= min(g.To.Row, lastRow); r++ {
			if entries++; entries > maxMergeRows {
				return nil, limitError("the merged cells cross more rows than layout follows")
			}
			p.merging[r] = append(p.merging[r], i)
		}
	}
	if err := b.rowHeights(p, lastRow); err != nil {
		return nil, err
	}

	// Text that spills past the last column takes the page with it.
	if !explicit {
		for row, list := range p.cells {
			ref := spreadsheet.Ref{Row: row, Column: list[len(list)-1]}
			c := s.CellAt(ref.Row, ref.Column)
			if c.Type() != spreadsheet.String || p.merged(ref.Row, ref.Column) >= 0 {
				continue
			}
			t, err := b.text(p, ref)
			if err != nil {
				return nil, err
			}
			if t != nil && t.turn == 0 && t.last > ref.Column {
				lastCol = max(lastCol, t.last)
				areas[0].To.Column = max(areas[0].To.Column, t.last)
			}
		}
	}
	p.grid.x = make([]layout.Length, lastCol+1)
	for c := 1; c <= lastCol; c++ {
		p.grid.x[c] = p.grid.x[c-1] + p.widths.of(c)
	}

	b.noteUnprinted(p, areas, explicit)
	if p.setup.headings {
		digits := 3
		for n := lastRow; n >= 1000; n /= 10 {
			digits++
		}
		p.headWidth = b.screen.across(digits*b.screen.digit + 5)
		p.headHeight = b.defaultHeight(p)
	}
	b.scalePages(p, areas)
	if err := p.formats.Err(); errors.Is(err, diag.ErrLimit) {
		b.note("layout.conditional-format-limit")
	} else if err != nil {
		return nil, err
	}
	if err := b.cut(p, areas, maxPages); err != nil {
		return nil, err
	}
	return p, b.remarks(p, maxPages)
}

// noteUnprinted says which cells with something to show are on no page: those
// of hidden rows and columns, and those outside the print area.
func (b *builder) noteUnprinted(p *plan, areas []spreadsheet.Range, explicit bool) {
	hidden, outside := false, false
	for row, list := range p.cells {
		for _, col := range list {
			if row < len(p.grid.y) && col < len(p.grid.x) && (p.grid.height(row) == 0 || p.grid.width(col) == 0) {
				hidden = true
			} else if explicit && !outside {
				titled := p.titleRows.from > 0 && row >= p.titleRows.from && row <= p.titleRows.to ||
					p.titleCols.from > 0 && col >= p.titleCols.from && col <= p.titleCols.to
				outside = !titled && !slices.ContainsFunc(areas, func(g spreadsheet.Range) bool {
					return row >= g.From.Row && row <= g.To.Row && col >= g.From.Column && col <= g.To.Column
				})
			}
		}
	}
	if hidden {
		b.note("layout.hidden-cells")
	}
	if outside {
		b.note("layout.print-area")
	}
}

// rowHeights fills in where each row ends. A row that records no height grows
// to what its wrapped or larger text needs.
func (b *builder) rowHeights(p *plan, last int) error {
	format := p.s.Node().Child(nsMain, "sheetFormatPr")
	standard := b.defaultHeight(p)
	if flag(format, "zeroHeight", false) {
		standard = 0
	}
	fixed := flag(format, "customHeight", false)
	heights := make([]layout.Length, last+1)
	for r := 1; r <= last; r++ {
		heights[r] = standard
	}
	recorded := map[int]bool{}
	for row := range p.s.Rows() {
		n := row.Number()
		if n > last {
			break
		}
		// Excel fits a row anew on a display of another scaling, unless its
		// height was set by hand.
		if h, ok := row.HeightPoints(); ok && (b.screen.dpi == 96 || row.CustomHeight()) {
			heights[n], recorded[n] = layout.Pt(max(0, min(h, 409.5))), true
		} else if standard == 0 {
			heights[n] = b.defaultHeight(p)
		}
		if row.Hidden() {
			heights[n], recorded[n] = 0, true
		}
	}
	if !fixed {
		for row, list := range p.cells {
			if row > last || recorded[row] {
				continue
			}
			if err := b.ctx.Err(); err != nil {
				return err
			}
			for _, col := range list {
				c := p.s.CellAt(row, col)
				if c.Type() == spreadsheet.Empty || p.merged(row, col) >= 0 {
					continue
				}
				st := b.style(c.StyleIndex())
				a := st.Alignment
				if !a.WrapText && st.Font.SizePoints <= b.normal.SizePoints || a.Rotation != 0 {
					continue
				}
				t, err := b.setText(p, c, st, place{ref: c.Ref(), width: p.widths.of(col), height: heights[row], cols: 1})
				if err != nil {
					return err
				}
				if t != nil && len(t.lines) > 0 {
					var h layout.Length
					for _, l := range t.lines {
						h += l.Height
					}
					heights[row] = max(heights[row], min(h, layout.Pt(409.5)))
				}
			}
		}
	}
	for r := 1; r <= last; r++ {
		heights[r] += heights[r-1]
	}
	p.grid.y = heights
	return nil
}

// room is what a page holds of cells at a scale, in unscaled lengths.
func (p *plan) room(scale int) (width, height layout.Length) {
	m := &p.setup
	width = max(0, m.width-m.left-m.right)*100/layout.Length(scale) - p.headWidth
	height = max(0, m.height-m.top-m.bottom)*100/layout.Length(scale) - p.headHeight
	return width, height
}

func rowsOf(g spreadsheet.Range) span { return span{g.From.Row, g.To.Row} }
func colsOf(g spreadsheet.Range) span { return span{g.From.Column, g.To.Column} }

// scalePages sets the scale: that of the file, or the largest whole percentage
// at which the sheet fits the pages asked for, without enlarging it (ECMA-376
// Part 1, 18.3.1.63 and 18.3.1.65).
func (b *builder) scalePages(p *plan, areas []spreadsheet.Range) {
	p.scale = p.setup.scale
	if !p.setup.fit {
		return
	}
	fits := func(scale int) bool {
		width, height := p.room(scale)
		for _, g := range areas {
			if n := p.setup.fitWidth; n > 0 && len(chunks(p.grid.x, colsOf(g), width, nil, p.titleCols, n+1)) > n {
				return false
			}
			if n := p.setup.fitHeight; n > 0 && len(chunks(p.grid.y, rowsOf(g), height, nil, p.titleRows, n+1)) > n {
				return false
			}
		}
		return true
	}
	// The smallest scale that does not fit, among 11 to 100.
	p.scale = 10 + sort.Search(90, func(k int) bool { return !fits(11 + k) })
}

// cut chooses the pages: of the grid that the breaks make, those with
// something on them, in the page order of the sheet.
func (b *builder) cut(p *plan, areas []spreadsheet.Range, maxPages int) error {
	width, height := p.room(p.scale)
	// A sheet fitted to a number of pages across or down ignores the manual
	// breaks of that direction, and keeps those of one left free.
	rowBreaks, colBreaks := p.setup.rowBreaks, p.setup.columnBreaks
	if p.setup.fit && p.setup.fitHeight > 0 {
		rowBreaks = nil
	}
	if p.setup.fit && p.setup.fitWidth > 0 {
		colBreaks = nil
	}
	work := 0
	for _, g := range areas {
		rows := chunks(p.grid.y, rowsOf(g), height, rowBreaks, p.titleRows, len(p.grid.y))
		cols := chunks(p.grid.x, colsOf(g), width, colBreaks, p.titleCols, len(p.grid.x))
		type at struct{ r, c int }
		found := map[at]bool{}
		// mark notes the pages that a rectangle of the sheet touches.
		mark := func(r, c span) error {
			r, c = span{max(r.from, g.From.Row), min(r.to, g.To.Row)}, span{max(c.from, g.From.Column), min(c.to, g.To.Column)}
			if r.from > r.to || c.from > c.to {
				return nil
			}
			// What a repeated title shows is on every page that repeats it, so
			// such a page prints even when its own cells are empty.
			first, last := chunkOf(rows, r.from), r.to
			if r.from >= p.titleRows.from && r.from <= p.titleRows.to {
				last = g.To.Row
			}
			firstColumn, lastColumn := chunkOf(cols, c.from), c.to
			if c.from >= p.titleCols.from && c.from <= p.titleCols.to {
				lastColumn = g.To.Column
			}
			for i := first; i >= 0 && i < len(rows) && rows[i].from <= last; i++ {
				for j := firstColumn; j >= 0 && j < len(cols) && cols[j].from <= lastColumn; j++ {
					if work++; work > maxPlaced {
						return limitError("the sheet spreads over more pages than layout follows")
					}
					found[at{i, j}] = true
				}
			}
			return nil
		}
		for row, list := range p.cells {
			if row >= len(p.grid.y) || p.grid.height(row) == 0 {
				continue
			}
			for _, col := range list {
				if col >= len(p.grid.x) || p.grid.width(col) == 0 && p.merged(row, col) < 0 {
					continue
				}
				r, c := span{row, row}, span{col, col}
				if i := p.merged(row, col); i >= 0 {
					m := p.merges[i]
					if m.From.Row != row || m.From.Column != col {
						continue
					}
					r, c = rowsOf(m), colsOf(m)
				} else if t := p.texts[spreadsheet.Ref{Row: row, Column: col}]; t != nil {
					c = span{t.first, t.last}
				}
				if err := mark(r, c); err != nil {
					return err
				}
			}
		}
		for _, o := range p.objects {
			r := o.seen(p)
			if r.Width <= 0 || r.Height <= 0 {
				continue
			}
			if err := mark(reached(p.grid.y, r.Y, r.Y+r.Height), reached(p.grid.x, r.X, r.X+r.Width)); err != nil {
				return err
			}
		}
		order := make([]at, 0, len(found))
		for k := range found {
			order = append(order, k)
		}
		slices.SortFunc(order, func(a, c at) int {
			if p.setup.overThenDown {
				return cmp.Or(cmp.Compare(a.r, c.r), cmp.Compare(a.c, c.c))
			}
			return cmp.Or(cmp.Compare(a.c, c.c), cmp.Compare(a.r, c.r))
		})
		for _, k := range order {
			if len(p.tiles) >= maxPages {
				b.note("layout.page-limit")
				return nil
			}
			p.tiles = append(p.tiles, tile{rows[k.r], cols[k.c]})
		}
	}
	return nil
}

// reached is the rows or columns that a stretch of the sheet lies in.
func reached(edge []layout.Length, from, to layout.Length) span {
	first := sort.Search(len(edge), func(i int) bool { return edge[i] > from })
	last := sort.Search(len(edge), func(i int) bool { return edge[i] >= to })
	return span{max(1, first), min(last, len(edge)-1)}
}
