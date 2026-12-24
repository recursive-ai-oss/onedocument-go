package sheets

import (
	"slices"
	"sort"
	"strconv"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// gridline is the width of a gridline.
const gridline = layout.Point / 2

// canvas is the page being drawn, in layers.
type canvas struct {
	gridlines, fills, texts, borders, objects []*layout.Block
}

// quadrant is a rectangle of rows and columns and where it is on the page: the
// cells of a page are one, and repeated titles add up to three.
type quadrant struct {
	rows, cols span
	x, y       layout.Length
}

// frame puts the coordinates of the sheet on the page.
type frame struct {
	p *plan
	q quadrant
}

func (f frame) x(v layout.Length) layout.Length {
	x := f.q.x + f.p.scaled(v-f.p.grid.x[f.q.cols.from-1])
	if f.p.mirror != 0 {
		return f.p.mirror - x
	}
	return x
}
func (f frame) y(v layout.Length) layout.Length {
	return f.q.y + f.p.scaled(v-f.p.grid.y[f.q.rows.from-1])
}

func (f frame) rect(x1, y1, x2, y2 layout.Length) layout.Rect {
	a, b := f.x(x1), f.x(x2)
	return layout.Rect{X: min(a, b), Y: f.y(y1), Width: max(a-b, b-a), Height: f.y(y2) - f.y(y1)}
}

// bounds is the rectangle of the quadrant on the page.
func (f frame) bounds() layout.Rect {
	g := &f.p.grid
	return f.rect(g.x[f.q.cols.from-1], g.y[f.q.rows.from-1], g.x[f.q.cols.to], g.y[f.q.rows.to])
}

func intersect(a, b layout.Rect) (layout.Rect, bool) {
	x, y := max(a.X, b.X), max(a.Y, b.Y)
	out := layout.Rect{X: x, Y: y, Width: min(a.X+a.Width, b.X+b.Width) - x, Height: min(a.Y+a.Height, b.Y+b.Height) - y}
	return out, out.Width > 0 && out.Height > 0
}

// draw draws one page.
func (b *builder) draw(p *plan, t tile, first bool, pageNumber, pages int) (*layout.Canvas, error) {
	b.blackAndWhite, b.errors = p.setup.blackAndWhite, p.setup.errors
	if p.chart {
		return b.chartPage(p, pageNumber, pages)
	}
	m, g := &p.setup, &p.grid
	page := &layout.Canvas{Width: m.width, Height: m.height, Source: &Page{Sheet: p.src, Number: pageNumber,
		Cells: spreadsheet.Range{From: spreadsheet.Ref{Row: t.rows.from, Column: t.cols.from},
			To: spreadsheet.Ref{Row: t.rows.to, Column: t.cols.to}}}}

	cols, rows := []span{t.cols}, []span{t.rows}
	if p.titleCols.from > 0 && t.cols.from > p.titleCols.to {
		cols = []span{p.titleCols, t.cols}
	}
	if p.titleRows.from > 0 && t.rows.from > p.titleRows.to {
		rows = []span{p.titleRows, t.rows}
	}
	width, height := p.headWidth, p.headHeight
	for _, s := range cols {
		width += g.x[s.to] - g.x[s.from-1]
	}
	for _, s := range rows {
		height += g.y[s.to] - g.y[s.from-1]
	}
	left, top := m.left, m.top
	if m.centreAcross {
		left += max(0, m.width-m.left-m.right-p.scaled(width)) / 2
	}
	if m.centreDown {
		top += max(0, m.height-m.top-m.bottom-p.scaled(height)) / 2
	}

	out := &canvas{}
	y := top + p.scaled(p.headHeight)
	for _, r := range rows {
		x := left + p.scaled(p.headWidth)
		for _, c := range cols {
			if err := b.quadrant(out, frame{p, quadrant{r, c, x, y}}); err != nil {
				return nil, err
			}
			x += p.scaled(g.x[c.to] - g.x[c.from-1])
		}
		y += p.scaled(g.y[r.to] - g.y[r.from-1])
	}
	for _, list := range [][]*layout.Block{out.gridlines, out.fills, out.texts, out.borders, out.objects} {
		page.Blocks = append(page.Blocks, list...)
	}
	if p.setup.headings {
		block, err := b.headings(p, left, top, rows, cols)
		if err != nil {
			return nil, err
		}
		page.Blocks = append(page.Blocks, block)
	}
	blocks, err := b.headerFooter(p, first, pageNumber, pages)
	if err != nil {
		return nil, err
	}
	page.Blocks = append(page.Blocks, blocks...)
	return page, nil
}

// visible lists the rows or columns of s that have a size.
func visible(edge []layout.Length, s span) []int {
	var out []int
	for i := s.from; i <= s.to; {
		// The next one that ends past the foot of the one before.
		i += sort.Search(s.to-i+1, func(k int) bool { return edge[i+k] > edge[i-1] })
		if i <= s.to {
			out = append(out, i)
			i++
		}
	}
	return out
}

func (b *builder) spend(n int) error {
	if b.placed += n; b.placed > maxPlaced {
		return limitError("the pages hold more cells than layout places")
	}
	return b.ctx.Err()
}

func (b *builder) quadrant(out *canvas, f frame) error {
	p, g := f.p, &f.p.grid
	rows, cols := visible(g.y, f.q.rows), visible(g.x, f.q.cols)
	clip := f.bounds()
	merged := map[int]bool{}
	// Gridlines are hidden inside merged ranges and under spilled text.
	hidden := map[edge]bool{}
	for _, row := range rows {
		list := p.cells[row]
		var places []int
		if p.dense {
			places = cols
		} else {
			// The cells of the columns, and the nearest on each side, whose
			// text may spill in.
			i, _ := slices.BinarySearch(list, f.q.cols.from)
			j, _ := slices.BinarySearch(list, f.q.cols.to+1)
			places = list[max(0, i-1):min(len(list), j+1)]
		}
		if err := b.spend(1 + len(places) + len(p.merging[row])); err != nil {
			return err
		}
		for _, col := range places {
			if col >= len(g.x) || p.merged(row, col) >= 0 {
				continue
			}
			if err := b.cell(out, f, spreadsheet.Ref{Row: row, Column: col}, clip, hidden); err != nil {
				return err
			}
		}
		for _, i := range p.merging[row] {
			m := p.merges[i]
			if merged[i] || m.To.Column < f.q.cols.from || m.From.Column > f.q.cols.to {
				continue
			}
			merged[i] = true
			if err := b.cell(out, f, m.From, clip, hidden); err != nil {
				return err
			}
		}
	}
	// Borders are drawn for every cell that has them, those covered by a merged
	// range included.
	for _, row := range rows {
		var places []int
		if p.dense || len(p.merging[row]) > 0 {
			places = cols
		} else {
			list := p.cells[row]
			i, _ := slices.BinarySearch(list, f.q.cols.from)
			j, _ := slices.BinarySearch(list, f.q.cols.to+1)
			places = list[i:j]
		}
		if err := b.spend(len(places)); err != nil {
			return err
		}
		for _, col := range places {
			if g.width(col) > 0 {
				b.borders(out, f, spreadsheet.Ref{Row: row, Column: col})
			}
		}
	}
	for _, o := range p.objects {
		if o.remark != nil {
			if err := b.shownRemark(out, f, o, clip); err != nil {
				return err
			}
			continue
		}
		bounds, seen := o.bounds(p), o.seen(p)
		box := f.rect(bounds.X, bounds.Y, bounds.X+bounds.Width, bounds.Y+bounds.Height)
		shown := f.rect(seen.X, seen.Y, seen.X+seen.Width, seen.Y+seen.Height)
		if c, ok := intersect(shown, clip); ok {
			// Text reaches past a shape that is whole on the page as far as the
			// margins; one cut between pages keeps to the cells of this one.
			area := clip
			if c == shown {
				m := &p.setup
				area = layout.Rect{X: m.left, Y: m.top, Width: max(0, m.width-m.left-m.right), Height: max(0, m.height-m.top-m.bottom)}
			}
			out.objects = append(out.objects, &layout.Block{Clip: &c,
				Source: &Object{Sheet: p.src, Anchor: o.node, Drawing: o.part, Box: box, Area: area, Scale: p.scale}})
		}
	}
	if p.setup.gridlines {
		if err := b.spend(len(rows) * len(cols)); err != nil {
			return err
		}
		out.gridlines = append(out.gridlines, gridlines(f, rows, cols, hidden))
	}
	return nil
}

// cell draws the fill and the text of the cell at ref, which is the first of
// its merged range if it is in one.
func (b *builder) cell(out *canvas, f frame, ref spreadsheet.Ref, clip layout.Rect, hidden map[edge]bool) error {
	p, g := f.p, &f.p.grid
	last := ref
	if i := p.merged(ref.Row, ref.Column); i >= 0 {
		m := p.merges[i]
		if m.From != ref {
			return nil
		}
		last = spreadsheet.Ref{Row: min(m.To.Row, len(g.y)-1), Column: min(m.To.Column, len(g.x)-1)}
		// Merged ranges of a damaged file may lie over each other, so each one's
		// area counts.
		down := max(0, min(last.Row, f.q.rows.to)-max(m.From.Row, f.q.rows.from)+1)
		across := max(0, min(last.Column, f.q.cols.to)-max(m.From.Column, f.q.cols.from)+1)
		if err := b.spend(down * across); err != nil {
			return err
		}
		for r := max(m.From.Row, f.q.rows.from); r <= min(last.Row, f.q.rows.to); r++ {
			for c := max(m.From.Column, f.q.cols.from); c <= min(last.Column, f.q.cols.to); c++ {
				if c < last.Column {
					hidden[edge{r, c, true}] = true
				}
				if r < last.Row {
					hidden[edge{r, c, false}] = true
				}
			}
		}
	}
	x, y := g.x[ref.Column-1], g.y[ref.Row-1]
	box := f.rect(x, y, g.x[last.Column], g.y[last.Row])
	source := &Cell{Sheet: p.src, Ref: ref}
	st := b.look(p, ref)
	if st.fill != "" && !p.setup.blackAndWhite {
		if r, ok := intersect(box, clip); ok {
			block := &layout.Block{Source: source, Fills: []layout.Fill{{Rect: r, Color: st.fill}}}
			if shading := b.shading(st, *source, box); shading != nil {
				block.Source, block.Clip = shading, &r
			}
			out.fills = append(out.fills, block)
		}
	}
	if g.x[last.Column] == x || g.y[last.Row] == y {
		return nil
	}
	b.graphics(out, f, st, source, box, clip)
	t, err := b.text(p, ref)
	if err != nil || t == nil {
		return err
	}
	for col := max(t.first, f.q.cols.from-1); col < min(t.last, f.q.cols.to+1); col++ {
		hidden[edge{ref.Row, col, true}] = true
	}
	block := &layout.Block{Source: source}
	if t.turn != 0 {
		// Turned text is not cut at the edges of its cell.
		if _, ok := intersect(box, clip); !ok {
			return nil
		}
		cx := f.x(x + t.cx)
		if p.mirror != 0 {
			cx = f.x(x) - p.scaled(t.width) + p.scaled(t.cx)
		}
		block.Turns = []layout.Turn{{Angle: t.turn, X: cx, Y: f.y(y + t.cy)}}
	} else {
		shown := f.rect(x+t.left, y, x+t.right, g.y[last.Row])
		if p.mirror != 0 {
			shown.X = f.x(x) - p.scaled(t.width) + p.scaled(t.left)
		}
		r, ok := intersect(shown, clip)
		if !ok {
			return nil
		}
		block.Clip = &r
	}
	dx, dy := f.x(x), f.y(y)
	if p.mirror != 0 {
		// The cell's text is set from its left, which is where it ends.
		dx -= p.scaled(t.width)
	}
	for _, l := range t.lines {
		moved := scaleLine(l, p.scale)
		moved.Shift(dx, dy)
		block.Lines = append(block.Lines, moved)
		block.Fills = append(block.Fills, moved.Decorate()...)
	}
	out.texts = append(out.texts, block)
	return nil
}

// scaleLine is a copy of a line at a percentage of its size.
func scaleLine(l *layout.Line, percent int) *layout.Line {
	if percent == 100 {
		// Moving a line leaves its glyphs as they are, so they are not copied.
		return l.Clone()
	}
	s := func(v *layout.Length) { *v = *v * layout.Length(percent) / 100 }
	out := *l
	for _, v := range []*layout.Length{&out.Left, &out.Width, &out.X, &out.Right, &out.Top, &out.Height, &out.Baseline} {
		s(v)
	}
	out.Words = slices.Clone(l.Words)
	for i := range out.Words {
		s(&out.Words[i].X)
		s(&out.Words[i].Right)
	}
	out.Runs = slices.Clone(l.Runs)
	for i := range out.Runs {
		r := &out.Runs[i]
		for _, v := range []*layout.Length{&r.X, &r.Width, &r.Size, &r.Raise} {
			s(v)
		}
		r.Glyphs = slices.Clone(r.Glyphs)
		for j := range r.Glyphs {
			s(&r.Glyphs[j].X)
			s(&r.Glyphs[j].Y)
			s(&r.Glyphs[j].Advance)
		}
	}
	return &out
}

// edge names one side of a cell for the gridlines: its right side, or its
// foot.
type edge struct {
	row, col int
	right    bool
}

// gridlines draws the lines between and around the cells of a quadrant, each
// as long as it runs unbroken.
func gridlines(f frame, rows, cols []int, hidden map[edge]bool) *layout.Block {
	g := &f.p.grid
	block := &layout.Block{Source: f.p.src}
	if len(rows) == 0 || len(cols) == 0 {
		return block
	}
	add := func(x1, y1, x2, y2 layout.Length) {
		r := f.rect(x1, y1, x2, y2)
		block.Fills = append(block.Fills, layout.Fill{Color: "000000", Rect: layout.Rect{X: r.X - gridline/2,
			Y: r.Y - gridline/2, Width: r.Width + gridline, Height: r.Height + gridline}})
	}
	bounds := f.bounds()
	// The outer lines.
	x1, y1 := g.x[f.q.cols.from-1], g.y[f.q.rows.from-1]
	x2, y2 := g.x[f.q.cols.to], g.y[f.q.rows.to]
	if bounds.Width > 0 && bounds.Height > 0 {
		add(x1, y1, x2, y1)
		add(x1, y1, x1, y2)
	}
	// run collects the stretches of one line that show.
	run := func(n int, shown func(int) bool, draw func(from, to int)) {
		from := -1
		for i := 0; i <= n; i++ {
			switch {
			case i < n && shown(i):
				if from < 0 {
					from = i
				}
			case from >= 0:
				draw(from, i-1)
				from = -1
			}
		}
	}
	for _, c := range cols {
		run(len(rows), func(i int) bool { return !hidden[edge{rows[i], c, true}] }, func(from, to int) {
			add(g.x[c], g.y[rows[from]-1], g.x[c], g.y[rows[to]])
		})
	}
	for _, r := range rows {
		run(len(cols), func(i int) bool { return !hidden[edge{r, cols[i], false}] }, func(from, to int) {
			add(g.x[cols[from]-1], g.y[r], g.x[cols[to]], g.y[r])
		})
	}
	return block
}

// borderStyles are the widths of the border styles of ECMA-376 Part 1, 18.18.3,
// in quarter points, and their dashes in the same unit.
var borderStyles = map[string]struct {
	width  int
	dashes []int
}{
	"hair": {1, nil}, "thin": {3, nil}, "medium": {6, nil}, "thick": {9, nil}, "double": {3, nil},
	"dotted": {3, []int{3, 3}}, "dashed": {3, []int{12, 6}}, "dashDot": {3, []int{12, 6, 3, 6}},
	"dashDotDot": {3, []int{12, 6, 3, 6, 3, 6}}, "mediumDashed": {6, []int{24, 12}},
	"mediumDashDot": {6, []int{24, 12, 6, 12}}, "mediumDashDotDot": {6, []int{24, 12, 6, 12, 6, 12}},
	"slantDashDot": {6, []int{24, 12, 6, 12}},
}

func (b *builder) borders(out *canvas, f frame, ref spreadsheet.Ref) {
	p, g := f.p, &f.p.grid
	st := b.look(p, ref)
	if !st.border {
		return
	}
	d := st.Border
	// The sides inside a merged range are not drawn.
	area := spreadsheet.Range{From: ref, To: ref}
	if i := p.merged(ref.Row, ref.Column); i >= 0 {
		area = p.merges[i]
	}
	block := &layout.Block{Source: &Cell{Sheet: p.src, Ref: ref}}
	x1, y1 := f.x(g.x[ref.Column-1]), f.y(g.y[ref.Row-1])
	x2, y2 := f.x(g.x[ref.Column]), f.y(g.y[ref.Row])
	line := func(l spreadsheet.BorderLine, ax, ay, bx, by layout.Length, diagonal bool) {
		kind, ok := borderStyles[l.Style]
		if !ok {
			return
		}
		color := b.color(l.Color, "000000")
		if p.setup.blackAndWhite {
			color = "000000"
		}
		const quarter = layout.Point / 4
		width := p.scaled(layout.Length(kind.width) * quarter)
		draw := func(shift layout.Length) {
			ax, ay, bx, by := ax, ay, bx, by
			if ax == bx {
				ax, bx = ax+shift, bx+shift
			} else {
				ay, by = ay+shift, by+shift
			}
			if kind.dashes != nil || diagonal {
				s := layout.Stroke{X1: ax, Y1: ay, X2: bx, Y2: by, Width: width, Color: color}
				for _, n := range kind.dashes {
					s.Dash = append(s.Dash, p.scaled(layout.Length(n)*quarter))
				}
				block.Strokes = append(block.Strokes, s)
				return
			}
			block.Fills = append(block.Fills, layout.Fill{Color: color, Rect: layout.Rect{X: min(ax, bx) - width/2, Y: ay - width/2,
				Width: max(ax-bx, bx-ax) + width, Height: by - ay + width}})
		}
		if l.Style == "double" && !diagonal {
			draw(-width)
			draw(width)
			return
		}
		draw(0)
	}
	if ref.Column == area.From.Column {
		line(d.Left, x1, y1, x1, y2, false)
	}
	if ref.Column == area.To.Column {
		line(d.Right, x2, y1, x2, y2, false)
	}
	if ref.Row == area.From.Row {
		line(d.Top, x1, y1, x2, y1, false)
	}
	if ref.Row == area.To.Row {
		line(d.Bottom, x1, y2, x2, y2, false)
	}
	if d.DiagonalDown {
		line(d.Diagonal, x1, y1, x2, y2, true)
	}
	if d.DiagonalUp {
		line(d.Diagonal, x1, y2, x2, y1, true)
	}
	if len(block.Fills)+len(block.Strokes) > 0 {
		out.borders = append(out.borders, block)
	}
}

// centred sets one line of text in the middle of a box.
func (b *builder) centred(text string, st *layout.Style, box layout.Rect) (*layout.Line, error) {
	s, err := b.shape(layout.Paragraph{Spans: []layout.Span{{Text: text, Style: st}}, Mark: st})
	if err != nil {
		return nil, err
	}
	l := s.Line(0, unbounded)
	l.Shift(box.X+(box.Width-l.Right)/2, box.Y+(box.Height-l.Height)/2)
	return &l, nil
}

// headings draws the column letters above the cells and the row numbers beside
// them.
func (b *builder) headings(p *plan, left, top layout.Length, rows, cols []span) (*layout.Block, error) {
	g := &p.grid
	st := b.font(b.normal, "000000")
	st.Size = p.scaled(st.Size)
	block := &layout.Block{Source: p.src}
	w, h := p.scaled(p.headWidth), p.scaled(p.headHeight)
	add := func(text string, box layout.Rect) error {
		if p.mirror != 0 {
			box.X = p.mirror - box.X - box.Width
		}
		l, err := b.centred(text, st, box)
		if err != nil {
			return err
		}
		block.Lines = append(block.Lines, l)
		for _, r := range []layout.Rect{
			{X: box.X, Y: box.Y, Width: box.Width, Height: gridline}, {X: box.X, Y: box.Y, Width: gridline, Height: box.Height},
			{X: box.X, Y: box.Y + box.Height, Width: box.Width, Height: gridline},
			{X: box.X + box.Width, Y: box.Y, Width: gridline, Height: box.Height},
		} {
			r.X, r.Y = r.X-gridline/2, r.Y-gridline/2
			block.Fills = append(block.Fills, layout.Fill{Rect: r, Color: "000000"})
		}
		return nil
	}
	x := left + w
	for _, s := range cols {
		for _, c := range visible(g.x, s) {
			width := p.scaled(g.width(c))
			if err := b.spend(1); err != nil {
				return nil, err
			}
			if err := add(spreadsheet.ColumnName(c), layout.Rect{X: x, Y: top, Width: width, Height: h}); err != nil {
				return nil, err
			}
			x += width
		}
	}
	y := top + h
	for _, s := range rows {
		for _, r := range visible(g.y, s) {
			height := p.scaled(g.height(r))
			if err := b.spend(1); err != nil {
				return nil, err
			}
			if err := add(strconv.Itoa(r), layout.Rect{X: left, Y: y, Width: w, Height: height}); err != nil {
				return nil, err
			}
			y += height
		}
	}
	return block, nil
}
