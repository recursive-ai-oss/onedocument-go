package sheets

import (
	"slices"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// DataBar is the Source of the block of a data bar: its fills are the bar and
// its outline, its stroke the axis. A bar with Gradient set is given in its
// full colour.
type DataBar struct {
	Cell Cell
	Bar  spreadsheet.CellBar
}

// Icon is the Source of the block of the icon of a conditional format. The
// block is empty: the painter draws the icon in Box.
type Icon struct {
	Cell Cell
	Icon spreadsheet.CellIcon
	Box  layout.Rect
}

// look is the format of the cell at ref, table styles and conditional formats
// applied.
func (b *builder) look(p *plan, ref spreadsheet.Ref) *cellStyle {
	if st := p.looks[ref]; st != nil {
		return st
	}
	if !p.formats.Affects(ref) {
		return b.style(p.s.CellAt(ref.Row, ref.Column).StyleIndex())
	}
	f := p.formats.At(ref)
	st := b.newStyle(f.Style)
	st.bar, st.icon, st.hideValue = f.DataBar, f.Icon, f.HideValue
	if len(p.looks) < maxCells {
		p.looks[ref] = st
	}
	return st
}

// shows reports whether a cell without a value is seen.
func (st *cellStyle) shows() bool { return st.fill != "" || st.border }

// formatted adds the cells that only a table style or a conditional format
// makes visible. Tables print whole; conditional formats reach as far as the
// sheet is otherwise used.
func (b *builder) formatted(p *plan, used *spreadsheet.Ref) error {
	areas := p.formats.Areas()
	for _, t := range p.s.Tables() {
		if g := t.Range(); g.Valid() && slices.Contains(areas, g) {
			used.Row, used.Column = max(used.Row, g.To.Row), max(used.Column, g.To.Column)
		}
	}
	far := *used
	added := map[int]bool{}
	visited := 0
	for _, g := range areas {
		if g.From.Column > far.Column {
			continue
		}
		for row := g.From.Row; row <= min(g.To.Row, far.Row); row++ {
			if err := b.ctx.Err(); err != nil {
				return err
			}
			for col := g.From.Column; col <= min(g.To.Column, far.Column); col++ {
				if visited++; visited > maxCells {
					b.note("layout.conditional-format-limit")
					return nil
				}
				ref := spreadsheet.Ref{Row: row, Column: col}
				if p.s.CellAt(row, col).Type() != spreadsheet.Empty || !b.look(p, ref).shows() {
					continue
				}
				list := p.cells[row]
				// Cells with a format of their own are listed already.
				if !added[row] {
					if _, ok := slices.BinarySearch(list, col); ok {
						continue
					}
				}
				p.cells[row] = append(list, col)
				added[row] = true
			}
		}
	}
	for row := range added {
		slices.Sort(p.cells[row])
		p.cells[row] = slices.Compact(p.cells[row])
	}
	return nil
}

// iconSize is the side of an icon in a cell of the given height, unscaled: a
// little more than the size of its font.
func iconSize(st *cellStyle, height layout.Length) layout.Length {
	size := st.Font.SizePoints
	if !(size > 0) {
		size = 11
	}
	return max(0, min(layout.Pt(min(size, 409)*12/11), height))
}

// graphics draws the data bar and the icon of a cell.
func (b *builder) graphics(out *canvas, f frame, st *cellStyle, cell *Cell, box, clip layout.Rect) {
	c, shown := intersect(box, clip)
	if !shown {
		return
	}
	p := f.p
	if bar := st.bar; bar != nil {
		color := b.color(bar.Color, "638EC6")
		if p.setup.blackAndWhite {
			color = "808080"
		}
		pad := p.scaled(pixel)
		inner := layout.Rect{X: box.X + pad, Y: box.Y + 2*pad, Width: max(0, box.Width-2*pad), Height: max(0, box.Height-4*pad)}
		at := func(share float64) layout.Length {
			return inner.X + layout.Length(float64(inner.Width)*max(0, min(share, 1)))
		}
		r := layout.Rect{X: at(bar.Start), Y: inner.Y, Width: at(bar.End) - at(bar.Start), Height: inner.Height}
		block := &layout.Block{Source: &DataBar{Cell: *cell, Bar: *bar}, Clip: &c}
		if r.Width > 0 && r.Height > 0 {
			block.Fills = append(block.Fills, layout.Fill{Rect: r, Color: color})
			if edge := b.color(bar.Border, ""); edge != "" {
				for _, side := range []layout.Rect{
					{X: r.X, Y: r.Y, Width: r.Width, Height: pad}, {X: r.X, Y: r.Y + r.Height - pad, Width: r.Width, Height: pad},
					{X: r.X, Y: r.Y, Width: pad, Height: r.Height}, {X: r.X + r.Width - pad, Y: r.Y, Width: pad, Height: r.Height},
				} {
					block.Fills = append(block.Fills, layout.Fill{Rect: side, Color: edge})
				}
			}
		}
		if bar.Axis >= 0 {
			block.Strokes = append(block.Strokes, layout.Stroke{X1: at(bar.Axis), Y1: box.Y, X2: at(bar.Axis), Y2: box.Y + box.Height,
				Width: pad, Color: b.color(bar.AxisColor, "000000"), Dash: []layout.Length{3 * pad, 2 * pad}})
		}
		out.fills = append(out.fills, block)
	}
	if st.icon != nil {
		side := p.scaled(iconSize(st, p.grid.height(cell.Ref.Row)))
		icon := &Icon{Cell: *cell, Icon: *st.icon,
			Box: layout.Rect{X: box.X + p.scaled(pixel), Y: box.Y + (box.Height-side)/2, Width: side, Height: side}}
		out.fills = append(out.fills, &layout.Block{Source: icon, Clip: &c})
	}
}
