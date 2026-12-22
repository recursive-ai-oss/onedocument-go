package spreadsheet

import (
	_ "embed"
	"slices"
	"sort"
	"sync"

	"recursiveai.org/go/onedocument/markup"
)

// The built-in table styles of ECMA-376 Part 1 (presetTableStyles).
//
//go:embed tablestyles.xml
var presetTableStyles []byte

var presets = sync.OnceValue(func() map[string]markup.Node {
	out := map[string]markup.Node{}
	doc, err := markup.Parse(presetTableStyles)
	if err != nil {
		return out
	}
	for n := range doc.Root().Elements() {
		out[attr(n, "name")] = n
	}
	return out
})

// The parts of a table that a style formats, from the weakest: each takes over
// what those before it set (ECMA-376 Part 1, 18.18.93).
const (
	partWhole = iota
	partColumnStripe1
	partColumnStripe2
	partRowStripe1
	partRowStripe2
	partLastColumn
	partFirstColumn
	partHeaderRow
	partTotalRow
	partFirstHeaderCell
	partLastHeaderCell
	partFirstTotalCell
	partLastTotalCell
	tableParts
)

var tablePartNames = map[string]int{
	"wholeTable": partWhole, "firstColumnStripe": partColumnStripe1, "secondColumnStripe": partColumnStripe2,
	"firstRowStripe": partRowStripe1, "secondRowStripe": partRowStripe2, "lastColumn": partLastColumn,
	"firstColumn": partFirstColumn, "headerRow": partHeaderRow, "totalRow": partTotalRow,
	"firstHeaderCell": partFirstHeaderCell, "lastHeaderCell": partLastHeaderCell,
	"firstTotalCell": partFirstTotalCell, "lastTotalCell": partLastTotalCell,
}

type stylePart struct {
	set bool
	// size is the rows or columns of a stripe.
	size int
	overlay
}

// tableLook is a table with its style.
type tableLook struct {
	g                  Range
	header, totals     int
	first, last        bool // the first and last columns stand out
	rowBands, colBands bool
	parts              [tableParts]stylePart
	// hidden are the hidden data rows, in order: stripes count the rows that
	// show.
	hidden []int
}

// styleParts reads the elements of a tableStyle; dxf gives the differential
// format a number stands for.
func (t *tableLook) styleParts(style markup.Node, dxf func(int) markup.Node) {
	for n := range style.Elements() {
		i, ok := tablePartNames[attr(n, "type")]
		id := attrInt(n, "dxfId", -1)
		if !ok {
			continue
		}
		p := &t.parts[i]
		p.set, p.size = true, max(1, min(attrInt(n, "size", 1), MaxRows))
		if d := dxf(id); !d.IsZero() {
			p.overlay = parseOverlay(d)
		}
	}
}

// tableLooks returns the tables of the sheet that have a style.
func (s *Sheet) tableLooks() []*tableLook {
	var out []*tableLook
	var custom map[string]markup.Node
	var dxfs []markup.Node
	for _, table := range s.Tables() {
		info := table.x.root().Child(nsMain, "tableStyleInfo")
		name := attr(info, "name")
		g := table.Range()
		if isNone(name) || !g.Valid() || len(out) == maxStyledTables {
			continue
		}
		t := &tableLook{g: g, header: max(0, min(table.HeaderRows(), 1)), totals: max(0, min(table.TotalsRows(), 1)),
			first: attrBool(info, "showFirstColumn", false), last: attrBool(info, "showLastColumn", false),
			rowBands: attrBool(info, "showRowStripes", false), colBands: attrBool(info, "showColumnStripes", false)}
		if custom == nil {
			custom = map[string]markup.Node{}
			styles := s.wb.Styles()
			for _, n := range styles.list("tableStyles", "tableStyle") {
				custom[attr(n, "name")] = n
			}
			dxfs = styles.list("dxfs", "dxf")
		}
		if style, ok := custom[name]; ok {
			t.styleParts(style, func(i int) markup.Node {
				if i < 0 || i >= len(dxfs) {
					return markup.Node{}
				}
				return dxfs[i]
			})
		} else if preset, ok := presets()[name]; ok {
			var list []markup.Node
			for n := range preset.Child(nsMain, "dxfs").Elements() {
				list = append(list, n)
			}
			// The presets number their formats from 1.
			t.styleParts(preset.Child(nsMain, "tableStyles").Child(nsMain, "tableStyle"), func(i int) markup.Node {
				if i < 1 || i > len(list) {
					return markup.Node{}
				}
				return list[i-1]
			})
		} else {
			continue
		}
		out = append(out, t)
	}
	if len(out) > 0 {
		var hidden []int
		for row := range s.Rows() {
			if row.Hidden() {
				hidden = append(hidden, row.Number())
			}
		}
		for _, t := range out {
			i := sort.SearchInts(hidden, t.g.From.Row+t.header)
			j := sort.SearchInts(hidden, t.g.To.Row-t.totals+1)
			t.hidden = hidden[i:max(i, j)]
		}
	}
	return out
}

// regions returns, for each part of the style that holds ref, the range the
// part takes there.
func (t *tableLook) regions(ref Ref) (out [tableParts]Range, in [tableParts]bool) {
	g := t.g
	if !g.Contains(ref) {
		return out, in
	}
	add := func(part int, on bool, rows, cols [2]int) {
		if !on || !t.parts[part].set {
			return
		}
		r := Range{From: Ref{Row: rows[0], Col: cols[0]}, To: Ref{Row: rows[1], Col: cols[1]}}
		if r.Contains(ref) {
			out[part], in[part] = r, true
		}
	}
	all, width := [2]int{g.From.Row, g.To.Row}, [2]int{g.From.Col, g.To.Col}
	left, right := [2]int{g.From.Col, g.From.Col}, [2]int{g.To.Col, g.To.Col}
	head, foot := [2]int{g.From.Row, g.From.Row}, [2]int{g.To.Row, g.To.Row}
	data := [2]int{g.From.Row + t.header, g.To.Row - t.totals}

	add(partWhole, true, all, width)
	if t.colBands && ref.Row >= data[0] && ref.Row <= data[1] {
		a, b := max(1, t.parts[partColumnStripe1].size), max(1, t.parts[partColumnStripe2].size)
		at := (ref.Col - g.From.Col) % (a + b)
		start := ref.Col - at
		add(partColumnStripe1, at < a, data, [2]int{start, min(start+a-1, g.To.Col)})
		add(partColumnStripe2, at >= a, data, [2]int{start + a, min(start+a+b-1, g.To.Col)})
	}
	if t.rowBands && ref.Row >= data[0] && ref.Row <= data[1] {
		a, b := max(1, t.parts[partRowStripe1].size), max(1, t.parts[partRowStripe2].size)
		shown := ref.Row - data[0] - sort.SearchInts(t.hidden, ref.Row)
		at := max(0, shown) % (a + b)
		// Stripe edges are taken as if no row were hidden.
		start := ref.Row - at
		add(partRowStripe1, at < a, [2]int{start, min(start+a-1, data[1])}, width)
		add(partRowStripe2, at >= a, [2]int{start + a, min(start+a+b-1, data[1])}, width)
	}
	add(partLastColumn, t.last, all, right)
	add(partFirstColumn, t.first, all, left)
	add(partHeaderRow, t.header > 0, head, width)
	add(partTotalRow, t.totals > 0, foot, width)
	add(partFirstHeaderCell, t.header > 0 && t.first, head, left)
	add(partLastHeaderCell, t.header > 0 && t.last, head, right)
	add(partFirstTotalCell, t.totals > 0 && t.first, foot, left)
	add(partLastTotalCell, t.totals > 0 && t.last, foot, right)
	return out, in
}

// line is the border the style draws on one side of a cell and the part that
// draws it.
func (t *tableLook) line(ref Ref, side int) (*BorderLine, int) {
	regions, in := t.regions(ref)
	for part := tableParts - 1; part >= 0; part-- {
		if !in[part] {
			continue
		}
		g, inner := regions[part], sideVertical
		var outer bool
		switch side {
		case sideLeft:
			outer = ref.Col == g.From.Col
		case sideRight:
			outer = ref.Col == g.To.Col
		case sideTop:
			outer, inner = ref.Row == g.From.Row, sideHorizontal
		case sideBottom:
			outer, inner = ref.Row == g.To.Row, sideHorizontal
		}
		at := side
		if !outer {
			at = inner
		}
		if l := t.parts[part].sides[at]; l != nil {
			return l, part
		}
	}
	return nil, -1
}

// apply puts the table style under the cell format st of the cell at ref.
func (t *tableLook) apply(st *Style, ref Ref, normal Font) {
	_, in := t.regions(ref)
	var o overlay
	for part := tableParts - 1; part >= 0; part-- {
		if in[part] {
			o.under(t.parts[part].overlay)
		}
	}
	// A cell format sets what differs from the workbook's plain one; the style
	// gives the rest.
	on := func(to *bool, v *bool) {
		if v != nil && *v {
			*to = true
		}
	}
	on(&st.Font.Bold, o.bold)
	on(&st.Font.Italic, o.italic)
	on(&st.Font.Strike, o.strike)
	if st.Font.Underline == "" && o.underline != nil {
		st.Font.Underline = *o.underline
	}
	if o.color.Kind != NoColor && (st.Font.Color.Kind == NoColor || st.Font.Color == normal.Color) {
		st.Font.Color = o.color
	}
	if o.numberFormat != "" && (st.NumberFormat == "" || st.NumberFormat == "General") {
		st.NumberFormat = o.numberFormat
	}
	if o.fill != nil && st.Fill.Gradient == nil && isNone(st.Fill.Pattern) {
		st.Fill = *o.fill
	}
	// Two cells share an edge, so both take the line of the stronger part.
	neighbour := [4]struct{ row, col, facing int }{
		sideLeft: {0, -1, sideRight}, sideRight: {0, 1, sideLeft},
		sideTop: {-1, 0, sideBottom}, sideBottom: {1, 0, sideTop},
	}
	for side, to := range []*BorderLine{&st.Border.Left, &st.Border.Right, &st.Border.Top, &st.Border.Bottom} {
		if !isNone(to.Style) {
			continue
		}
		l, part := t.line(ref, side)
		n := neighbour[side]
		if other, at := t.line(Ref{Row: ref.Row + n.row, Col: ref.Col + n.col}, n.facing); at > part {
			l = other
		}
		if l != nil {
			*to = *l
		}
	}
}

// TableStyleNames returns the names of the built-in table styles, in order.
func TableStyleNames() []string {
	var out []string
	for name := range presets() {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
