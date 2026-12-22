package mathbox

import "recursiveai.org/go/onedocument/equation"

// breakPoint is a place a display equation may be broken at: the line ends
// before atom end and the next starts at atom next.
type breakPoint struct {
	end, next int
	forced    bool
}

// equation sets the whole equation, broken into lines when it is a display one.
func (l *layouter) equation(eq equation.Equation) *box {
	st := style{display: l.o.Display}
	atoms := l.list(eq.Arg, st, 0, false)
	gaps := spaces(atoms, st)
	var points []breakPoint
	manual := false
	if l.o.Display {
		for i := range atoms {
			a := &atoms[i]
			operator := a.class == classBin || a.class == classRel
			if !operator && !a.manual {
				continue
			}
			p := breakPoint{end: i, next: i, forced: a.manual}
			switch l.s.BreakBinary {
			case "after":
				p.end, p.next = i+1, i+1
			case "repeat":
				if operator {
					p.end = i + 1
				}
			}
			if p.end > 0 && p.next < len(atoms) {
				points = append(points, p)
				manual = manual || a.manual
			}
		}
	}
	whole := l.join(atoms, gaps, 0, len(atoms))
	whole.lines = 1
	if !manual && (l.o.Width <= 0 || whole.w <= l.o.Width) || len(points) == 0 {
		return whole
	}

	// The x of every atom when nothing is broken, to measure stretches by.
	at := make([]Length, len(atoms)+1)
	var x Length
	for i := range atoms {
		if !atoms[i].align {
			x += gaps[i] + atoms[i].b.w
		}
		at[i+1] = x
	}
	width := func(from, to int) Length {
		if from >= to {
			return 0
		}
		return at[to] - at[from] - gaps[from]
	}
	indent := Length(max(0, l.s.WrapIndent)) * twip
	if l.o.Width > 0 {
		indent = min(indent, l.o.Width/2)
	}
	out := &box{}
	pitch := l.size(st, l.o.Size) * 6 / 5
	var baseline, lastDesc Length
	var operators []Length
	start, next := 0, 0
	for start < len(atoms) {
		first := out.lines == 0
		x0 := indent
		if first || l.s.WrapRight {
			x0 = 0
		}
		if !first && atoms[start].alignAt > 0 && atoms[start].alignAt <= len(operators) {
			x0 = operators[atoms[start].alignAt-1]
		}
		avail := l.o.Width - x0
		if !first && l.s.WrapRight {
			avail = l.o.Width - indent
		}
		for next < len(points) && points[next].next <= start {
			next++
		}
		chosen := -1
		for j := next; j < len(points); j++ {
			p := points[j]
			fits := l.o.Width <= 0 || width(start, p.end) <= avail
			if fits || chosen < 0 && p.forced {
				chosen = j
			}
			if p.forced || !fits {
				if chosen < 0 {
					chosen = j
				}
				break
			}
		}
		end, following := len(atoms), len(atoms)
		forced := chosen >= 0 && points[chosen].forced && (l.o.Width <= 0 || width(start, points[chosen].end) <= avail)
		if chosen >= 0 && (forced || l.o.Width > 0 && width(start, len(atoms)) > avail) {
			end, following = points[chosen].end, points[chosen].next
		}
		line := l.join(atoms, gaps, start, end)
		if following < end {
			// A repeated minus may change sign on one of the two lines.
			l.repeatedMinus(line, atoms, following)
		}
		if !first && l.s.WrapRight && l.o.Width > 0 {
			x0 = max(0, l.o.Width-line.w)
		}
		if first {
			for i := range end {
				if c := atoms[i].class; !atoms[i].align && (c == classBin || c == classRel) && len(operators) < 255 {
					operators = append(operators, at[i]+gaps[i])
				}
			}
		} else {
			baseline += max(pitch, lastDesc+line.asc+pitch/6)
		}
		lastDesc = line.desc
		l.put(out, line, x0, baseline)
		out.w = max(out.w, x0+line.w)
		out.lines++
		if following <= start {
			break
		}
		start = following
	}
	return out
}

// repeatedMinus changes the sign that ends a line to a plus where the settings
// say "+" for it, and remembers the one that starts the next (ECMA-376 Part 1,
// 22.1.2.17).
func (l *layouter) repeatedMinus(line *box, atoms []atom, i int) {
	a := &atoms[i]
	if a.text != '−' || len(l.s.BreakSubtraction) != 2 || len(line.glyphs) == 0 {
		return
	}
	plus := func() *box { return l.char('+', a.size, a.color) }
	if l.s.BreakSubtraction[0] == '+' {
		if b := plus(); len(b.glyphs) == 1 {
			last := &line.glyphs[len(line.glyphs)-1]
			g := b.glyphs[0]
			g.X, g.Y = last.X, last.Y
			*last = g
		}
	}
	if l.s.BreakSubtraction[1] == '+' {
		a.b, a.text = plus(), '+'
	}
}
