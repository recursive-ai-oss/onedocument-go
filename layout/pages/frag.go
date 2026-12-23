package pages

import "recursiveai.org/go/onedocument/layout"

import "recursiveai.org/go/onedocument/document"

// frag is one line or one table row that is laid out and waits to be put on a
// page. Its positions are from the left of the text area and from its own top.
type frag struct {
	y, h layout.Length
	line *layout.Line
	// table and row are set for a row of a table.
	table *tableLayout
	row   *rowLayout
	fills []layered

	// extra are the lines that share the row with line, to its left, where a
	// floating object splits it.
	extra []*layout.Line
	// notes are the references on the fragment, anchors the floating objects
	// that a paragraph in a cell or a header has, and separator marks the line
	// above notes.
	notes     []noteRef
	anchors   []*anchor
	separator DecorationKind
}

// The layers fills are painted in.
const (
	layerShade = iota
	layerHighlight
	layerBorder
	layerUnder
	layerOver
	layers
)

type layered struct {
	layout.Fill
	layer uint8
}

// sink is where emitted fragments go.
type sink struct {
	lines  *[]*layout.Line
	tables *[]*Table
	fills  *[layers][]layout.Fill
	// decorations receives the rules above notes.
	decorations *[]Decoration
	// place puts a floating object whose paragraph starts at top, in a column
	// at x of the given width; nil where objects are not placed.
	place    func(a *anchor, x, top, width layout.Length)
	colWidth layout.Length
}

func (s sink) fill(f layered, dx, dy layout.Length) {
	if f.Width <= 0 || f.Height <= 0 || f.Color == "" {
		return
	}
	f.X += dx
	f.Y += dy
	f.Over = f.layer == layerOver
	s.fills[f.layer] = append(s.fills[f.layer], f.Fill)
}

// emit puts fragments on the page with the text area at x, y.
func emit(frags []frag, x, y layout.Length, out sink) {
	var table *Table
	var of *tableLayout
	for i := range frags {
		f := &frags[i]
		top := y + f.y
		for _, r := range f.fills {
			out.fill(r, x, top)
		}
		if out.place != nil {
			for _, a := range f.anchors {
				out.place(a, x, top, out.colWidth)
			}
		}
		if f.separator != 0 {
			if out.decorations != nil {
				out.separatorRule(f, x, top)
			}
		} else if f.line != nil {
			for _, part := range f.extra {
				l := part.Clone()
				l.Shift(x, top)
				*out.lines = append(*out.lines, l)
			}
			l := f.line.Clone()
			l.Shift(x, top)
			*out.lines = append(*out.lines, l)
		}
		if f.row != nil {
			if of != f.table {
				of, table = f.table, f.table.newTable(x, top)
				*out.tables = append(*out.tables, table)
			}
			f.table.emitRow(table, f.row, x, top, f.row.height, false, out)
		}
	}
}

// paraLines breaks a paragraph from a position on, at one width. It stops two
// lines after what fits in room, so that a paragraph that runs over many columns
// is not broken again in full for each; all tells that it reached the end.
func paraLines(p *paraBlock, at int, width, room layout.Length) (out []frag, all bool) {
	if at == 0 && p.cached != nil && p.cachedWidth == width {
		return p.cached, true
	}
	from := at
	var y layout.Length
	for over := 0; over < 2; {
		l := p.text().Line(at, width)
		l.Source = p.para
		f := decorate(p, &l, width)
		p.annotate(&f)
		f.y = y
		y += f.h
		out = append(out, f)
		if l.Last {
			if from == 0 {
				p.cached, p.cachedWidth = out, width
			}
			return out, true
		}
		if y > room {
			over++
		}
		at = l.Next
	}
	return out, false
}

// everything is more room than any content takes.
const everything = layout.Length(1) << 60

func borderWidth(b document.Border) layout.Length {
	return layout.Length(max(0, min(b.Width, 96))) * eighth
}

func borderColor(b document.Border) string {
	if c := rgb(b.Color.Value); c != "" {
		return c
	}
	return "000000"
}

// decorate adds to a line what is painted with it: shading, borders, highlight
// and underlines.
func decorate(p *paraBlock, l *layout.Line, width layout.Length) frag {
	firstStart := p.indentStart
	if p.firstLine < 0 {
		firstStart += p.firstLine
	}
	// The box of shading and borders, from the indents, in visual terms.
	left, right := firstStart, width-p.indentEnd
	if p.rtl {
		left, right = p.indentEnd, width-firstStart
	}

	var above, below layout.Length
	space := func(b document.Border) layout.Length { return layout.Length(max(0, min(b.Space, 31))) * layout.Point }
	top, bottom := p.top, p.bottom
	if l.First && p.joinsAbove {
		top = p.between
	}
	if l.First && top.Visible() {
		above = borderWidth(top) + space(top)
	}
	if l.Last && bottom.Visible() && !p.joinsBelow {
		below = borderWidth(bottom) + space(bottom)
	}
	l.Top = above
	l.Baseline += above
	f := frag{h: above + l.Height + below, line: l}
	add := func(layer uint8, x, y, w, h layout.Length, color string) {
		f.fills = append(f.fills, layered{layout.Fill{Rect: layout.Rect{X: x, Y: y, Width: w, Height: h}, Color: color}, layer})
	}
	if p.fill != "" {
		add(layerShade, left, 0, right-left, f.h, p.fill)
	}
	var outL, outR layout.Length
	if b := p.left; b.Visible() {
		outL = space(b) + borderWidth(b)
		add(layerBorder, left-outL, 0, borderWidth(b), f.h, borderColor(b))
	}
	if b := p.right; b.Visible() {
		outR = space(b) + borderWidth(b)
		add(layerBorder, right+outR-borderWidth(b), 0, borderWidth(b), f.h, borderColor(b))
	}
	if above > 0 {
		add(layerBorder, left-outL, 0, right-left+outL+outR, borderWidth(top), borderColor(top))
	}
	if below > 0 {
		add(layerBorder, left-outL, f.h-borderWidth(bottom), right-left+outL+outR, borderWidth(bottom), borderColor(bottom))
	}
	highlights, underlines, strikes := l.Decorations()
	for _, list := range []struct {
		layer uint8
		fills []layout.Fill
	}{{layerHighlight, highlights}, {layerUnder, underlines}, {layerOver, strikes}} {
		for _, r := range list.fills {
			f.fills = append(f.fills, layered{r, list.layer})
		}
	}
	return f
}

// spacing carries what decides the gap between one paragraph and the next.
type spacing struct {
	after      layout.Length
	style      string
	contextual bool
	para       bool
}

func spacingOf(p *paraBlock) spacing { return spacing{p.after, p.style, p.contextual, true} }

// gap is the room before a paragraph: the larger of the space after the one
// above and its own space before. Contextual spacing drops both between
// paragraphs of one style (ECMA-376 Part 1, 17.3.1.9).
func (s spacing) gap(p *paraBlock) layout.Length {
	before, after := p.before, s.after
	if s.para && s.style == p.style {
		if p.contextual {
			before = 0
		}
		if s.contextual {
			after = 0
		}
	}
	return max(before, after)
}

// stack lays the content of a cell, a header or a footer out at one width. It
// returns the fragments and the height they take, spacing included.
func stack(blocks []block, width layout.Length) ([]frag, layout.Length) {
	var out []frag
	var y layout.Length
	var prev spacing
	for _, bl := range blocks {
		switch b := bl.(type) {
		case *paraBlock:
			y += prev.gap(b)
			lines, _ := paraLines(b, 0, width, everything)
			for i, f := range lines {
				if i == 0 {
					f.anchors = b.anchors
				}
				f.y = y
				y += f.h
				out = append(out, f)
			}
			prev = spacingOf(b)
		case *tableBlock:
			y += prev.after
			t := b.layout(width)
			for _, r := range t.all() {
				out = append(out, frag{y: y, h: r.height, table: t, row: r})
				y += r.height
			}
			prev = spacing{}
		}
	}
	return out, y + prev.after
}
