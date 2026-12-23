package layout

// Substitute reports the family used for one the set does not have, and
// false when the set has it or holds no font at all.
func (f *Fonts) Substitute(family string, bold, italic bool) (Substitution, bool) {
	e, kind := f.match(family, bold, italic)
	if e == nil || kind == Exact {
		return Substitution{}, false
	}
	return Substitution{family, e.family, kind}, true
}

// MeasureText returns the advance width of one line of text and the room it
// takes above and below its baseline, all in points like size. Fonts that are
// not in the set are substituted as layout does; an empty set gives zeros.
//
// It makes a font set the fonts of a chart layout.
func (f *Fonts) MeasureText(text, family string, size float64, bold, italic bool) (width, ascent, descent float64) {
	s, err := f.Shape(Paragraph{Spans: []Span{{Text: text, Style: &Style{Font: family, Size: Pt(size), Bold: bold, Italic: italic}}}})
	if err != nil {
		return 0, 0, 0
	}
	l := s.Line(0, Pt(1e8))
	if len(l.Words) > 0 {
		width = (l.Right - l.X).Points()
	}
	ascent = (l.Baseline - l.Top).Points()
	return width, ascent, l.Height.Points() - ascent
}
