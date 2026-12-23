package mathbox

import (
	"recursiveai.org/go/onedocument/equation"

	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
)

// maxCells bounds the cells of one matrix or equation array.
const maxCells = 10_000

// rowPitch is the least distance between the baselines of two rows, and whether
// it is exactly that.
func rowPitch(p equation.Properties, size Length) (Length, bool) {
	line := size * 6 / 5
	switch p.RowSpacingRule {
	case 1:
		return line * 3 / 2, false
	case 2:
		return line * 2, false
	case 3:
		return Length(p.RowSpacing) * twip, true
	case 4:
		return line * Length(p.RowSpacing) / 2, false
	}
	return line, false
}

// rows stacks rows of cells placed at the given x, and puts the row the
// properties name on the baseline, else the middle of all on the math axis.
func (l *layouter) rows(cells [][]*box, xs [][]Length, width Length, p equation.Properties, st style) *box {
	size := l.size(st, l.o.Size)
	pitch, exact := rowPitch(p, size)
	baselines := make([]Length, len(cells))
	var firstAsc, lastDesc Length
	for i, row := range cells {
		var asc, desc Length
		for _, c := range row {
			asc, desc = max(asc, c.asc), max(desc, c.desc)
		}
		switch {
		case i == 0:
			firstAsc = asc
		case exact:
			baselines[i] = baselines[i-1] + pitch
		default:
			baselines[i] = baselines[i-1] + max(pitch, lastDesc+asc+size/5)
		}
		lastDesc = desc
	}
	out := &box{w: width, asc: -1 << 40, desc: -1 << 40}
	if len(cells) == 0 {
		return &box{}
	}
	last := baselines[len(baselines)-1]
	var dy Length
	switch p.BaseJustification.Value {
	case "top":
	case "bottom", "bot":
		dy = -last
	default:
		dy = -l.k(st, mathtable.AxisHeight) - (last+lastDesc-firstAsc)/2
	}
	for i, row := range cells {
		for j, c := range row {
			l.put(out, c, xs[i][j], baselines[i]+dy)
		}
	}
	if out.asc == -1<<40 {
		out.asc, out.desc = 0, 0
	}
	return out
}

func (l *layouter) matrix(it equation.Item, p equation.Properties, st style, depth int) *box {
	var cells [][]*box
	var widths []Length
	n := 0
	for _, row := range it.Rows() {
		var set []*box
		for i, a := range row {
			if n++; n > maxCells {
				l.note("math.limit")
				break
			}
			b := l.arg(a, st, depth)
			set = append(set, b)
			if i == len(widths) {
				widths = append(widths, Length(p.ColumnSpacing)*twip)
			}
			widths[i] = max(widths[i], b.w)
		}
		cells = append(cells, set)
		if n > maxCells {
			break
		}
	}
	var jc []string
	for _, c := range p.Columns {
		for range c.Count {
			jc = append(jc, c.Justification)
		}
	}
	size := l.size(st, l.o.Size)
	gap := size
	switch p.ColumnGapRule {
	case 1:
		gap = size * 3 / 2
	case 2:
		gap = size * 2
	case 3:
		gap = Length(p.ColumnGap) * twip
	case 4:
		gap = Length(mulDiv(int64(size), int64(p.ColumnGap), 2))
	}
	var width Length
	lefts := make([]Length, len(widths))
	for i, w := range widths {
		if i > 0 {
			width += gap
		}
		lefts[i] = width
		width += w
	}
	xs := make([][]Length, len(cells))
	for i, row := range cells {
		for j, c := range row {
			x := lefts[j]
			align := "center"
			if j < len(jc) {
				align = jc[j]
			}
			switch align {
			case "left":
			case "right":
				x += widths[j] - c.w
			default:
				x += (widths[j] - c.w) / 2
			}
			xs[i] = append(xs[i], x)
		}
	}
	return l.rows(cells, xs, width, p, st)
}

// array sets an equation array: the parts of the rows between alignment points
// form columns, aligned to the right and to the left in turn.
func (l *layouter) array(it equation.Item, p equation.Properties, st style, depth int) *box {
	var cells [][]*box
	var widths []Length
	// The space before a part belongs to it, so that "=" keeps its space after
	// an alignment point.
	var leads [][]Length
	n := 0
	for _, a := range it.Elements() {
		atoms := l.list(a, st, depth, true)
		gaps := spaces(atoms, st)
		var set []*box
		var lead []Length
		from, seen := 0, false
		for i := 0; i <= len(atoms) && n < maxCells; i++ {
			if i < len(atoms) && !atoms[i].align {
				continue
			}
			b := l.join(atoms, gaps, from, i)
			var space Length
			for j := from; j < i; j++ {
				if !atoms[j].align {
					if seen {
						space = gaps[j]
					}
					seen = true
					break
				}
			}
			n++
			k := len(set)
			set, lead = append(set, b), append(lead, space)
			if k == len(widths) {
				widths = append(widths, 0)
			}
			widths[k] = max(widths[k], b.w+space)
			from = i + 1
		}
		cells, leads = append(cells, set), append(leads, lead)
	}
	size := l.size(st, l.o.Size)
	var width Length
	lefts := make([]Length, len(widths))
	for i, w := range widths {
		// Between one aligned pair and the next.
		if i > 0 && i%2 == 0 {
			width += size
		}
		lefts[i] = width
		width += w
	}
	xs := make([][]Length, len(cells))
	for i, row := range cells {
		for j, c := range row {
			x := lefts[j] + leads[i][j]
			switch {
			case len(widths) == 1:
				x += (widths[j] - c.w) / 2
			case j%2 == 0:
				x = lefts[j] + widths[j] - c.w
			}
			xs[i] = append(xs[i], x)
		}
	}
	return l.rows(cells, xs, width, p, st)
}
