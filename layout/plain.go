package layout

// Most cells of a sheet hold a few characters of one font on one line. Such a
// text needs no direction, no break opportunities and none of a paragraph's
// stretches, so it is set directly here. The result is exactly that of the
// paragraph path, which the tests compare it with, and anything this path does
// not cover is left to that one.

// maxPlain is the longest text set directly.
const maxPlain = 1 << 10

// Single returns what shaping the paragraph
//
//	Paragraph{Spans: []Span{{Text: text, Style: st}}, Mark: st}
//
// and taking its one line of unlimited width gives, with the substitutions of
// the shaped paragraph. ok is false for a text that has to take that way: all
// but printable ASCII in one face with a glyph for each character.
func (s *setter) Single(text string, st *Style) (*Line, []Substitution, bool) {
	n := len(text)
	if n == 0 || n > maxPlain || st == nil || st.Caps || st.SmallCaps {
		return nil, nil, false
	}
	trim, visible := 0, false
	for i := range n {
		c := text[i]
		if c < ' ' || c > '~' {
			return nil, nil, false
		}
		if c != ' ' {
			trim, visible = i+1, true
		}
	}
	slot := slotASCII
	if st.Complex {
		slot = slotComplex
	}
	mf, fc := st.face(slotASCII), st.face(slot)
	marked, found := s.cache.match(s.fonts, mf), s.cache.match(s.fonts, fc)
	if marked.entry == nil || found.entry == nil {
		return nil, nil, false
	}
	face := found.entry.get()
	for i := range n {
		if text[i] != ' ' && face.GlyphIndex(rune(text[i])) == 0 {
			return nil, nil, false
		}
	}

	sh := &s.cache.single
	sh.cache = s.cache
	it := sh.newItem(0, st, found.entry, fc.size, false)
	gs, at, err := sh.glyphsOf(s.cache.glyphs[:0], sh.at[:0], text, &it)
	if err != nil || len(gs) != n || len(at) != n {
		return nil, nil, false
	}
	s.cache.glyphs, sh.at = gs, at
	// One glyph for each character, none of which steps back.
	for i, g := range gs {
		if at[i] != i || g.adv+st.LetterSpacing < 0 {
			return nil, nil, false
		}
	}

	// The line, its run, its first word and its family are made as one.
	room := &struct {
		line  Line
		runs  [2]Run
		words [1]Word
		fonts [1]string
	}{line: Line{Break: SoftBreak, First: true, Last: true, Next: n, Width: unboundedLine, Text: text[:trim]}}
	l := &room.line
	r := Run{Style: st, Face: face, Family: found.entry.family, Size: it.size, Raise: it.raise,
		Text: text, Glyphs: make([]Glyph, n), End: n}
	x, start, end := Length(0), Length(0), Length(0)
	first := -1
	for i, g := range gs {
		r.Glyphs[i] = Glyph{ID: g.id, X: x + g.x, Y: g.y, Advance: g.adv, Cluster: i}
		if text[i] != ' ' {
			if first < 0 {
				first, start = i, x
			}
		}
		x += g.adv + st.LetterSpacing
		if text[i] != ' ' {
			end = x
			if i+1 == n || text[i+1] == ' ' {
				if l.Words == nil {
					l.Words = room.words[:0]
				}
				l.Words = append(l.Words, Word{Text: text[first : i+1], X: start, Right: end})
				first = -1
			}
		}
	}
	r.Width = x
	if visible {
		l.X, l.Right = l.Words[0].X, end
		room.fonts[0] = found.entry.family
		l.Fonts = room.fonts[:]
	}
	room.runs[0] = r
	l.Runs = room.runs[:1]
	mark := sh.newItem(-1, st, marked.entry, mf.size, false)
	asc := max(it.asc, mark.asc)
	l.Height, l.Baseline = asc+max(it.desc, mark.desc), asc

	var subs []Substitution
	if marked.kind != Exact {
		subs = []Substitution{{mf.family, marked.entry.family, marked.kind}}
	}
	if found.kind != Exact && fc.family != mf.family {
		subs = append(subs, Substitution{fc.family, found.entry.family, found.kind})
	}
	return l, subs, true
}

// unboundedLine is the width of the line of a text set directly: wider than any
// place it can be asked for.
const unboundedLine = Length(1) << 45
