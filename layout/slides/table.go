package slides

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/dmltext"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
)

// maxCells bounds the grid of a table.
const maxCells = 20_000

type tableCell struct {
	*Cell
	text         presentation.Text
	rows, cols   int
	lines        []*layout.Line
	textHeight   layout.Length
	vertical     bool
	left, top    layout.Length
	hInset       layout.Length
	topBottomIns layout.Length
}

// table lays out a table: rows are as tall as the file says or as their text
// needs, whichever is more (ECMA-376 Part 1, 21.1.3.18).
func (b *builder) table(page *layout.Canvas, obj *Object) error {
	t, ok := obj.Shape.Table()
	if !ok {
		return nil
	}
	rows, columns := t.Rows(), t.Columns()
	if rows <= 0 || columns <= 0 {
		return nil
	}
	if rows > maxCells/columns {
		return limitError("a table has more than 20000 cells")
	}
	widths := make([]layout.Length, columns)
	xs := make([]layout.Length, columns+1)
	xs[0] = obj.Box.X
	for c := range widths {
		widths[c] = max(0, emu(t.ColumnWidth(c)))
		xs[c+1] = min(xs[c]+widths[c], maxLength)
	}
	heights := make([]layout.Length, rows)
	for r := range heights {
		heights[r] = max(0, emu(t.RowHeight(r)))
	}

	var cells []*tableCell
	for r := range rows {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		for c := range columns {
			cell := t.Cell(r, c)
			if cell == nil {
				continue
			}
			down, across := cell.Span()
			if down == 0 || across == 0 {
				continue
			}
			tc := &tableCell{Cell: &Cell{Table: obj, Cell: cell, Row: r, Column: c, Style: b.res.Cell(cell)},
				text: b.res.CellText(cell), rows: min(down, rows-r), cols: min(across, columns-c)}
			props := tc.text.Body
			tc.left, tc.top = emu(props.InsetLeft.Value), emu(props.InsetTop.Value)
			tc.hInset = tc.left + emu(props.InsetRight.Value)
			tc.topBottomIns = tc.top + emu(props.InsetBottom.Value)
			tc.vertical = props.Vertical.Value != "" && props.Vertical.Value != "horz"
			if !tc.vertical {
				lines, height, err := b.flow(tc.text, xs[c+tc.cols]-xs[c]-tc.hInset, maxLength)
				if err != nil {
					return err
				}
				tc.lines, tc.textHeight = lines, height
				if tc.rows == 1 {
					heights[r] = max(heights[r], height+tc.topBottomIns)
				}
			}
			cells = append(cells, tc)
		}
	}
	// A cell over several rows adds what it lacks to the last of them.
	for _, tc := range cells {
		if tc.rows > 1 && !tc.vertical {
			var have layout.Length
			for _, h := range heights[tc.Row : tc.Row+tc.rows] {
				have += h
			}
			if need := tc.textHeight + tc.topBottomIns; need > have {
				heights[tc.Row+tc.rows-1] += need - have
			}
		}
	}
	ys := make([]layout.Length, rows+1)
	ys[0] = obj.Box.Y
	for r, h := range heights {
		ys[r+1] = min(ys[r]+h, maxLength)
	}

	mirrored := false
	if v := attr(t.Node().Child(nsA, "tblPr"), "rtl"); v == "1" || v == "true" {
		mirrored = true
	}
	borders := &layout.Block{Source: obj}
	// Where a cell's top border is double it is the line of that edge: a line
	// of the cell above would fill the gap.
	double := map[[2]int]bool{}
	for _, tc := range cells {
		if l := tc.Style.Top; l.Compound.Value == "dbl" && b.fillColor(l.Fill) != "" {
			double[[2]int{tc.Row, tc.Column}] = true
		}
	}
	for _, tc := range cells {
		box := layout.Rect{X: xs[tc.Column], Y: ys[tc.Row], Width: xs[tc.Column+tc.cols] - xs[tc.Column], Height: ys[tc.Row+tc.rows] - ys[tc.Row]}
		if mirrored {
			box.X = xs[0] + xs[columns] - box.X - box.Width
		}
		tc.Box = box
		if color := b.fillColor(tc.Style.Fill); color != "" {
			page.Blocks = append(page.Blocks, &layout.Block{Source: tc.Cell, Fills: []layout.Fill{{Rect: box, Color: color}}})
		} else if k := tc.Style.Fill.Kind; k == drawing.GradientFill || k == drawing.PatternFill || k == drawing.PictureFill {
			// A block without fills says that the cell has one that is not a
			// single colour.
			page.Blocks = append(page.Blocks, &layout.Block{Source: tc.Cell})
		}
		block := &layout.Block{Source: tc.Cell}
		area := layout.Rect{X: box.X + tc.left, Y: box.Y + tc.top, Width: box.Width - tc.hInset, Height: box.Height - tc.topBottomIns}
		if tc.vertical {
			var err error
			if block.Lines, block.Fills, err = b.body(tc.text, area, block); err != nil {
				return err
			}
		} else {
			block.Fills = dmltext.Anchor(tc.lines, tc.textHeight, area, tc.text.Body)
			block.Lines = tc.lines
		}
		if !isEmpty(tc.text) {
			page.Blocks = append(page.Blocks, block)
		}
		style := tc.Style
		if double[[2]int{tc.Row + tc.rows, tc.Column}] {
			style.Bottom = drawing.Line{}
		}
		b.borders(borders, style, box)
	}
	if len(borders.Fills)+len(borders.Strokes) > 0 {
		page.Blocks = append(page.Blocks, borders)
	}
	return nil
}

// borders adds the lines around and across a cell.
func (b *builder) borders(block *layout.Block, style drawing.CellStyle, box layout.Rect) {
	draw := func(line drawing.Line) (layout.Length, string) {
		color := b.fillColor(line.Fill)
		return max(0, emu(line.Width.Or(12700))), color
	}
	edge := func(line drawing.Line, x, y, w, h layout.Length) {
		t, color := draw(line)
		if color == "" || t == 0 {
			return
		}
		r := layout.Rect{X: x - t/2, Y: y - t/2, Width: w + t, Height: h + t}
		if line.Compound.Value != "dbl" {
			block.Fills = append(block.Fills, layout.Fill{Rect: r, Color: color})
			return
		}
		// Two lines of a third of the width each (ECMA-376 Part 1, 20.1.10.15).
		first, second := r, r
		if w == 0 {
			first.Width, second.Width, second.X = t/3, t/3, r.X+r.Width-t/3
		} else {
			first.Height, second.Height, second.Y = t/3, t/3, r.Y+r.Height-t/3
		}
		block.Fills = append(block.Fills, layout.Fill{Rect: first, Color: color}, layout.Fill{Rect: second, Color: color})
	}
	edge(style.Left, box.X, box.Y, 0, box.Height)
	edge(style.Right, box.X+box.Width, box.Y, 0, box.Height)
	edge(style.Top, box.X, box.Y, box.Width, 0)
	edge(style.Bottom, box.X, box.Y+box.Height, box.Width, 0)
	diagonal := func(line drawing.Line, y1, y2 layout.Length) {
		if t, color := draw(line); color != "" && t > 0 {
			block.Strokes = append(block.Strokes, layout.Stroke{X1: box.X, Y1: y1, X2: box.X + box.Width, Y2: y2, Width: t, Color: color})
		}
	}
	diagonal(style.DiagonalDown, box.Y, box.Y+box.Height)
	diagonal(style.DiagonalUp, box.Y+box.Height, box.Y)
}
