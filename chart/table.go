package chart

import "math"

// This file draws the data table of a chart (ECMA-376 Part 1, 21.2.2.54): the
// values of every series in a column under each category, in place of the
// labels of the category axis.

// maxTableCells bounds the values of a data table.
const maxTableCells = 5000

type tableRow struct {
	key   entry
	cells []string
}

type dataTable struct {
	settings DataTable
	text     textStyle
	// head holds the categories, one column each, wrapped to their column.
	head       [][]string
	rows       []tableRow
	headHeight float64
	rowHeight  float64
	nameWidth  float64 // the column of series names, keys included
	keyWidth   float64
}

func (t *dataTable) height() float64 {
	return t.headHeight + float64(float64(len(t.rows))*t.rowHeight)
}

// newTable prepares the data table of a plot that is at most outer wide and
// high; nil when the chart shows none or it cannot be drawn.
func (p *plotter) newTable(outer Rect) *dataTable {
	c := p.c
	if !c.DataTable || c.Extended || p.xa.values || p.n == 0 {
		return nil
	}
	count := 0
	for _, g := range c.Groups {
		count += len(g.Series)
	}
	if count == 0 {
		return nil
	}
	if p.n > maxTableCells || count > maxTableCells/p.n {
		p.note("The data table is too large to be drawn.")
		return nil
	}
	t := &dataTable{settings: DataTable{HorizontalBorder: true, VerticalBorder: true, Outline: true, Keys: true}}
	if c.Table != nil {
		t.settings = *c.Table
	}
	t.text = p.textOf(elDataTable, t.settings.Text)
	line := p.lineHeight(t.text)
	t.rowHeight = line + 4
	if t.settings.Keys {
		t.keyWidth = float64(t.text.size * 0.55)
		for _, g := range c.Groups {
			if p.lineLike(g) && len(g.Series) > 0 {
				t.keyWidth = float64(t.text.size * 1.8)
			}
		}
		t.keyWidth += 4
	}
	room := float64(outer.Height * 0.6)
	for _, g := range c.Groups {
		for _, s := range orderedSeries(g) {
			if t.rowHeight*float64(len(t.rows)+2) > room {
				p.note("The data table does not fit; some series are left out of it.")
				break
			}
			row := tableRow{key: p.seriesKey(g, s), cells: make([]string, p.n)}
			code := ""
			if s.Values != nil {
				code = s.Values.FormatCode
			}
			for i := range row.cells {
				k := i
				if p.date != nil {
					k = p.date.source[i]
				}
				if v := s.value(k); !math.IsNaN(v) {
					row.cells[i] = p.format(v, code)
				}
			}
			t.nameWidth = max(t.nameWidth, p.width(row.key.name, t.text)+t.keyWidth+8)
			t.rows = append(t.rows, row)
		}
	}
	t.nameWidth = min(t.nameWidth, outer.Width/3)
	column := max(1, outer.Width-t.nameWidth) / float64(p.n)
	t.head = make([][]string, p.n)
	lines := 1
	for i := range t.head {
		if i < len(p.cats) && p.cats[i] != "" {
			t.head[i] = p.wrap(p.cats[i], t.text, max(1, column-4), 3)
			lines = max(lines, len(t.head[i]))
		}
	}
	t.headHeight = float64(float64(lines)*line) + 4
	return t
}

// drawTable draws the data table under the plot, gap points below it.
func (p *plotter) drawTable(gap float64) {
	t := p.table
	if t == nil {
		return
	}
	left, right := p.r.X-t.nameWidth, p.r.right()
	top := p.r.bottom() + gap
	first := top + t.headHeight
	bottom := top + t.height()
	column := p.r.Width / float64(p.n)
	def := p.el(elDataTable)
	var fill *Paint
	format := t.settings.Format
	if format != nil {
		fill = p.paint(format.Fill, def.fill)
	} else {
		fill = def.fill
	}
	stroke := p.stroke(format, def.line, 0.75)
	if fill != nil {
		p.rect(p.r.X, top, p.r.Width, t.headHeight, fill, nil)
		p.rect(left, first, right-left, bottom-first, fill, nil)
	}
	for i, lines := range t.head {
		// The columns stand where the categories do, so a reversed axis
		// reverses them.
		x := p.tableColumn(i, column)
		for k, s := range lines {
			p.text(s, t.text, x, top+2+float64(p.lineHeight(t.text)*(float64(k)+0.5)), 0)
		}
	}
	for j, row := range t.rows {
		mid := first + float64(t.rowHeight*(float64(j)+0.5))
		x := left + 4
		if t.settings.Keys {
			e := row.key
			if e.line {
				p.segment(x, mid, x+t.keyWidth-4, mid, e.stroke)
				if e.marker != nil {
					p.drawMarker(e.marker, x+float64((t.keyWidth-4)/2), mid)
				}
			} else {
				side := t.keyWidth - 4
				p.rect(x, mid-side/2, side, side, e.fill, e.stroke)
			}
			x += t.keyWidth
		}
		p.text(row.key.name, t.text, x+float64(p.width(row.key.name, t.text)/2), mid, 0)
		for i, s := range row.cells {
			p.text(s, t.text, p.tableColumn(i, column), mid, 0)
		}
	}
	if stroke == nil {
		return
	}
	if t.settings.HorizontalBorder {
		p.segment(left, first, right, first, stroke)
		for j := 1; j < len(t.rows); j++ {
			y := first + float64(t.rowHeight*float64(j))
			p.segment(left, y, right, y, stroke)
		}
	}
	if t.settings.VerticalBorder {
		p.segment(p.r.X, top, p.r.X, bottom, stroke)
		for i := 1; i < p.n; i++ {
			x := p.r.X + float64(column*float64(i))
			p.segment(x, top, x, bottom, stroke)
		}
	}
	if t.settings.Outline {
		// The cell above the series names is empty and lies outside.
		var path Path
		path.move(left, first)
		path.line(p.r.X, first)
		path.line(p.r.X, top)
		path.line(right, top)
		path.line(right, bottom)
		path.line(left, bottom)
		path.close()
		p.draw(path, nil, stroke)
	}
}

// tableColumn is the middle of the column of category i.
func (p *plotter) tableColumn(i int, width float64) float64 {
	if p.xa.a.Reverse {
		i = p.n - 1 - i
	}
	return p.r.X + float64(width*(float64(i)+0.5))
}
