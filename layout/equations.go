package layout

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onefont"
)

// MathSource is the [Span.Source] of an equation in a document, and so the
// [Run.Source] of the glyph runs that draw it.
type MathSource struct {
	Paragraph document.Paragraph
	equation.Found
	// Box is the equation as it is set on the line.
	Box *mathbox.Box

	options mathbox.Options
}

// Equation is an equation on a line. Its glyphs are among the line's runs, its
// rules among the page's fills.
type Equation struct {
	// X and Width are the equation's place in the line.
	X, Width Length
	// Display reports one on a line of its own.
	Display bool
	// Source is the object's [Span.Source], a *MathSource for an equation of a
	// document.
	Source any
	// Box holds what is drawn, from X and the line's baseline.
	Box *mathbox.Box
}

type mathFonts struct{ f *Fonts }

func (m mathFonts) Face(family string, bold, italic bool) (*onefont.Face, string) {
	e := m.f.find(family, bold, italic)
	if e == nil {
		key := strings.ToLower(family)
		for _, stand := range []map[string]string{metricCompatible, approximate} {
			if s, ok := stand[key]; ok && e == nil {
				e = m.f.find(s, bold, italic)
			}
		}
	}
	if e == nil {
		return nil, ""
	}
	return e.get(), e.family
}

func (m mathFonts) Covering(r rune, bold, italic bool) (*onefont.Face, string) {
	if e := m.f.covering(r, bold, italic); e != nil {
		return e.get(), e.family
	}
	return nil, ""
}

// MathFonts returns the set as package mathbox asks for fonts, to set an
// equation on its own.
func (f *Fonts) MathFonts() mathbox.Fonts { return mathFonts{f} }

// math adds the spans of the equations of an m:oMath or m:oMathPara element.
func (b *builder) math(p document.Paragraph, n markup.Node, at int, out []Span) []Span {
	for _, found := range equation.Find(n) {
		var first markup.Node
		for d := range found.Node().Descendants() {
			if d.Is(equation.Namespace, "r") {
				first = d
				break
			}
		}
		base := b.style(p.MathRunFormat(first))
		o := mathbox.Options{
			Fonts: b.fonts.MathFonts(), Size: mathbox.Length(base.Size), Color: base.Color,
			Display: found.Display, Settings: b.mathSettings,
			Format: func(run equation.Item) mathbox.Format {
				f := p.MathRunFormat(run.Node())
				st := b.style(f)
				return mathbox.Format{Size: mathbox.Length(st.Size), Color: st.Color, Font: f.ASCII}
			},
		}
		box, err := mathbox.Layout(found.Equation, o)
		if err != nil {
			b.note("layout.math-skipped")
			continue
		}
		for _, note := range box.Notes {
			b.note("layout." + note)
		}
		src := &MathSource{Paragraph: p, Found: found, Box: box, options: o}
		out = append(out, Span{Kind: ObjectSpan, Width: Length(box.Width), Height: Length(box.Ascent),
			Depth: Length(box.Descent), Style: base, Source: src, Start: at})
	}
	return out
}

func displayMath(sp *Span) *MathSource {
	if sp.Kind != ObjectSpan {
		return nil
	}
	if m, ok := sp.Source.(*MathSource); ok && m.Display {
		return m
	}
	return nil
}

// splitDisplay puts every display equation on a line of its own.
func splitDisplay(spans []Span) []Span {
	if !slices.ContainsFunc(spans, func(s Span) bool { return displayMath(&s) != nil }) {
		return spans
	}
	out := make([]Span, 0, len(spans)+4)
	pending := false
	for i := range spans {
		sp := spans[i]
		math := displayMath(&sp) != nil
		if (pending || math && len(out) > 0 && out[len(out)-1].Kind != LineBreakSpan) && sp.Kind != LineBreakSpan {
			out = append(out, Span{Kind: LineBreakSpan, Style: sp.Style})
		}
		out = append(out, sp)
		pending = math
	}
	return out
}

// mathAt returns the display equation that starts the line at cluster at.
func (s *Shaped) mathAt(at int) *MathSource {
	if at >= len(s.clusters) || s.clusters[at].kind != kObject {
		return nil
	}
	if span := s.items[s.clusters[at].item].span; span >= 0 {
		return displayMath(&s.p.Spans[span])
	}
	return nil
}

// mathMargins are those of the document for a display equation.
func mathMargins(m *MathSource) (left, right Length) {
	if set := m.options.Settings; set.DisplayDefaults {
		return Length(set.LeftMargin) * twip, Length(set.RightMargin) * twip
	}
	return 0, 0
}

// fitMath returns s, or where the line at cluster at starts with a display
// equation that is wider than its room, a copy with the equation broken.
func (s *Shaped) fitMath(at int, width Length) *Shaped {
	m := s.mathAt(at)
	if m == nil {
		return s
	}
	left, right := mathMargins(m)
	room := width - s.p.IndentStart - s.p.IndentEnd - left - right
	if room <= 0 || Length(m.Box.Width) <= room && m.Box.Lines <= 1 {
		return s
	}
	o := m.options
	o.Width = mathbox.Length(room)
	box, err := mathbox.Layout(m.Equation, o)
	if err != nil {
		return s
	}
	fitted := *m
	fitted.Box = box
	c := *s
	c.clusters, c.items, c.p.Spans = slices.Clone(s.clusters), slices.Clone(s.items), slices.Clone(s.p.Spans)
	it := &c.items[c.clusters[at].item]
	it.width, it.asc, it.desc = Length(box.Width), Length(box.Ascent), Length(box.Descent)
	it.height = it.asc
	c.clusters[at].adv = it.width
	c.p.Spans[it.span].Source = &fitted
	return &c
}

// mathShift is how far from start a display equation used wide is moved so that
// it stands as the equation or the document asks (ECMA-376 Part 1, 22.1.2.51).
func (s *Shaped) mathShift(m *MathSource, width, start, used Length) Length {
	left, right := mathMargins(m)
	free := width - s.p.IndentStart - s.p.IndentEnd - left - right - used
	jc := m.Justification
	if jc == "" {
		jc = m.options.Settings.Justification
	}
	var offset Length
	switch jc {
	case "left":
	case "right":
		offset = free
	default:
		offset = free / 2
	}
	x := s.p.IndentStart + left + max(0, offset)
	if s.p.RightToLeft {
		// The caller mirrors the start of a right-to-left line.
		return width - x - used - start
	}
	return x - start
}

// maxMathRuns bounds the runs one equation is drawn with.
const maxMathRuns = 1 << 14

// expandMath turns the object runs of equations into the glyph runs that draw
// them.
func (s *Shaped) expandMath(l *Line) {
	isMath := func(r Run) bool {
		_, ok := r.Source.(*MathSource)
		return ok && r.Kind == ObjectRun
	}
	if !slices.ContainsFunc(l.Runs, isMath) {
		return
	}
	var runs []Run
	for _, r := range l.Runs {
		if !isMath(r) {
			runs = append(runs, r)
			continue
		}
		m := r.Source.(*MathSource)
		l.Equations = append(l.Equations, Equation{X: r.X, Width: r.Width, Display: m.Display, Source: m, Box: m.Box})
		first := len(runs)
		var text strings.Builder
		flush := func() {
			if len(runs) > first {
				runs[len(runs)-1].Text = text.String()
			}
			text.Reset()
		}
		styles := map[string]*Style{}
		for _, g := range m.Box.Glyphs {
			x, raise := r.X+Length(g.X), -Length(g.Y)
			var last *Run
			if n := len(runs); n > first {
				last = &runs[n-1]
			}
			if last == nil || last.Face != g.Face || last.Size != Length(g.Size) || last.Raise != raise ||
				last.Style.Color != g.Color || x < last.X {
				if len(runs)-first >= maxMathRuns {
					break
				}
				flush()
				st := styles[g.Color]
				if st == nil {
					st = &Style{Color: g.Color}
					styles[g.Color] = st
				}
				runs = append(runs, Run{Kind: TextRun, X: x, Style: st, Face: g.Face, Family: g.Family, Size: Length(g.Size),
					Raise: raise, Source: m, Start: r.Start, End: r.End})
				last = &runs[len(runs)-1]
				if !slices.Contains(l.Fonts, g.Family) {
					l.Fonts = append(l.Fonts, g.Family)
				}
			}
			last.Glyphs = append(last.Glyphs, Glyph{ID: g.ID, X: x - last.X, Advance: Length(g.Advance)})
			last.Width = max(last.Width, x-last.X+Length(g.Advance))
			text.WriteString(g.Text)
		}
		flush()
	}
	l.Runs = runs
}

// paintMath adds the rules and strokes of a line's equations to what is painted
// with it.
func paintMath(l *Line, add func(layer uint8, x, y, w, h Length, color string)) {
	l.Strokes = nil
	for i := range l.Equations {
		e := &l.Equations[i]
		color := func(c string) string {
			if c == "" {
				return "000000"
			}
			return c
		}
		for _, r := range e.Box.Rules {
			add(layerOver, e.X+Length(r.X), l.Baseline+Length(r.Y), Length(r.Width), Length(r.Height), color(r.Color))
		}
		for _, s := range e.Box.Strokes {
			l.Strokes = append(l.Strokes, Stroke{X1: e.X + Length(s.X1), Y1: l.Baseline + Length(s.Y1), X2: e.X + Length(s.X2),
				Y2: l.Baseline + Length(s.Y2), Width: Length(s.Thickness), Color: color(s.Color)})
		}
	}
}
