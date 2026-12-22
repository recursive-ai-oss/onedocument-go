package layout

// Lines beside floating objects: a row is cut into the stretches of free room,
// each filled like a line of its own.

// inStretch breaks the line that starts at position at into the room from and
// to of a column of the given width. ok is false when not even a word fits.
func inStretch(s *Shaped, at int, width, from, to Length) (l Line, ok bool) {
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
	if hi-lo < minStretch {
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

// around breaks a paragraph from a position on into the lines that start at
// top, keeping out of the exclusions of the page. Like paraLines it stops soon
// after what fits in room.
func around(p *paraBlock, excl []exclusion, at int, colX, width, top, room Length) (out []frag, all bool) {
	var y Length
	for over := 0; over < 2; {
		plain := p.shaped.Line(at, width)
		f := decorate(p, &plain, width)
		h := f.h
		stretches, taken := free(excl, colX, width, top+y, top+y+max(h, 1))
		next := 0
		if taken {
			var ok bool
			for range 3 {
				f, next, ok = row(p, stretches, at, colX, width)
				if !ok || f.h <= h {
					break
				}
				// A taller row may meet more of the objects.
				h = f.h
				stretches, _ = free(excl, colX, width, top+y, top+y+h)
				ok = false
			}
			if !ok {
				// Nothing fits here: go on below the nearest object.
				if edge := nextEdge(excl, top+y); edge < everything {
					y = edge - top
					if y > room {
						over++
						if over == 2 {
							f, next = decorate(p, &plain, width), plain.Next
						} else {
							continue
						}
					} else {
						continue
					}
				} else {
					f, next = decorate(p, &plain, width), plain.Next
				}
			}
		} else {
			next = plain.Next
		}
		p.annotate(&f)
		f.y = y
		y += f.h
		out = append(out, f)
		if f.line.Last {
			return out, true
		}
		if y > room {
			over++
		}
		at = next
	}
	return out, false
}

// row fills the stretches of one row. The lines share a baseline and a height.
func row(p *paraBlock, stretches []stretch, at int, colX, width Length) (out frag, next int, ok bool) {
	var parts []Line
	var frags []frag
	var baseline Length
	for _, s := range stretches {
		l, fits := inStretch(p.shaped, at, width, s.from-colX, s.to-colX)
		if !fits {
			continue
		}
		l.Paragraph = p.para
		parts = append(parts, l)
		at = l.Next
		if l.Last || l.Break != SoftBreak {
			break
		}
	}
	if len(parts) == 0 {
		return frag{}, at, false
	}
	for i := range parts {
		f := decorate(p, &parts[i], width)
		baseline = max(baseline, parts[i].Baseline)
		frags = append(frags, f)
	}
	var h Length
	for i := range parts {
		down := baseline - parts[i].Baseline
		parts[i].Baseline += down
		parts[i].Top += down
		for _, fill := range frags[i].fills {
			fill.Y += down
			out.fills = append(out.fills, fill)
		}
		h = max(h, frags[i].h+down)
	}
	out.h = h
	for i := range parts[:len(parts)-1] {
		out.extra = append(out.extra, &parts[i])
	}
	out.line = &parts[len(parts)-1]
	out.line.First = parts[0].First
	return out, at, true
}
