package layout

// LineBeside is [Shaped.Line] in the stretch from from to to of a text area of
// the given width, as beside an object that takes part of it. ok is false when
// the stretch holds less than least of the room between the indents, or not
// even a word.
func (s *Shaped) LineBeside(at int, width, from, to, least Length) (l Line, ok bool) {
	if s.long != nil {
		return s.long.line(at, func(s *Shaped, at int) (Line, bool) { return s.LineBeside(at, width, from, to, least) })
	}
	p := &s.p
	// The indents at the left and right of this line.
	first := p.IndentStart
	if at == 0 {
		first += p.FirstLine
	}
	leftIndent, rightIndent := first, p.IndentEnd
	if p.RightToLeft {
		leftIndent, rightIndent = p.IndentEnd, first
	}
	lo, hi := max(from, leftIndent), min(to, width-rightIndent)
	if hi-lo < least {
		return Line{}, false
	}
	tmp := *s
	// The edge where lines start: keep the indents while the stretch reaches
	// it, else start at the stretch.
	start, end := lo, width-hi
	if p.RightToLeft {
		start, end = width-hi, lo
	}
	if start == first {
		tmp.p.IndentEnd = end
	} else {
		tmp.p.IndentStart, tmp.p.FirstLine, tmp.p.IndentEnd = start, 0, end
	}
	l = tmp.Line(at, width)
	if from <= leftIndent && to >= width-rightIndent {
		return l, true
	}
	if len(l.Words) > 0 && l.Right-l.X > hi-lo {
		return l, false
	}
	// A word cut in two does not belong here.
	if n := l.Next; !l.Last && n > 0 && n < len(s.clusters) && !s.clusters[n].brk && !s.clusters[n-1].kind.isBreak() {
		return l, false
	}
	return l, true
}
