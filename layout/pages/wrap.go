package pages

import "recursiveai.org/go/onedocument/layout"

// Lines beside floating objects: a row is cut into the stretches of free room,
// each filled like a line of its own.

// around breaks a paragraph from a position on into the lines that start at
// top, keeping out of the exclusions of the page. Like paraLines it stops soon
// after what fits in room.
func around(p *paraBlock, excl []exclusion, at int, colX, width, top, room layout.Length) (out []frag, all bool) {
	var y layout.Length
	for over := 0; over < 2; {
		plain := p.text().Line(at, width)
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
func row(p *paraBlock, stretches []stretch, at int, colX, width layout.Length) (out frag, next int, ok bool) {
	var parts []layout.Line
	var frags []frag
	var baseline layout.Length
	for _, s := range stretches {
		l, fits := p.text().LineBeside(at, width, s.from-colX, s.to-colX, minStretch)
		if !fits {
			continue
		}
		l.Source = p.para
		parts = append(parts, l)
		at = l.Next
		if l.Last || l.Break != layout.SoftBreak {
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
	var h layout.Length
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
